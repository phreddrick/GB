import { checkCommandCompletion } from "./command-completion.mjs";
import { checkPlayerDisplays } from "./player-displays.mjs";
import { checkConsoleHome, checkConsoleSurvey } from "./command-console.mjs";
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

export async function httpsFixture(t, dir, port, basic = false) {
  const bundle = join(dir, "browser.zip");
  execFileSync("python3", [fileURLToPath(new URL("../scripts/package-browser.py", import.meta.url)), bundle]);
  const edge = join(dir, basic ? "https-edge-basic" : "https-edge");
  execFileSync("go", ["build", "-o", edge, fileURLToPath(new URL("./fixtures/https-edge.go", import.meta.url))]);
  const child = spawn(edge, basic ? [String(port), "basic-console"] : [String(port)], { stdio: ["pipe", "pipe", "inherit"] });
  const exited = new Promise((resolve, reject) => { child.once("exit", resolve); child.once("error", reject); });
  t.after(async () => { child.stdin.end(); await exited; });
  const lines = createInterface({ input: child.stdout });
  const { value, done } = await lines[Symbol.asyncIterator]().next();
  if (done) throw new Error("HTTPS fixture exited before startup");
  const { url, spki } = JSON.parse(value);
  const helpDir = join(dir, "fixture-help");
  await mkdir(helpDir, {recursive:true});
  await writeFile(join(helpDir,"cs.txt"),"Fixture note: check your current scope before issuing orders.");
  const env = {
    GB_DEV_BROWSER_NAMESPACE: "gb-dev", GB_DEV_BROWSER_HOST: new URL(url).host,
    GB_DEV_BROWSER_ADDR: "127.0.0.1:" + port, GB_DEV_BROWSER_DIR: dir,
    GB_DOCS_DIR: helpDir,
    GB_DEV_BROWSER_SHA256: createHash("sha256").update(await readFile(bundle)).digest("hex"),
    GB_DEV_BROWSER_CLIENT_CIDR: "10.23.45.67/32",
  };
  return { url, spki, env };
}

export async function checkDevHTTPS(fixture, players, placements, playerURL, listed) {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN || undefined,
    args: ["--ignore-certificate-errors-spki-list=" + fixture.spki] });
  try {
    const page = await browser.newPage({ hasTouch: true });
    const errors = [];
    let sockets = 0, consoleRequest;
    const consoleFrames = [];
    const consoleURL = fixture.url.replace("https:", "wss:") + "/api/v1/me/console";
    // Playwright's WebSocket frame event drops empty frames. Observe the
    // browser's CDP events so the zero-byte completion markers are tested too.
    const cdp = await page.context().newCDPSession(page);
    await cdp.send("Network.enable");
    cdp.on("Network.webSocketCreated", ({ requestId, url }) => {
      assert.equal(url, consoleURL);
      consoleRequest = requestId;
      sockets++;
    });
    cdp.on("Network.webSocketFrameReceived", ({ requestId, response }) => {
      if (requestId === consoleRequest && (response.opcode === 1 || response.opcode === 2)) {
        consoleFrames.push([response.opcode, response.payloadData]);
      }
    });
    page.on("pageerror", error => errors.push(error.name));
    await page.goto(fixture.url + "/racegen/");
    await page.getByText("Valid design", { exact: true }).waitFor();
    assert.equal(await page.evaluate(() => window.isSecureContext), true);
    await page.getByLabel("Name", { exact: true }).fill("Hosted draft");
    await page.reload();
    assert.equal(await page.getByLabel("Name", { exact: true }).inputValue(), "Hosted draft");
    await page.getByRole("link", { name: "Game status" }).click();
    await page.getByText("SERVING", { exact: true }).waitFor();
    const draft = await page.evaluate(() => JSON.stringify(localStorage));
    const path = "/api/local/sign-in-options";
    assert.equal((await fetch(playerURL + path)).status, 404);
    const pending = page.waitForResponse(fixture.url + path);
    await page.getByRole("link", { name: "Home system" }).click();
    const choices = await pending;
    assert.equal(choices.status(), 200);
    assert.equal(choices.headers()["cache-control"], "no-store");
    assert.deepEqual(await choices.json(), { species: listed ? [listed] : [] });
    assert.equal(await choices.request().headerValue("authorization"), null);
    assert.equal(await choices.request().headerValue("cookie"), null);
    for (const [i, player] of players.entries()) {
      const select = page.getByRole("combobox", { name: "Race name", exact: true });
      if (listed) {
        await select.waitFor();
        assert.deepEqual(await select.locator("option").allTextContents(), [listed, "Other race…"]);
        await select.selectOption(player.name === listed ? listed : "");
        if (player.name !== listed) await page.getByLabel("Other race name").fill(player.name);
      } else {
        assert.equal(await select.count(), 0);
        await page.getByRole("textbox", { name: "Race name" }).fill(player.name);
      }
      await page.getByLabel("Race password", { exact: true }).fill(player.passwords[0]);
      if (listed && player.name === listed) {
        await page.getByLabel("Governor password", { exact: true }).fill("incorrect");
        const denied = page.waitForResponse(fixture.url + "/auth/login");
        await page.getByRole("button", { name: "Sign in", exact: true }).click();
        assert.equal((await denied).status(), 401);
        await page.getByRole("alert").filter({ hasText: "Sign-in refused" }).waitFor();
        await page.getByLabel("Race password", { exact: true }).fill(player.passwords[0]);
      }
      await page.getByLabel("Governor password", { exact: true }).fill(player.passwords[1]);
      const home = page.waitForResponse(fixture.url + "/api/v1/me/home-system");
      await page.getByRole("button", { name: "Sign in", exact: true }).click();
      const response = await home;
      assert.equal(response.status(), 200);
      assert.equal(response.headers()["cache-control"], "no-store");
      const authorization = await response.request().headerValue("authorization");
      assert.ok(await page.evaluate(before => JSON.stringify(localStorage) === before &&
        sessionStorage.length === 0 && document.cookie === "", draft), "sign-in persisted browser state");
      const gameplay = await fetch(playerURL + "/ws", { headers: { Authorization: authorization } });
      assert.equal(gameplay.status, 401);
      const { race, system } = await response.json();
      assert.equal(race, player.name);
      assert.deepEqual(system.ships.map(s => s.number), [placements[i].government_ship]);
      let prior;
      if (i === 0) {
        await page.getByText("This account is not eligible for the command console.").waitFor();
        await page.getByRole("button", {name:"Help",exact:true}).click();
        await page.getByText("No browser commands are available for this account.").waitFor();
        await page.keyboard.press("Escape");
        assert.equal(sockets, 0); // The bootstrap God race can still read Home.
      } else {
        await checkConsoleHome(page, player.name, placements[i].player_num, consoleFrames);
        prior = await checkCommandCompletion(page, system, placements[i].government_ship, true);
      }
      await checkPlayerDisplays(page, fixture.url, player, placements[i], system.name);
      const planet = system.planets.find(p => p.home);
      const survey = page.waitForResponse(fixture.url + "/api/v1/me/home-system/planets/" + planet.orbit + "/surface");
      await page.getByRole("button", {name: `Survey ${planet.name}, orbit ${planet.orbit}`, exact:true}).click();
      const result = await survey;
      assert.equal(result.status(), 200);
      assert.equal(result.headers()["cache-control"], "no-store");
      const map = await result.json();
      assert.equal(map.star, system.name);
      assert.equal(map.sectors.filter(c => c.controlled).length, planet.sectors);
      assert.deepEqual(map.ships.map(s => s.number), [placements[i].government_ship]);
      const hidden = planet.orbit === 1 ? 2 : 1;
      assert.ok(!system.planets.some(p => p.orbit === hidden));
      const refused = await page.evaluate(async ({ hidden, authorization }) => {
        const r = await fetch("/api/v1/me/home-system/planets/" + hidden + "/surface", {
          headers: { Authorization: authorization },
        });
        return [r.status, r.headers.get("cache-control")];
      }, { hidden, authorization });
      assert.deepEqual(refused, [404, "no-store"]);
      await page.getByRole("heading", { name: "Planetary holdings" }).waitFor();
      if (prior) {
        await checkConsoleSurvey(page, prior);
        assert.equal(sockets, 1);
      }
      await page.getByRole("button", { name: "Sign out" }).click();
      assert.equal(await page.getByRole("region", {name:"Command console"}).count(), 0);
    }
    for (const [path, expected] of [["/api/v1/me/completion",401],["/api/v1/me/universe",401],["/api/v1/me/race-profile",401],["/api/v1/me/home-system",401],["/ws",404],["/admin/v1/status",404],["/api/enroll",404]]) {
      assert.deepEqual(await page.evaluate(async path => {
        const r = await fetch(path); return [r.status, r.headers.get("cache-control")];
      }, path), [expected,"no-store"]);
    }
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
}

export async function checkBasicConsole(fixture, player) {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN || undefined,
    args: ["--ignore-certificate-errors-spki-list=" + fixture.spki] });
  try {
    const page = await browser.newPage();
    const offers = [];
    const sentCounts = new Map();
    const cdp = await page.context().newCDPSession(page);
    await cdp.send("Network.enable");
    cdp.on("Network.webSocketWillSendHandshakeRequest", ({ requestId, request }) => {
      offers.push(request.headers["Sec-WebSocket-Protocol"] ?? "");
      sentCounts.set(requestId, 0);
    });
    cdp.on("Network.webSocketFrameSent", ({ requestId }) => sentCounts.set(requestId, sentCounts.get(requestId) + 1));
    await page.goto(fixture.url + "/game/home/");
    await page.getByLabel("Race name", { exact: true }).fill(player.name);
    await page.getByLabel("Race password", { exact: true }).fill(player.passwords[0]);
    await page.getByLabel("Governor password", { exact: true }).fill(player.passwords[1]);
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    const panel = page.getByRole("region", { name: "Command console" });
    await panel.getByText("Scope and AP are unavailable on this connection.").waitFor();
    await panel.getByText("Ready for a command.").waitFor();
    await panel.getByLabel("GB command").fill("who");
    await panel.getByLabel("GB command").press("Enter");
    await panel.getByRole("log").filter({ hasText: "Governor" }).waitFor();
    assert.deepEqual(offers, ["gb.scope.v1", ""]);
    assert.deepEqual([...sentCounts.values()], [0, 2]); // One ticket, one command.
    assert.equal(await panel.getByLabel("Command scope and action points").count(), 0);
  } finally { await browser.close(); }
}
