import assert from "node:assert/strict";
import { EventEmitter, once } from "node:events";

const consoleRegion = page => page.getByRole("region", { name: "Command console" });

async function run(page, command, click = false) {
  const panel = consoleRegion(page);
  const input = panel.getByLabel("GB command");
  await panel.getByText("Ready for a command.").waitFor();
  await input.fill(command);
  if (click) await panel.getByRole("button", { name: "Send" }).click();
  else await input.press("Enter");
  await panel.getByText("Ready for a command.").waitFor();
  return panel.getByRole("log").textContent();
}

export function trackConsoleCommands(page) {
  const commands = [];
  page.on("websocket", ws => {
    if (new URL(ws.url()).pathname !== "/api/v1/me/console") return;
    let awaitingTicket = true;
    ws.on("framesent", ({ payload }) => {
      if (awaitingTicket) awaitingTicket = false;
      else commands.push(payload);
    });
  });
  return commands;
}

export async function checkEmptyHistory(page) {
  const input = consoleRegion(page).getByLabel("GB command");
  const draft = "unsent sign-in draft";
  await input.fill(draft);
  await input.press("ArrowUp");
  await input.press("Control+p");
  await input.press("ArrowDown");
  assert.equal(await input.inputValue(), draft);
  await input.fill("");
}

export async function checkCommandHistory(page, sent, checkLimit = false) {
  const panel = consoleRegion(page);
  const input = panel.getByLabel("GB command");
  const list = panel.getByRole("listbox", { name: "Command completions" });
  const start = sent.length;
  const older = "  ExAmInE T  ", newer = "eXaMiNe t", refused = "UnKnOwN-History";
  await checkEmptyHistory(page);
  assert.match(await run(page, older), /=== T - Terraform Device ===/);
  assert.match(await run(page, newer, true), /=== t - Tanker ===/);
  const reply = await run(page, refused);
  assert.match(reply, /Unknown command 'UnKnOwN-History'/i);
  assert.deepEqual(sent.slice(start), [older, newer, refused]);

  const draft = "ExAmInE T  ";
  const key = async (name, expected) => {
    await input.press(name);
    assert.equal(await input.inputValue(), expected, name);
  };
  await input.fill(draft);
  await key("ArrowDown", draft);
  await key("ArrowUp", refused);
  await key("Control+p", newer);
  await key("ArrowUp", older);
  await key("ArrowUp", older);
  await key("ArrowDown", newer);
  await key("ArrowDown", refused);
  await key("ArrowDown", draft);
  await key("ArrowDown", draft);

  await key("ArrowUp", refused);
  const edited = refused + " draft";
  await input.fill(edited);
  await key("ArrowDown", edited);
  await key("ArrowUp", refused);
  await key("ArrowDown", edited);
  assert.deepEqual(await input.evaluate(field => [
    { key: "ArrowUp", shiftKey: true }, { key: "ArrowDown", altKey: true },
    { key: "p", ctrlKey: true, shiftKey: true }, { key: "p", metaKey: true },
    { key: "ArrowUp", isComposing: true }, { key: "p", ctrlKey: true, isComposing: true },
    { key: "Enter", isComposing: true }, { key: "ArrowUp", keyCode: 229 },
  ].map(init => field.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init })))),
  [true, true, true, true, true, true, true, true]);
  assert.equal(await input.inputValue(), edited);

  await input.fill("ex");
  await input.press("Control+Space");
  await list.waitFor();
  await key("ArrowUp", "ex");
  const explore = list.getByRole("option", { selected: true, name: "explore", exact: true });
  await explore.waitFor();
  // A real Shift+ArrowUp may change the text selection and dismiss the menu.
  // Check that the console leaves the native shortcut uncanceled.
  assert.ok(await input.evaluate(field => field.dispatchEvent(new KeyboardEvent("keydown",
    { key: "ArrowUp", shiftKey: true, bubbles: true, cancelable: true }))));
  assert.equal(await explore.count(), 1);
  await key("ArrowDown", "ex");
  await list.getByRole("option", { selected: true, name: "examine", exact: true }).waitFor();
  await key("Enter", "examine ");
  await key("ArrowUp", refused);
  await key("ArrowDown", "examine ");
  await input.fill("ex");
  await input.press("Control+Space");
  await list.waitFor();
  await key("Control+p", refused);
  await list.waitFor({ state: "hidden" });
  await key("ArrowDown", "ex");

  await page.getByRole("navigation", { name: "Signed-in views" }).getByRole("button", { name: "Universe" }).click();
  await page.getByRole("group", { name: "Star positions" }).waitFor();
  await key("ArrowUp", refused);
  await key("ArrowDown", "ex");
  await page.getByRole("navigation", { name: "Signed-in views" }).getByRole("button", { name: "Home system" }).click();
  await page.getByText("Homeworld", { exact: true }).waitFor();
  assert.equal(await panel.getByRole("log").textContent(), reply);
  assert.deepEqual(sent.slice(start), [older, newer, refused], "recall and completion send no commands");

  if (checkLimit) {
    const burst = Array.from({length: 51}, (_, index) => "history-probe-" + index);
    for (const command of burst) await run(page, command);
    for (let i = 50; i >= 1; i--) await key("ArrowUp", burst[i]);
    await key("ArrowUp", burst[1]);
    assert.deepEqual(sent.slice(start), [older, newer, refused, ...burst]);
  }
  await input.fill("");
}

export async function checkConsoleHome(page, player, number, frames) {
  const panel = consoleRegion(page);
  await panel.getByText("Ready for a command.").waitFor();
  const welcome = "\nWelcome back, " + player + ".\n";
  const readout = panel.getByLabel("Command scope and action points");
  await readout.waitFor();
  const initial = JSON.parse(Buffer.from(frames.find(([op, data]) => op === 2 && Buffer.from(data, "base64")[0] === 2)[1], "base64").subarray(1));
  assert.equal(initial.boundary, "welcome");
  assert.equal(await readout.locator("code").textContent(), initial.path);
  assert.equal(await readout.locator("dd").nth(1).textContent(), initial.available_ap + " · " + initial.ap_pool + " pool");
  const who = await run(page, "who");
  assert.equal(who, welcome + " #  Name                 Governor\n" +
    String(number).padStart(2) + "  " + player.padEnd(20) + "  0\n");
  const refused = await run(page, "shout console-test", true);
  assert.equal(refused, who + "This command requires God privilege.\n");
  const text = await run(page, "<b>probe</b>");
  assert.equal(text, refused + "Unknown command '<b>probe</b>'. Type 'help' for a list of commands.\n");
  assert.equal(await panel.getByRole("log").locator("b").count(), 0);
  const beforeHelp = frames.length;
  const index = await run(page, "help");
  assert.ok(index.startsWith(text + "Available commands:\n"));
  const listed = index.slice(text.length).split("\n\n")[0].split(/\s+/);
  for (const verb of ["cs", "orbit", "map", "profile", "treasury", "survey"]) assert.ok(listed.includes(verb));
  for (const verb of ["shout", "assault", "zoom", "quit"]) assert.ok(!listed.includes(verb));
  const topic = await run(page, "h su");
  assert.ok(topic.startsWith(index + "Usage: survey\n"));
  assert.match(topic.slice(index.length), /planet your race has explored/);
  const helpFrames = frames.slice(beforeHelp).map(([opcode, data]) => {
    if (opcode === 2 && data) {
      const bytes = Buffer.from(data, "base64");
      if (bytes[0] === 2) return ["scope", JSON.parse(bytes.subarray(1)).boundary];
    }
    return [opcode, data];
  });
  assert.deepEqual(helpFrames, [[1, index.slice(text.length)], ["scope", "command"], [2, ""], [1, topic.slice(index.length)], ["scope", "command"], [2, ""]]);
  const help = panel.getByRole("button", {name:"Help", exact:true});
  const unchanged = frames.length;
  await help.press("Enter");
  const dialog = page.getByRole("dialog", {name:"Command help"});
  const commands = dialog.getByLabel("Command index");
  await commands.waitFor();
  const options = await commands.locator("option:enabled").allTextContents();
  assert.deepEqual(options, listed.filter(name => !["Available","commands:"].includes(name)));
  await commands.selectOption(options[0]);
  await dialog.getByRole("heading", {name:options[0],exact:true}).waitFor();
  await commands.selectOption("cs");
  await dialog.getByText("Fixture note: check your current scope before issuing orders.").waitFor();
  await dialog.getByText("Aliases: c", {exact:true}).waitFor();
  await dialog.getByText(/^Example:/).waitFor();
  await checkShipTypes(page, dialog);
  await page.keyboard.press("Escape");
  await dialog.waitFor({state:"hidden"});
  assert.ok(await help.evaluate(el => el === document.activeElement));
  assert.equal(await panel.getByRole("log").textContent(), topic);
  assert.equal(frames.length, unchanged);
  for (const word of ["q","QuI","quit"]) assert.match(await run(page, word), /Use Sign out to leave the browser session[.]\n$/);
  const input = panel.getByLabel("GB command");
  await input.fill("é".repeat(2049));
  await panel.getByText("Command exceeds the 4096-byte server limit.").waitFor();
  assert.ok(await panel.getByRole("button", { name: "Send" }).isDisabled());
  const prior = await run(page, "cs /");
  assert.equal(await readout.locator("code").textContent(), "/");
  await readout.getByText(/universe pool/).waitFor();
  return prior;
}

// Exercise real catalog reads, native list selection, and keyboard focus in both browser transports.
async function checkShipTypes(page, dialog, olderServer = false) {
  const panel = consoleRegion(page);
  const toggle = dialog.getByRole("button", {name: "Ship types", exact: true});
  const back = dialog.getByRole("button", {name: "Back to command help"});
  const scope = panel.getByLabel("Command scope and action points");
  const transcript = await panel.getByRole("log").textContent();
  const beforeScope = await scope.textContent();
  const draft = panel.getByLabel("GB command");
  const beforeDraft = await draft.inputValue();
  const catalogPath = "**/api/v1/me/help/ship-types";
  const sends = await page.evaluateHandle(() => {
    const send = WebSocket.prototype.send;
    let count = 0;
    WebSocket.prototype.send = function(message) {
      count++;
      return send.call(this, message);
    };
    return { count: () => count, restore: () => { WebSocket.prototype.send = send; } };
  });
  try {
    if (olderServer) {
      await page.route(catalogPath, route => route.fulfill({status:404}), {times:1});
      await toggle.press("Enter");
      await dialog.getByRole("alert").filter({hasText:"Ship type help unavailable."}).waitFor();
      await back.press("Enter");
      await dialog.getByRole("heading", {name:"map", exact:true}).waitFor();
    }

    const reply = page.waitForResponse(r => r.url().endsWith("/api/v1/me/help/ship-types"));
    await toggle.click();
    const response = await reply;
    assert.equal(response.status(), 200);
    assert.equal(response.request().method(), "GET");
    assert.equal(response.headers()["cache-control"], "no-store");
    const data = await response.json();
    const picker = dialog.getByLabel("Ship type", {exact:true});
    await picker.waitFor();
    assert.equal(data.ship_types.length, 41);
    assert.deepEqual(await picker.locator("option:enabled").allTextContents(),
      data.ship_types.map(ship => ship.letter + " — " + ship.name));
    assert.ok(!data.ship_types.some(ship => ["!", "V", "-", "l", ";", "Z"].includes(ship.letter)));
    await dialog.getByText(/general catalog/).waitFor();

    const view = dialog.getByRole("button", {name:"View details"});
    assert.ok(await view.isDisabled());
    await picker.getByRole("option", {name:"T — Terraform Device", exact:true}).click();
    assert.equal(await picker.inputValue(), "T");
    await view.click();
    const terra = dialog.getByRole("heading", {name:"T — Terraform Device", exact:true});
    await terra.waitFor();
    assert.ok(await terra.evaluate(el => el === document.activeElement));
    await dialog.getByText(/conversion clears the sector's population/).waitFor();
    const backToList = dialog.getByRole("button", {name:"Back to ship types"});
    await backToList.click();
    assert.equal(await picker.inputValue(), "T");
    assert.ok(await picker.evaluate(el => el === document.activeElement));

    const letters = data.ship_types.map(ship => ship.letter);
    for (let i = letters.indexOf("T"); i > letters.indexOf("t"); i--) await page.keyboard.press("ArrowUp");
    assert.equal(await picker.inputValue(), "t");
    await page.keyboard.press("Tab");
    assert.ok(await view.evaluate(el => el === document.activeElement));
    await page.keyboard.press("Enter");
    const tanker = dialog.getByRole("heading", {name:"t — Tanker", exact:true});
    await tanker.waitFor();
    assert.ok(await tanker.evaluate(el => el === document.activeElement));
    await dialog.getByText(/collects fuel in gas giant orbit/).waitFor();
    await page.keyboard.press("Tab");
    assert.ok(await backToList.evaluate(el => el === document.activeElement));
    await page.keyboard.press("Enter");
    assert.equal(await picker.inputValue(), "t");
    assert.ok(await picker.evaluate(el => el === document.activeElement));
    await back.press("Enter");
    await dialog.getByLabel("Command index").waitFor();
    assert.equal(await panel.getByRole("log").textContent(), transcript);
    assert.equal(await scope.textContent(), beforeScope);
    assert.equal(await draft.inputValue(), beforeDraft);
    assert.equal(await sends.evaluate(guard => guard.count()), 0);
  } finally {
    await sends.evaluate(guard => guard.restore());
    await sends.dispose();
  }
}

export async function checkConsoleSurvey(page, prior, map) {
  const path = "/" + map.star + "/" + map.planet;
  assert.equal(await consoleRegion(page).getByRole("log").textContent(), prior);
  const transcript = await run(page, "survey");
  assert.ok(transcript.startsWith(prior + "=== " + path + "  (" + map.width + "x" + map.height + ") ===\n"));
  assert.equal(await consoleRegion(page).getByLabel("Command scope and action points").locator("code").textContent(), path);
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByText("Homeworld", { exact: true }).waitFor();
  assert.equal(await consoleRegion(page).getByRole("log").textContent(), transcript);
}

export async function checkLocalScope(page, system, commitSegment) {
  const panel = consoleRegion(page);
  const strip = panel.getByLabel("Command scope and action points");
  const help = panel.getByRole("button", {name:"Help",exact:true});
  await page.route("**/api/v1/me/help",route => route.fulfill({status:503}),{times:1});
  await help.click();
  const dialog = page.getByRole("dialog", {name:"Command help"});
  await dialog.getByRole("alert").waitFor();
  await dialog.getByRole("button", {name:"Retry"}).click();
  await dialog.getByLabel("Command index").selectOption("map");
  await dialog.getByRole("heading", {name:"map", exact:true}).waitFor();
  await checkShipTypes(page, dialog, true);
  await dialog.getByRole("button", {name:"Close"}).click();
  const planet = system.planets.find(p => p.home);
  const path = "/" + system.name + "/" + planet.name;
  await run(page, "cs " + path);
  assert.equal(await strip.locator("code").textContent(), path);
  const available = strip.locator("div").filter({ has: page.getByText("Available AP", { exact: true }) }).locator("dd");
  const before = Number.parseInt(await available.textContent(), 10);
  assert.ok(before > 0);
  assert.match(await run(page, "mobilize 5"), /Mobilization target set to 5%/);
  assert.equal(await available.textContent(), (before - 1) + " · star pool");
  assert.equal(await strip.locator("div").filter({ hasText: "Saved AP" }).locator("dd").textContent(), String(before));
  const transcript = await panel.getByRole("log").textContent();
  commitSegment();
  await strip.getByText("Saved AP").waitFor({ state: "detached" });
  assert.equal(await available.textContent(), (before - 1) + " · star pool");
  assert.equal(await panel.getByRole("log").textContent(), transcript);
}

export async function checkConsoleLifecycle(browser, url, player, otherPlayer) {
  const page = await browser.newPage({ viewport: { width: 375, height: 720 } });
  try {
    const path = "/api/v1/me/console";
    let sockets = 0, sent = 0, drop;
    await page.routeWebSocket("**" + path, ws => {
      sockets++;
      assert.equal(ws.url(), url.replace("http:", "ws:") + path);
      const server = ws.connectToServer();
      let hold = false;
      ws.onMessage(message => {
        if (message === "who") { sent++; hold = true; }
        server.send(message);
      });
      server.onMessage(message => {
        if (!hold) ws.send(message);
        else drop = () => { ws.close({code: 1011}); server.close(); };
      });
    });
    await page.goto(url + "/game/home/");
    const signIn = async (identity = player) => {
      await page.getByLabel("Race name", {exact:true}).fill(identity.name);
      await page.getByLabel("Race password", {exact:true}).fill(identity.passwords[0]);
      await page.getByLabel("Governor password", {exact:true}).fill(identity.passwords[1]);
      await page.getByRole("button", {name:"Sign in",exact:true}).click();
      const status = identity === player ? "Ready for a command." : "This account is not eligible for the command console.";
      await consoleRegion(page).getByText(status).waitFor();
    };
    assert.equal(await consoleRegion(page).count(), 0);
    await signIn();
    const panel = consoleRegion(page);
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await panel.getByRole("log").focus();
    await page.keyboard.press("Tab");
    assert.ok(await panel.getByLabel("GB command").evaluate(el => el === document.activeElement));
    await panel.getByLabel("GB command").fill("who");
    await panel.getByLabel("GB command").press("Enter");
    await panel.getByText("Waiting for the server…").waitFor();
    assert.ok(await panel.getByRole("button", {name:"Send"}).isDisabled());
    await panel.getByLabel("GB command").press("ArrowUp");
    assert.equal(await panel.getByLabel("GB command").inputValue(), "who");
    await panel.getByLabel("GB command").press("Enter");
    assert.equal(sent, 1);
    // Wait for the real game to produce a reply before dropping it in transit.
    for (let i = 0; !drop && i < 100; i++) await new Promise(resolve => setTimeout(resolve, 20));
    assert.ok(drop);
    drop();
    await panel.getByText(/Disconnected\. The last command may have run/).waitFor();
    await page.getByRole("button", {name:"Refresh"}).click();
    await page.getByText("Homeworld", {exact:true}).waitFor();
    assert.deepEqual([sockets, sent], [1, 1]);
    await page.getByRole("button", {name:"Sign out"}).click();
    assert.equal(await consoleRegion(page).count(), 0);
    await signIn(otherPlayer);
    assert.ok(await panel.getByLabel("GB command").isDisabled());
    assert.equal(await panel.getByRole("log").count(), 0);
    await page.getByRole("button", {name:"Sign out"}).click();
    await page.clock.install();
    await page.route("**/auth/login", async route => {
      const response = await route.fetch();
      const json = await response.json();
      json.expires_at = Math.floor(await page.evaluate(() => Date.now()) / 1000) + 60;
      await route.fulfill({ response, json });
    }, {times:1});
    await signIn();
    assert.ok(!(await panel.getByRole("log").textContent()).includes("Governor"));
    await checkEmptyHistory(page);
    await page.clock.fastForward(61000);
    await page.getByText("Session expired. Sign in again.").waitFor();
    assert.equal(await consoleRegion(page).count(), 0);
    assert.deepEqual([sockets, sent], [2, 1]);
    await signIn();
    await page.getByRole("link", { name: "Game status" }).click();
    await page.goBack();
    await page.getByRole("heading", { name: "Player sign-in" }).waitFor();
    assert.equal(await consoleRegion(page).count(), 0);
    assert.deepEqual([sockets, sent], [3, 1]);
  } finally { await page.close(); }
}

// Real ordinary-player login; the controlled socket supplies only the events
// whose timing is significant. Go's admission tests verify their wire sources.
export async function checkConsoleFeedback(t, browser, url, player) {
  async function signIn(page) {
    await page.goto(url + "/game/home/");
    await page.getByLabel("Race name", {exact:true}).fill(player.name);
    await page.getByLabel("Race password", {exact:true}).fill(player.passwords[0]);
    await page.getByLabel("Governor password", {exact:true}).fill(player.passwords[1]);
    await page.getByRole("button", {name:"Sign in",exact:true}).click();
  }
  await t.test("system entry follows the latest displayed map and serializes with console commands", async () => {
    const page = await browser.newPage();
    try {
      let socket;
      const lines = [];
      const wire = new EventEmitter();
      const nextLine = () => once(wire, "line", {signal:AbortSignal.timeout(5000)});
      const done = () => socket.send(Buffer.alloc(0));
      await page.routeWebSocket("**/api/v1/me/console", ws => {
        socket = ws;
        ws.onMessage(() => { done(); ws.onMessage(line => { lines.push(line); wire.emit("line",line); }); });
      });
      const stars = [{id:0,name:"Solis",x:10,y:10}, {id:1,name:"Sol",x:20,y:20}];
      await page.route("**/api/v1/me/systems", route => route.fulfill({json:{stars}}));
      await page.route(/\/api\/v1\/me\/systems\/[01]$/, route => {
        const id = Number(route.request().url().at(-1));
        return route.fulfill({json:{id,name:stars[id].name,planets:[]}});
      });
      await signIn(page);
      const panel = consoleRegion(page);
      const ready = () => panel.getByText("Ready for a command.", {exact:true}).waitFor();
      const input = panel.getByLabel("GB command");
      const open = async index => {
        await page.getByRole("navigation",{name:"Signed-in views"}).getByRole("button",{name:"Universe"}).click();
        await page.getByRole("button",{name:`Open ${stars[index].name} at ${stars[index].x}, ${stars[index].y}`}).click();
        await page.getByRole("region",{name:stars[index].name,exact:true}).waitFor();
      };
      await ready();
      await input.fill("who");
      await input.press("Enter");
      await panel.getByText("Waiting for the server…").waitFor();
      await input.fill("draft");
      await open(0);
      await open(1);
      assert.deepEqual(lines, ["who"]);
      const first = nextLine();
      done();
      assert.deepEqual(await first, ["cs #star:1"]);
      await panel.getByText("Setting command scope to the displayed system…").waitFor();
      // Stale replies may finish after the user opens a different system.
      await open(0);
      await input.press("Enter");
      assert.deepEqual(lines, ["who", "cs #star:1"]);
      const latest = nextLine();
      socket.send("cs: bad scope.\n");
      done();
      await panel.getByRole("log").getByText("cs: bad scope.").waitFor();
      await panel.getByText("Setting command scope to the displayed system…").waitFor();
      assert.deepEqual(await latest, ["cs #star:0"]);
      assert.deepEqual(lines, ["who", "cs #star:1", "cs #star:0"]);
      assert.equal(await panel.getByRole("alert").count(),0);
      socket.send("cs: system unavailable.\n");
      done();
      await panel.getByRole("alert").getByText(/Could not confirm command scope for Solis/).waitFor();
      await ready();
      assert.equal(await input.inputValue(),"draft");
      await input.press("ArrowUp");
      assert.equal(await input.inputValue(),"who");
      await input.press("ArrowDown");
      await page.getByRole("button",{name:"Refresh",exact:true}).click();
      await page.getByRole("region",{name:"Solis",exact:true}).waitFor();
      await ready();
      assert.deepEqual(lines, ["who", "cs #star:1", "cs #star:0"]);
      // A requested system that never opens must not acquire console scope.
      const universe = page.getByRole("navigation",{name:"Signed-in views"}).getByRole("button",{name:"Universe"});
      await universe.click();
      await page.route("**/api/v1/me/systems/1", route => route.fulfill({status:404}), {times:1});
      await page.getByRole("button",{name:"Open Sol at 20, 20"}).click();
      await page.getByText("This system is no longer visible.").waitFor();
      assert.deepEqual(lines, ["who", "cs #star:1", "cs #star:0"]);

      const outstanding = nextLine();
      await open(0);
      assert.deepEqual(await outstanding, ["cs #star:0"]);
      socket.close({code:1012});
      await panel.getByText("Disconnected. Sign in again to reconnect.",{exact:true}).waitFor();
      await open(1);
      assert.equal(lines.length, 4);
      await page.getByRole("button",{name:"Sign out"}).click();
      await signIn(page);
      await ready();
      assert.equal(lines.length, 4, "a fresh login must not replay the old visit");
      const newVisit = nextLine();
      await open(1);
      assert.deepEqual(await newVisit, ["cs #star:1"]);
      const home = page.getByRole("navigation",{name:"Signed-in views"}).getByRole("button",{name:"Home system"});
      await home.click();
      const surfaceURL = "**/api/v1/me/home-system/planets/*/surface";
      const read = page.waitForResponse(surfaceURL);
      await page.getByRole("button", {name:/^Survey .*orbit /}).first().click();
      const planet = await (await read).json();
      await page.getByRole("heading", {name:"Planetary holdings"}).waitFor();
      // Star completion releases the queued planet visit before the next player command.
      const planetEntry = nextLine();
      done();
      assert.deepEqual(await planetEntry, ["cs #planet:" + planet.system + "/" + planet.orbit]);
      await panel.getByText("Setting command scope to the displayed planet…").waitFor();
      await input.fill("map");
      assert.ok(await panel.getByRole("button",{name:"Send",exact:true}).isDisabled());
      await input.press("Enter");
      assert.equal(lines.at(-1), "cs #planet:" + planet.system + "/" + planet.orbit);
      await open(0);
      const backAtStar = nextLine();
      socket.send("cs: planet unavailable.\n");
      done();
      assert.deepEqual(await backAtStar, ["cs #star:0"]);
      socket.send(Buffer.concat([Buffer.from([2]), Buffer.from(JSON.stringify({
        boundary:"command", scope:"star", path:"/Solis", ap_pool:"star", available_ap:4, durable_ap:4,
      }))]));
      done();
      await ready();
      assert.equal(await panel.getByRole("alert").count(),0);
      const beforeFailedRead = lines.slice();
      await home.click();
      await page.route(surfaceURL, route => route.fulfill({status:404}), {times:1});
      await page.getByRole("button", {name:/^Survey .*orbit /}).first().click();
      await page.getByText("This planet is no longer visible.").waitFor();
      await ready();
      assert.deepEqual(lines,beforeFailedRead);
      const retryEntry = nextLine();
      await page.getByRole("button",{name:"Retry",exact:true}).click();
      assert.deepEqual(await retryEntry, ["cs #planet:" + planet.system + "/" + planet.orbit]);
      socket.send("cs: planet unavailable.\n");
      done();
      await panel.getByRole("alert").getByText("Could not confirm command scope for " + planet.star + "/" + planet.planet +
        ". Check your scope before sending a command.", {exact:true}).waitFor();
      await ready();
      assert.equal(lines.length, beforeFailedRead.length + 1);
    } finally { await page.close(); }
  });
  for (const stage of ["before welcome", "idle after welcome"]) {
    await t.test("disconnect " + stage + " reports no uncertain command", async () => {
      const page = await browser.newPage();
      try {
        let socket;
        let commands = 0;
        await page.routeWebSocket("**/api/v1/me/console", ws => {
          socket = ws;
          ws.onMessage(() => {
            if (stage === "before welcome") ws.close({ code: 1011 });
            else ws.send(Buffer.alloc(0));
            ws.onMessage(() => { commands++; });
          });
        });
        await signIn(page);
        const panel = consoleRegion(page);
        if (stage === "idle after welcome") {
          await panel.getByText("Ready for a command.").waitFor();
          socket.close({ code: 1012 });
        }
        await panel.getByText("Disconnected. Sign in again to reconnect.", {exact:true}).waitFor();
        assert.equal(commands, 0);
      } finally { await page.close(); }
    });
  }
  await t.test("ticket pool busy preserves Home and explains a fresh sign-in", async () => {
    const page = await browser.newPage();
    try {
      let sockets = 0;
      page.on("websocket", () => { sockets++; });
      await page.route("**/auth/login", async route => {
        const response = await route.fetch();
        const json = await response.json();
        delete json.command_ticket;
        await route.fulfill({ response, headers: { ...response.headers(), "X-GB-Console-Status": "busy" }, json });
      }, { times: 1 });
      await signIn(page);
      await page.getByText("Homeworld", {exact:true}).waitFor();
      await consoleRegion(page).getByText(/Wait 30 seconds, then sign out and sign in again/).waitFor();
      assert.equal(sockets, 0);
      await page.getByRole("button", {name:"Sign out"}).click();
      // A previous server returns only the read token and no status hint.
      await page.route("**/auth/login", async route => {
        const response = await route.fetch();
        const { token } = await response.json();
        await route.fulfill({ response, json: { token } });
      }, { times: 1 });
      await signIn(page);
      await page.getByText("Homeworld", {exact:true}).waitFor();
      await consoleRegion(page).getByText("Command access is unavailable for this sign-in.").waitFor();
      assert.equal(sockets, 0);
      await page.getByRole("button", {name:"Sign out"}).click();
      await signIn(page);
      await consoleRegion(page).getByText("Ready for a command.").waitFor();
      assert.equal(sockets, 1);
    } finally { await page.close(); }
  });
  await t.test("interleaved notice preserves multiline reply, fresh announcements and keyboard focus", async () => {
    const page = await browser.newPage();
    try {
      let socket;
      await page.routeWebSocket("**/api/v1/me/console", ws => {
        socket = ws;
        ws.onMessage(() => {
          ws.send("Welcome\n");
          ws.send(Buffer.alloc(0));
          ws.onMessage(command => {
            assert.equal(command, "who");
            ws.send("line one\n");
            ws.send(Buffer.from("\x01turn notice\n"));
            ws.send(Buffer.concat([Buffer.from([2]), Buffer.from(JSON.stringify({
              boundary: "turn", scope: "ship", path: "/Sol/#17", ap_pool: "star", available_ap: 0, durable_ap: null,
            }))]));
          });
        });
      });
      await signIn(page);
      const panel = consoleRegion(page);
      const transcript = panel.getByRole("log", {name:"Server replies"});
      const live = panel.getByRole("status", {name:"Latest server reply"});
      const notices = panel.getByRole("list", {name:"Game notices"});
      await panel.getByText("Ready for a command.").waitFor();
      assert.equal(await live.textContent(), "Welcome\n");
      assert.equal(await transcript.getAttribute("aria-live"), "off");
      assert.equal(await live.getAttribute("aria-live"), "polite");
      assert.equal(await live.getAttribute("aria-relevant"), "additions");
      assert.equal(await notices.getAttribute("aria-live"), "polite");
      await transcript.focus();
      await page.keyboard.press("Tab");
      const input = panel.getByLabel("GB command");
      assert.ok(await input.evaluate(el => el === document.activeElement));
      await input.fill("who");
      await input.press("Enter");
      const scope = panel.getByLabel("Command scope and action points");
      await scope.getByText("/Sol/#17").waitFor();
      assert.equal(await scope.getAttribute("aria-live"), "off");
      assert.equal(await scope.locator("dd").nth(1).textContent(), "0 · star pool");
      assert.equal(await scope.locator("dd").last().textContent(), "Unavailable");
      await notices.getByText("turn notice").waitFor();
      await panel.getByText("Waiting for the server…").waitFor();
      assert.equal(await live.textContent(), "Welcome\n");
      assert.equal(await transcript.textContent(), "Welcome\nline one\n");
      socket.send("  line two\n");
      socket.send(Buffer.alloc(0));
      await panel.getByText("Ready for a command.").waitFor();
      assert.equal(await live.textContent(), "line one\n  line two\n");
      assert.equal(await transcript.textContent(), "Welcome\nline one\n  line two\n");
      assert.equal(await notices.getByRole("listitem").textContent(), "turn notice\n");
      const headings = panel.getByRole("heading", {name:/^(Game notices|Server replies)$/});
      const regions = headings.or(notices).or(transcript);
      assert.deepEqual(await regions.evaluateAll(elements =>
        elements.map(el => el.matches("h3") ? el.textContent : el.tagName)),
      ["Game notices", "UL", "Server replies", "PRE"], "notices precede replies in reading order");
      assert.ok(await notices.isVisible());
      assert.ok(await transcript.isVisible());
      const noticeBox = await notices.boundingBox();
      const replyBox = await transcript.boundingBox();
      assert.ok(noticeBox && replyBox && noticeBox.y + noticeBox.height <= replyBox.y,
        "notices appear above replies");
      assert.ok(await input.evaluate(el => el === document.activeElement));
      socket.close({code:1012});
      await panel.getByText("Disconnected. Sign in again to reconnect.", {exact:true}).waitFor();
      assert.equal(await scope.count(), 0);
    } finally { await page.close(); }
  });
}
