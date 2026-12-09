import assert from "node:assert/strict";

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

export async function checkConsoleHome(page, player, number, frames) {
  const panel = consoleRegion(page);
  await panel.getByText("Ready for a command.").waitFor();
  const welcome = "\nWelcome back, " + player + ".\n";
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
  for (const verb of ["shout", "assault", "zoom"]) assert.ok(!listed.includes(verb));
  const topic = await run(page, "h su");
  assert.ok(topic.startsWith(index + "Usage: survey\n"));
  assert.match(topic.slice(index.length), /planet your race has explored/);
  assert.deepEqual(frames.slice(beforeHelp), [[1, index.slice(text.length)], [2, ""], [1, topic.slice(index.length)], [2, ""]]);
  const input = panel.getByLabel("GB command");
  await input.fill("é".repeat(2049));
  await panel.getByText("Command exceeds the 4096-byte server limit.").waitFor();
  assert.ok(await panel.getByRole("button", { name: "Send" }).isDisabled());
  return run(page, "cs /"); // Changes server-owned scope, without a text reply.
}

export async function checkConsoleSurvey(page, prior) {
  assert.equal(await consoleRegion(page).getByRole("log").textContent(), prior);
  assert.equal(await run(page, "survey"), prior + "Scope must be a planet to survey.\n");
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByText("Homeworld", { exact: true }).waitFor();
  assert.equal(await consoleRegion(page).getByRole("log").textContent(), prior + "Scope must be a planet to survey.\n");
}

export async function checkConsoleLifecycle(browser, url, player) {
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
    const signIn = async () => {
      await page.getByLabel("Race name", {exact:true}).fill(player.name);
      await page.getByLabel("Race password", {exact:true}).fill(player.passwords[0]);
      await page.getByLabel("Governor password", {exact:true}).fill(player.passwords[1]);
      await page.getByRole("button", {name:"Sign in",exact:true}).click();
      await consoleRegion(page).getByText("Ready for a command.").waitFor();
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
    await page.clock.install();
    await page.route("**/auth/login", async route => {
      const response = await route.fetch();
      const json = await response.json();
      json.expires_at = Math.floor(await page.evaluate(() => Date.now()) / 1000) + 60;
      await route.fulfill({ response, json });
    }, {times:1});
    await signIn();
    assert.ok(!(await panel.getByRole("log").textContent()).includes("Governor"));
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
      assert.ok(await input.evaluate(el => el === document.activeElement));
      socket.close({code:1012});
      await panel.getByText("Disconnected. Sign in again to reconnect.", {exact:true}).waitFor();
    } finally { await page.close(); }
  });
}
