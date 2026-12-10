import assert from "node:assert/strict";

const nav = page => page.getByRole("navigation", { name: "Signed-in views" });
const openView = (page, name) => nav(page).getByRole("button", { name, exact: true }).click();

export async function checkPlayerDisplays(page, base, player, placement, homeName) {
  const log = page.getByRole("log");
  const transcript = await log.count() ? await log.textContent() : null;
  const scope = page.getByLabel("Command scope and action points");
  const beforeScope = transcript === null ? null : await scope.textContent();
  const universe = page.waitForResponse(base + "/api/v1/me/universe");
  await openView(page, "Universe");
  const response = await universe;
  assert.equal(response.status(), 200);
  assert.equal(response.headers()["cache-control"], "no-store");
  const { stars } = await response.json();
  assert.deepEqual(stars.map(s => s.name), [homeName]); // Exactly one explored star per fixture race.
  assert.deepEqual(Object.keys(stars[0]).sort(), ["name", "x", "y"]);
  const picker = page.getByLabel("Selected system");
  await picker.waitFor();
  if (beforeScope !== null) assert.equal(await scope.textContent(), beforeScope);
  assert.deepEqual(await picker.locator("option").allTextContents(), [`${homeName} (${stars[0].x}, ${stars[0].y})`]);
  assert.equal(await page.getByRole("button", { name: /^Select .* at / }).count(), 1);
  if (process.env.GB_UNIVERSE_SCREENSHOT) await page.screenshot({ path: process.env.GB_UNIVERSE_SCREENSHOT });
  const profile = page.waitForResponse(base + "/api/v1/me/race-profile");
  await openView(page, "Race profile");
  const result = await profile;
  assert.equal(result.status(), 200);
  assert.equal(result.headers()["cache-control"], "no-store");
  const data = await result.json();
  assert.deepEqual(Object.keys(data).sort(), ["controlled_planets", "fighters", "mass", "metabolism", "morale", "name", "player", "tech"]);
  assert.equal(data.name, player.name);
  assert.equal(data.player, placement.player_num);
  for (const key of ["fighters", "mass", "metabolism"]) assert.equal(data[key], player.attributes[key]);
  const panel = page.getByRole("region", { name: player.name, exact: true });
  await panel.getByRole("heading", { name: data.name, exact: true }).waitFor();
  assert.deepEqual(await panel.locator("dd").allTextContents(),
    [data.tech, data.morale, data.controlled_planets, data.fighters, data.metabolism, data.mass].map(String));
  const emblem = panel.getByRole("img", { name: player.name + " race emblem" });
  if (beforeScope !== null) assert.equal(await scope.textContent(), beforeScope);
  const mark = await emblem.locator("g").innerHTML();
  assert.ok(mark.includes("<rect"));
  if (process.env.GB_PROFILE_SCREENSHOT) await page.screenshot({ path: process.env.GB_PROFILE_SCREENSHOT });
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await emblem.waitFor();
  assert.equal(await emblem.locator("g").innerHTML(), mark);
  await page.getByRole("link", { name: "Home system" }).click();
  await page.getByRole("heading", { name: homeName, exact: true }).waitFor();
  if (transcript !== null) assert.equal(await log.textContent(), transcript);
  return mark;
}

export async function checkChartInteraction(page, base) {
  const path = base + "/api/v1/me/universe";
  const viewport = page.viewportSize();
  await page.setViewportSize({ width: 375, height: 720 });
  try {
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route(path, async route => {
      await gate;
      await route.fulfill({ json: { stars: [] } });
    }, { times: 1 });
    await openView(page, "Universe");
    try { await page.getByText("Reading universe…").waitFor(); } finally { release(); }
    await page.getByRole("heading", { name: "No explored systems" }).waitFor();
    await page.route(path, route => route.fulfill({ json: { stars: [{ name: "Incomplete" }] } }), { times: 1 });
    await page.getByRole("button", { name: "Refresh" }).click();
    await page.getByRole("alert").filter({ hasText: "Universe unavailable" }).waitFor();
    const stars = [{ name: "West", x: -120, y: -10 }, { name: "North", x: 10, y: 80 }];
    await page.route(path, route => route.fulfill({ json: { stars } }), { times: 1 });
    await page.getByRole("button", { name: "Retry" }).click();
    const picker = page.getByLabel("Selected system");
    await picker.focus();
    await page.keyboard.press("ArrowDown");
    const north = page.getByRole("button", { name: "Select North at 10, 80" });
    const west = page.getByRole("button", { name: "Select West at -120, -10" });
    assert.equal(await north.getAttribute("aria-pressed"), "true");
    const a = await north.boundingBox(), b = await west.boundingBox();
    assert.ok(a.x > b.x && a.y < b.y);
    await west.click();
    assert.equal(await picker.inputValue(), "0");
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await openView(page, "Race profile");
    await page.getByRole("img", { name: /race emblem$/ }).waitFor();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await openView(page, "Home system");
    await page.getByText("Homeworld", { exact: true }).waitFor();
  } finally {
    await page.setViewportSize(viewport);
  }
}
