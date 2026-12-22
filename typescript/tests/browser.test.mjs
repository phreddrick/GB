import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { mkdtemp, rm } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import test from "node:test";
import {httpsFixture} from "./dev-https.mjs";
import {checkOIDCBrowser} from "./browser-oidc.mjs";
import { checkHomeSystem } from "./home-system.mjs";
import { chromium } from "playwright";

const goDir = fileURLToPath(new URL("../../go/", import.meta.url));
const dist = fileURLToPath(new URL("../dist/", import.meta.url));

async function freePort() {
  const socket = createServer();
  await new Promise((resolve, reject) => socket.once("error", reject).listen(0, "127.0.0.1", resolve));
  const { port } = socket.address();
  await new Promise(resolve => socket.close(resolve));
  return port;
}

function start(binary, args, cwd, env) {
  const child = spawn(binary, args, { cwd, env, stdio: ["ignore", "ignore", "pipe"] });
  let stderr = "";
  child.stderr.on("data", chunk => { stderr = (stderr + chunk).slice(-4096); });
  const exited = new Promise((resolve, reject) => {
    child.once("error", reject);
    child.once("exit", resolve);
  });
  return {
    async waitFor(url) {
      for (let i = 0; i < 100; i++) {
        if (child.exitCode !== null || child.signalCode) throw new Error("Service exited. " + stderr);
        if ((await fetch(url).catch(() => null))?.ok) return;
        await delay(100);
      }
      throw new Error("Service did not start. " + stderr);
    },
    async stop() {
      child.kill("SIGTERM");
      await exited;
    },
  };
}

test("browser uses real Go rules and follows a disposable game through startup and disconnect", async t => {
  const dir = await mkdtemp(join(tmpdir(), "gb-clients-"));
  const children = [];
  let browser;
  t.after(async () => {
    try { await browser?.close(); }
    finally {
      await Promise.all(children.map(child => child.stop()));
      await rm(dir, { recursive: true, force: true });
    }
  });
  execFileSync("go", ["build", "-o", dir + "/", "./cmd/gb-server", "./cmd/gb-local-client", "./cmd/makeuniv", "./cmd/gbctl"], { cwd: goDir });
  const gamePort = await freePort();
  const player = "http://127.0.0.1:" + gamePort;
  const database = join(dir, "universe.db");
  async function startGame(extraEnv = {}, args = []) {
    const server = start(join(dir, "gb-server"), args, dir, {
      GB_DB_PATH: database, GB_ADDR: "127.0.0.1:" + gamePort, GB_ADMIN_ADDR: "",
      GB_JWT_SECRET: randomBytes(48).toString("hex"), ...extraEnv,
    });
    children.push(server);
    await server.waitFor(player + "/readyz");
    return server;
  }
  const empty = await startGame();
  async function startAdapter(names = []) {
    const port = await freePort();
    const url = "http://127.0.0.1:" + port;
    const args = ["-port", String(port), "-game-port", String(gamePort), "-dist", dist,
      ...names.flatMap(name => ["-demo-species", name])];
    const adapter = start(join(dir, "gb-local-client"), args, dir, {});
    children.push(adapter);
    await adapter.waitFor(url + "/api/enroll/options");
    return url;
  }
  const url = await startAdapter();

  browser = await chromium.launch({ executablePath: process.env.CHROME_BIN || undefined });
  const page = await browser.newPage();
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));

  await t.test("options, valid and invalid Go previews, and a persistent draft", async () => {
    assert.equal((await fetch(player + "/api/enroll/options")).status, 404);
    assert.equal((await fetch(player + "/api/enroll/cost", { method: "POST" })).status, 404);
    const options = page.waitForResponse(url + "/api/enroll/options");
    const initial = page.waitForResponse(url + "/api/enroll/cost");
    await page.goto(url + "/racegen/");
    const definitions = await (await options).json();
    const preview = await (await initial).json();
    assert.equal(preview.valid, true);
    await page.getByText("Valid design", { exact: true }).waitFor();
    const value = label => page.locator("dl div").filter({ has: page.getByText(label, { exact: true }) }).locator("dd").innerText();
    assert.equal(await value("Total cost"), String(preview.breakdown.total));
    assert.equal(await value("Remaining"), String(preview.breakdown.remaining));
    assert.equal(await value("Budget"), String(definitions.budget));
    await page.getByText("Cost breakdown", { exact: true }).click();
    assert.equal(await value("Homeworld"), String(preview.breakdown.homeworld));
    await page.getByLabel("Name", { exact: true }).fill("Cloud Surveyors");
    const bad = page.waitForResponse(resp => resp.url() === url + "/api/enroll/cost" &&
      resp.request().postDataJSON().attributes.iq === 999);
    await page.getByRole("spinbutton", { name: /^IQ/ }).fill("999");
    const invalid = await (await bad).json();
    assert.equal(invalid.valid, false);
    assert.equal(invalid.breakdown, undefined);
    const issue = invalid.errors.find(e => e.field === "attributes.iq");
    assert.equal(issue.code, "OUT_OF_RANGE");
    await page.getByText(issue.message, { exact: false }).waitFor();
    assert.equal(await page.getByText("Total cost").count(), 0);
    await page.reload();
    await page.getByText(issue.message, { exact: false }).waitFor();
    assert.equal(await page.getByLabel("Name", { exact: true }).inputValue(), "Cloud Surveyors");
    assert.equal(await page.getByRole("spinbutton", { name: /^IQ/ }).inputValue(), "999");
  });

  await t.test("healthy process without a playable universe", async () => {
    await page.getByRole("link", { name: "Game status" }).click();
    await page.getByText("UNINITIALIZED", { exact: true }).waitFor();
    assert.deepEqual(await page.locator("dd").allTextContents(), ["UNINITIALIZED", "Ready", "Not ready", "No active schedule"]);
  });

  await empty.stop();
  execFileSync(join(dir, "makeuniv"), ["-db", database, "-seed", "4242", "-s", "3", "-l", "2", "-m", "2"], { cwd: dir });
  const game = await startGame();
  await t.test("serving game displays the earlier scheduled turn from /status", async () => {
    const [s, r] = await Promise.all(["/status", "/readyz"].map(async path => (await fetch(player + path)).json()));
    assert.equal(r.game_ready, true);
    assert.equal(s.mode, "SERVING");
    await page.getByRole("button", { name: "Refresh status" }).click();
    await page.getByText("SERVING", { exact: true }).waitFor();
    assert.deepEqual((await page.locator("dd").allTextContents()).slice(0, 3), [s.mode, "Ready", "Ready"]);
    const expected = Date.parse(s.next_update) <= Date.parse(s.next_segment) ? s.next_update : s.next_segment;
    assert.equal(await page.locator("time").getAttribute("datetime"), expected);
  });

  await t.test("unavailable game clears the previous ready state and leaves racegen usable", async () => {
    await game.stop();
    await page.getByRole("button", { name: "Refresh status" }).click();
    await page.getByRole("alert").waitFor();
    assert.match(await page.getByRole("alert").innerText(), /local game server/);
    assert.deepEqual(await page.locator("dd").allTextContents(), Array(4).fill("Unknown"));
    await page.getByRole("link", { name: "Species editor" }).click();
    await page.getByText("Design needs changes").waitFor();
    await page.getByRole("spinbutton", { name: /^IQ/ }).fill("150");
    await page.getByText("Valid design").waitFor();
  });
  await t.test("malformed options stay recoverable through Retry", async () => {
    const optionsUrl = url + "/api/enroll/options";
    const real = await (await fetch(optionsUrl)).json();
    for (const json of [{ schema_version: 1 }, { ...real, sectors: [null] }]) {
      await page.route(optionsUrl, route => route.fulfill({ json }), { times: 1 });
      await page.reload();
      await page.getByRole("alert").filter({ hasText: "Species options unavailable." }).waitFor();
      assert.equal(await page.getByLabel("Name", { exact: true }).count(), 0);
      await page.getByRole("button", { name: "Retry", exact: true }).click();
      await page.getByText("Valid design", { exact: true }).waitFor();
    }
  });

  await t.test("malformed cost clears totals, Retry uses the Go handler again", async () => {
    const costUrl = url + "/api/enroll/cost";
    const realReply = page.waitForResponse(costUrl);
    await page.reload();
    const valid = await (await realReply).json();
    let n = 0;
    for (const json of [null, { valid: false, errors: [null] },
      { ...valid, breakdown: { ...valid.breakdown, attributes: [] } }]) {
      await page.route(costUrl, route => route.fulfill({ body: JSON.stringify(json), contentType: "application/json" }), { times: 1 });
      const name = "Retry draft " + ++n;
      await page.getByLabel("Name", { exact: true }).fill(name);
      await page.getByText("Cost preview unavailable. Retry to recalculate.").waitFor();
      assert.equal(await page.getByText("Total cost").count(), 0);
      await page.getByRole("button", { name: "Retry preview" }).click();
      await page.getByText("Valid design", { exact: true }).waitFor();
      assert.equal(await page.getByLabel("Name", { exact: true }).inputValue(), name);
    }
  });

  await t.test("stale saved choices can be selected again without losing other fields", async () => {
    await page.evaluate(() => {
      const key = "gb.racegen.draft.v1";
      const draft = JSON.parse(localStorage.getItem(key));
      localStorage.setItem(key, JSON.stringify({ ...draft, name: "Saved species", race_type: "12", homeworld: "obsolete" }));
    });
    await page.reload();
    await page.getByText("Choose a race type and homeworld to preview this design.").waitFor();
    const race = page.getByLabel("Race type", { exact: true });
    const home = page.getByLabel("Homeworld", { exact: true });
    assert.equal(await race.inputValue(), "");
    assert.equal(await home.inputValue(), "");
    await race.selectOption({ label: "normal" });
    await home.selectOption({ label: "Earth" });
    await page.getByText("Valid design", { exact: true }).waitFor();
    assert.equal(await page.getByLabel("Name", { exact: true }).inputValue(), "Saved species");
  });
  await checkHomeSystem({ t, dir, browser, defaultURL: url, playerURL: player, startAdapter, startGame, freePort });
  assert.deepEqual(errors, []);
});


test("OIDC request and sign-in on private HTTPS with a disposable issuer",async t=>{
 const dir=await mkdtemp(join(tmpdir(),"gb-oidc-"));
 t.after(()=>rm(dir,{recursive:true,force:true}));
 execFileSync("go",["build","-o",dir+"/","./cmd/gb-server","./cmd/gbctl"],{cwd:goDir});
 const hosted=await httpsFixture(t,dir,await freePort());
 const addr="127.0.0.1:"+await freePort();
 const env={...hosted.env,GB_ADMIN_ADDR:"127.0.0.1:"+await freePort(),GB_ADMIN_TOKEN:randomBytes(32).toString("hex"),
 GB_JWT_SECRET:randomBytes(48).toString("hex"),GB_ADDR:addr,GB_DB_PATH:join(dir,"world.db")};
 async function startGame(settings,args){
  const child=start(join(dir,"gb-server"),args,dir,settings);
  try{await child.waitFor("http://"+addr+"/livez");return child;}catch(e){await child.stop();throw e;}
 }
 await checkOIDCBrowser({dir,startGame,env,hosted});
});
