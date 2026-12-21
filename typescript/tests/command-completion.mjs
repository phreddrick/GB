import assert from "node:assert/strict";

const endpoint = "/api/v1/me/completion";

export async function checkCommandCompletion(page, system, shipNumber, touch = false) {
  const panel = page.getByRole("region", { name: "Command console" });
  const input = panel.getByLabel("GB command");
  const toggle = panel.getByRole("button", { name: "Complete", exact: true });
  const list = panel.getByRole("listbox", { name: "Command completions" });
  await panel.getByText("Ready for a command.").waitFor();
  // A prior Survey can leave this governor at the home planet. The stale
  // completion witness below needs two genuinely different server scopes.
  await input.fill("cs /");
  await input.press("Enter");
  await panel.getByLabel("Command scope and action points").locator("code").getByText("/", {exact:true}).waitFor();
  await panel.getByText("Ready for a command.").waitFor();
  const transcript = await panel.getByRole("log").textContent();
  const currentScope = await panel.getByLabel("Command scope and action points").textContent();
  const operation = async (method = "click") => {
    const pending = page.waitForResponse(resp => new URL(resp.url()).pathname === endpoint);
    if (method === "click") await toggle.click();
    else await input.press(method);
    const response = await pending;
    assert.equal(response.status(), 200);
    assert.equal(response.headers()["cache-control"], "no-store");
    assert.equal(response.request().method(), "GET");
    assert.equal(new URL(response.url()).search, "");
    assert.equal(response.request().postData(), null);
    return response.json();
  };

  await input.fill("TreAs");
  await operation("Tab");
  await page.waitForFunction(() => document.querySelector('input[role="combobox"]').value === "treasury ");
  await input.fill("ex");
  await operation("Control+Space");
  await list.waitFor();
  await list.getByRole("option", { name: "examine", exact: true }).waitFor();
  await list.getByRole("option", { name: "explore", exact: true }).waitFor();
  await input.press("ArrowDown");
  assert.equal(await list.getByRole("option", { selected: true }).count(), 1);
  await input.press("Enter");
  assert.equal(await input.inputValue(), "examine ");
  assert.equal(await panel.getByRole("log").textContent(), transcript);
  await input.fill("ex");
  await operation("Tab");
  await list.waitFor();
  await input.press("Escape");
  await list.waitFor({ state: "hidden" });
  await operation("Control+Space");
  await list.waitFor();
  await input.press("Tab");
  assert.ok(await panel.getByRole("button", { name: "Send" }).evaluate(el => el === document.activeElement));

  for (const letter of ["T", "t"]) {
    await input.fill("eXaMiNe " + letter);
    await operation("Tab");
    await page.waitForFunction(value => document.querySelector('input[role="combobox"]').value === value, "eXaMiNe " + letter + " ");

  }

  await input.fill("  ORBxxx marker tail");
  await input.evaluate(el => el.setSelectionRange(5, 5));
  await operation("Tab");
  await page.waitForFunction(() => document.querySelector('input[role="combobox"]').value === "  orbit marker tail");
  await page.waitForFunction(() => document.querySelector('input[role="combobox"]').selectionStart === 7);

  await input.fill("cs /");
  const known = await operation();
  assert.ok(known.places.some(choice => choice.value === "/" + system.name));
  assert.ok(!known.commands.quit && !known.commands.shout && !known.commands.zoom);
  const systemOption = list.getByRole("option", { name: "/" + system.name, exact: true });
  if (touch) await systemOption.tap();
  else await systemOption.click();
  assert.equal(await input.inputValue(), "cs /" + system.name + " ");

  const planet = system.planets.find(p => p.home);
  const draft = "cs /" + system.name + "/" + planet.name;
  let release;
  const holdAcrossScope = new Promise(resolve => { release = resolve; });
  await page.route("**" + endpoint, async route => {
    await holdAcrossScope;
    await route.fulfill({ json: known }).catch(() => {});
  }, { times: 1 });
  try {
    await input.fill(draft);
    const pending = page.waitForRequest(request => new URL(request.url()).pathname === endpoint);
    await input.press("Control+Space");
    await pending;
    await panel.getByText("Loading completions…", { exact: true }).waitFor();
    // Explicit Send cancels the pending completion read.
    await panel.getByRole("button", { name: "Send", exact: true }).click();
    await page.waitForFunction(() => document.querySelector('input[role="combobox"]').value === "", undefined, { timeout: 5000 }).catch(async error => {
      throw new Error("Send preserved the draft: " + await input.inputValue() + ". " + await panel.getByRole("status").allTextContents(), { cause: error });
    });
  } finally {
    release();
  }
  const scope = panel.getByLabel("Command scope and action points");
  await scope.locator("code").getByText("/" + system.name + "/" + planet.name, { exact: true }).waitFor();
  assert.equal(await list.count(), 0);
  const afterScopeChange = await panel.getByRole("log").textContent();
  // A response captured before the scope change must never offer its options.
  await page.route("**" + endpoint, route => route.fulfill({ json: known }), { times: 1 });
  await input.fill("ex");
  await input.press("Control+Space");
  await panel.getByText("Command scope changed. Try again after the console updates.", { exact: true }).waitFor();
  assert.equal(await list.count(), 0);
  await input.fill("order #");
  const scoped = await operation("Tab");
  assert.ok(scoped.ships.some(choice => choice.value === "#" + shipNumber));
  await page.waitForFunction(value => document.querySelector('input[role="combobox"]').value === value, "order #" + shipNumber + " ");

  await input.fill("route 1 lo");
  await operation("Tab");
  await page.waitForFunction(() => document.querySelector('input[role="combobox"]').value === "route 1 load ");
  await input.fill("telegram * fixture secret draft");
  await operation("Control+Space");
  await panel.getByText("Type the message.", { exact: true }).waitFor();
  assert.equal(await list.count(), 0);
  assert.equal(await input.inputValue(), "telegram * fixture secret draft");

  let arrived, releaseDraft;
  const held = new Promise(resolve => { arrived = resolve; });
  const delayResult = new Promise(resolve => { releaseDraft = resolve; });
  await page.route("**" + endpoint, async route => {
    arrived();
    await delayResult;
    await route.fulfill({ json: scoped }).catch(() => {});
  }, { times: 1 });
  await input.fill("ex");
  await input.press("Tab");
  await held;
  await input.fill("untouched");
  releaseDraft();
  await input.press("Control+Space");
  await panel.getByText("No suggestions.", { exact: true }).waitFor();
  assert.equal(await list.count(), 0);
  assert.equal(await input.inputValue(), "untouched");
  assert.equal(await panel.getByRole("log").textContent(), afterScopeChange);

  await page.getByRole("button", { name: "Universe", exact: true }).click();
  await page.getByRole("heading", { name: "Universe" }).first().waitFor();
  await input.fill("prof");
  await operation("Tab");
  await page.waitForFunction(() => document.querySelector('input[role="combobox"]').value === "profile ");
  assert.equal(await panel.getByRole("log").textContent(), afterScopeChange);
  assert.notEqual(await scope.textContent(), currentScope);
  assert.ok((await panel.getByRole("log").textContent()).startsWith(transcript));
  await page.getByRole("navigation", { name: "Signed-in views" }).getByRole("button", { name: "Home system", exact: true }).click();
  await page.getByText("Homeworld", { exact: true }).waitFor();
  // Restore the scope expected by the surrounding tests.
  await input.fill("cs /");
  await input.press("Enter");
  await scope.locator("code").getByText("/", { exact: true }).waitFor();
  return panel.getByRole("log").textContent();
}
