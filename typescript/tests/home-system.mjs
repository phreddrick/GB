import { checkBrowserAccounts } from "./browser-accounts.mjs";
import { checkUniverseZoom } from "./universe-zoom.mjs";
import { checkShipMaps } from "./ship-maps.mjs";
import { checkCommandCompletion } from "./command-completion.mjs";
import { checkDenseOrbits } from "./system-orbits.mjs";
import { checkLocalScope, checkConsoleLifecycle, checkConsoleFeedback, checkCommandHistory, trackConsoleCommands } from "./command-console.mjs";
import { checkPlayerDisplays, checkChartInteraction } from "./player-displays.mjs";
import { httpsFixture, checkDevHTTPS, checkBasicConsole } from "./dev-https.mjs";
import assert from "node:assert/strict";
import { checkPlayerSurvey, checkSurveyRecovery, checkSurveyTiles } from "./planet-survey.mjs";
import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { writeFile, readFile } from "node:fs/promises";
import { join } from "node:path";

// The only two stars have eligible homeworlds in orbits 2/3 and 3/6. One is
// always 23 columns wide, regardless of the randomized enrollment order.
// Only this test process receives the operator credential; the browser uses player sign-in.
export async function checkHomeSystem({ t, dir, browser, defaultURL, playerURL, startAdapter, startGame, freePort }) {
  const adminPort = await freePort();
  const token = randomBytes(32).toString("hex");
  const env = { GB_DB_PATH: join(dir, "home.db"), GB_ADMIN_ADDR: "127.0.0.1:" + adminPort, GB_ADMIN_TOKEN: token };
  const ctl = (...args) => execFileSync(join(dir, "gbctl"), ["-json", ...args], {
    cwd: dir, encoding: "utf8", env: { GBCTL_TOKEN: token, GBCTL_SERVER: "http://" + env.GB_ADMIN_ADDR },
  });
  const fresh = await startGame(env);
  ctl("universe", "init", "-seed", "42", "-stars", "2", "-min-planets", "3", "-max-planets", "6");
  const gameID = JSON.parse(ctl("enroll-game-id")).game_id;
  await fresh.stop();
  const manifest = { schema_version: 1, operator_id: "browser-fixture", game_id: gameID, bootstrap_enabled: true, accounts: [] };
  const players = [];
  const options = await (await fetch(defaultURL + "/api/enroll/options")).json();
  for (const name of ["Antares", "Vesper"]) {
    const account = name.toLowerCase();
    const passwords = [randomBytes(24).toString("hex"), randomBytes(24).toString("hex")];
    const files = ["race", "governor"].map(role => join(dir, account + "-" + role));
    for (const [i, file] of files.entries()) await writeFile(file, passwords[i], { mode: 0o600 });
    const authority = join(dir, account + ".json");
    const god = players.length === 0;
    ctl("credentials", "prepare", "-account", account, "-race-file", files[0], "-governor-file", files[1],
      "-out", authority, ...(god ? ["--god-bootstrap"] : []));
    const binding = JSON.parse(await readFile(authority, "utf8"));
    manifest.accounts.push(binding);
    const request = { credential_version: binding.credential_version, request_id: "place-" + account,
      game_id: gameID, account_id: account, god, guest: false,
      spec: { name, race_type: 0, homeworld: 0, attributes: Object.fromEntries(options.attributes.map(a => [a.key, a.default])),
        sector_compat: options.sectors.map(s => ["Land", "Plated"].includes(s.name) ? 100 : 0) } };
    const path = join(dir, "place-" + account + ".json");
    await writeFile(path, JSON.stringify(request), { mode: 0o600 });
    players.push({ name, passwords, path, attributes: request.spec.attributes });
  }
  const manifestFile = join(dir, "authority.json");
  await writeFile(manifestFile, JSON.stringify(manifest), { mode: 0o600 });
  const hosted = await httpsFixture(t, dir, await freePort());
  const gameEnv = { ...env, ...hosted.env, GB_ENROLL_AUTHORITY_FILE: manifestFile };
  const manual = await startGame(gameEnv, ["-dev-browser"]);
  const placements = players.map(p => JSON.parse(ctl("enroll", "-f", p.path)).result.placement);
  assert.notEqual(placements[0].home_star, placements[1].home_star);

  await t.test("private HTTPS serves real Go cost, status and two actor-scoped home and survey views", () => checkDevHTTPS(hosted, players, placements, playerURL));
  await manual.stop();
  await t.test("independent account and mapped deputy sign-in over loopback and private HTTPS", () =>
    checkBrowserAccounts({browser, dir, defaultURL, hosted, gameEnv, gameID, startGame, player:players[1],god:players[0]}));
  for (const [transport, url] of [["loopback", defaultURL], ["private HTTPS", hosted.url]]) {
    await t.test(transport + " map ship selection, exact destination, separate start, read-only access and ship refresh", () =>
      checkShipMaps({browser, dir, url, spki: transport === "private HTTPS" ? hosted.spki : undefined,
        player: players[1], placement: placements[1], gameEnv, startGame}));
    await t.test(transport + " probe map review, durable mode controls, old projection and stale selection", () =>
      checkShipMaps({browser, dir, url, spki: transport === "private HTTPS" ? hosted.spki : undefined,
        player: players[1], placement: placements[1], gameEnv, startGame, probe: true, ctl}));
  }
  const legacy = await httpsFixture(t, dir, await freePort(), true);
  const basicGame = await startGame({ ...gameEnv, ...legacy.env }, ["-dev-browser"]);
  await t.test("native Chrome falls back before sending the ticket when the server selects no protocol", () =>
    checkBasicConsole(legacy, players[1]));
  await basicGame.stop();
  // Only the regular fixture race is explicitly listed. The bootstrap account stays manual.
  const listed = players[1].name;
  const game = await startGame({ ...gameEnv, GB_DEV_BROWSER_SIGN_IN_SPECIES: listed }, ["-dev-browser"]);
  await t.test("hosted picker lists only the configured label and accepts manual sign-in", () =>
    checkDevHTTPS(hosted, players, placements, playerURL, listed));

  const page = await browser.newPage();
  const commands = trackConsoleCommands(page);
  const errors = [];
  page.on("pageerror", e => errors.push(e.name));
  const optionsPath = "/api/local/sign-in-options";
  const url = await startAdapter(players.map(p => p.name));
  async function passwords(p, correct = true) {
    await page.getByLabel("Race password", { exact: true }).fill(p.passwords[0]);
    await page.getByLabel("Governor password", { exact: true }).fill(correct ? p.passwords[1] : "wrong");
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
  }
  async function signIn(p, correct = true) {
    await page.getByRole("combobox", { name: "Race name", exact: true }).selectOption(p.name);
    await passwords(p, correct);
  }
  await t.test("populated game with no demo names keeps typed sign-in", async () => {
    const response = page.waitForResponse(defaultURL + optionsPath);
    await page.goto(defaultURL + "/game/home/");
    assert.deepEqual(await (await response).json(), { species: [] });
    assert.equal((await fetch(playerURL + optionsPath)).status, 404);
    assert.equal(await page.getByRole("combobox").count(), 0);
    await page.getByRole("textbox", { name: "Race name" }).fill(players[0].name);
    await passwords(players[0]);
    await page.getByText("Homeworld", { exact: true }).waitFor();
    await page.getByRole("button", { name: "Sign out" }).click();
  });
  await t.test("configured choices, other race and legacy sign-in use the existing login", async () => {
    await page.goto(url + "/game/home/");
    const select = page.getByRole("combobox", { name: "Race name", exact: true });
    await select.waitFor();
    assert.deepEqual(await select.locator("option").allTextContents(), ["Antares", "Vesper", "Other race…"]);
    await select.selectOption("Antares");
    await page.getByLabel("Legacy single-password account").check();
    await page.getByLabel("Race password", { exact: true }).fill(players[0].passwords[0]);
    const login = page.waitForResponse(url + "/auth/login");
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    const denied = await login;
    assert.equal(denied.status(), 401); // enrolled fixture requires both credentials
    assert.deepEqual(Object.keys(denied.request().postDataJSON()).sort(), ["governor", "password", "race"]);
    await page.getByLabel("Legacy single-password account").uncheck();
    await select.selectOption("");
    await page.getByRole("textbox", { name: "Other race name" }).fill(players[1].name);
    await passwords(players[1]);
    await page.getByText("Homeworld", { exact: true }).waitFor();
    await page.getByRole("button", { name: "Sign out" }).click();
  });
  const readURL = url + "/api/v1/me/home-system";
  let lastSurvey;
  await t.test("two player sessions see only their own real placement; credentials stay out of browser storage", async () => {
    await page.goto(url + "/game/");
    await page.getByRole("link", { name: "Home system" }).click();
    assert.equal((await fetch(readURL)).status, 401);
    await signIn(players[0], false);
    await page.getByRole("alert").filter({ hasText: "Sign-in refused" }).waitFor();
    const systems = [], displays = [], surveyWidths = [];
    for (const [i, player] of players.entries()) {
      const view = page.waitForResponse(readURL);
      await signIn(player);
      const response = await view;
      assert.equal(response.status(), 200);
      const data = await response.json();
      assert.equal(data.race, player.name);
      assert.equal(data.system.planets.filter(p => p.home).length, 1);
      assert.deepEqual(data.system.ships.map(s => s.number), [placements[i].government_ship]);
      systems.push(data.system.name);
      await page.getByRole("heading", { name: data.system.name, exact: true }).waitFor();
      await page.getByText("Homeworld", { exact: true }).waitFor();
      assert.equal(await page.getByText("#" + placements[1-i].government_ship, { exact: true }).count(), 0);
      assert.deepEqual(await page.evaluate(() => [localStorage.length, sessionStorage.length, document.cookie]), [0, 0, ""]);
      assert.equal(page.url(), url + "/game/home/");
      if (i === 1) {
        await checkCommandHistory(page, commands, true);
        await checkCommandCompletion(page, data.system, placements[i].government_ship);
        await checkLocalScope(page, data.system, () => ctl("segment"));
      }
      displays.push(await checkPlayerDisplays(page, url, player, placements[i], data.system));
      lastSurvey = await checkPlayerSurvey(page, readURL, data.system, await response.request().headerValue("authorization"));
      surveyWidths.push(lastSurvey.width);
      if (i === 0) {
        if (process.env.GB_HOME_SCREENSHOT) await page.screenshot({ path: process.env.GB_HOME_SCREENSHOT, fullPage: true });
        await page.getByRole("button", { name: "Sign out" }).click();
        await page.getByRole("heading", { name: "Player sign-in" }).waitFor();
        assert.equal(await page.getByText(data.system.name, { exact: true }).count(), 0);
      }
    }
    assert.ok(surveyWidths.includes(23), "desktop fixtures must exercise the 23-column surface");
    assert.notEqual(systems[0], systems[1]);
    assert.notEqual(displays[0].mark, displays[1].mark);
    assert.deepEqual(displays.map(d => d.inspected), [systems[1], systems[0]]);
  });
  await t.test("ten numbered orbits preserve bearings, mobile fit and keyboard inspection", () => checkDenseOrbits(page, url));
  await t.test("exploration chart loading, empty, retry, pointer and keyboard selection on mobile", () => checkChartInteraction(page, url));
  await t.test("Universe zoom, drag, touch, keyboard and actor refresh preserve map selection", () => checkUniverseZoom(page, url));
  await t.test("survey tiles preserve coordinates, unknowns, contrast and keyboard scrolling", () =>
    checkSurveyTiles(page, readURL, lastSurvey));
  await t.test("planet survey loading, empty surface, malformed reply, paused game and return",
    () => checkSurveyRecovery(page, readURL, lastSurvey, ctl));
  await t.test("loading, empty and malformed views recover with a fresh authenticated read", async () => {
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route(readURL, async route => {
      await gate;
      await route.fulfill({ json: { race: players[1].name, governor: 0, system: null } });
    }, { times: 1 });
    await page.getByRole("button", { name: "Refresh" }).click();
    try { await page.getByRole("status").filter({ hasText: "Reading home system…" }).waitFor(); } finally { release(); }
    await page.getByRole("heading", { name: "No visible home system" }).waitFor();
    await page.route(readURL, route => route.fulfill({ json: { system: {} } }), { times: 1 });
    await page.getByRole("button", { name: "Refresh" }).click();
    await page.getByRole("alert").filter({ hasText: "unavailable" }).waitFor();
    await page.getByRole("button", { name: "Retry" }).click();
    await page.getByText("Homeworld", { exact: true }).waitFor();
  });
  await checkConsoleFeedback(t, browser, defaultURL, players[1]);
  await t.test("loopback console clears on account change and expiry and never resends after a lost reply", () =>
    checkConsoleLifecycle(browser, defaultURL, players[1], players[0]));
  await t.test("server loss clears the view; replacement server rejects the old session", async () => {
    await game.stop();
    await page.getByRole("button", { name: "Refresh" }).click();
    await page.getByRole("alert").filter({ hasText: "unavailable" }).waitFor();
    assert.equal(await page.getByText("Homeworld").count(), 0);
    await startGame({ GB_DB_PATH: env.GB_DB_PATH }); // fresh signing key, existing players
    await page.getByRole("button", { name: "Retry" }).click();
    await page.getByRole("alert").filter({ hasText: "Session expired or revoked" }).waitFor();
    await signIn(players[1]);
    await page.getByText("Homeworld", { exact: true }).waitFor();
    await page.reload();
    await page.getByRole("heading", { name: "Player sign-in" }).waitFor();
  });
  assert.deepEqual(errors, []);
  await page.close();
}
