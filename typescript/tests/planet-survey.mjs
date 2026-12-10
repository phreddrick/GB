import assert from "node:assert/strict";

export async function checkPlayerSurvey(page, homeURL, system, authorization) {
  const planet = system.planets.find(p => p.home);
  const surveyURL = orbit => homeURL + "/planets/" + orbit + "/survey";
  const selected = page.waitForResponse(surveyURL(planet.orbit));
  await page.getByRole("button", { name: `Survey ${planet.name}, orbit ${planet.orbit}`, exact: true }).click();
  const response = await selected;
  assert.equal(response.status(), 200);
  assert.equal(response.headers()["cache-control"], "no-store");
  const survey = await response.json();
  assert.deepEqual([survey.star, survey.planet, survey.orbit], [system.name, planet.name, planet.orbit]);
  assert.equal(survey.sectors.length, planet.sectors);
  assert.ok(survey.sectors.length > 0);
  await page.getByRole("heading", { name: "Planetary holdings" }).waitFor();
  assert.equal(await page.locator("table tbody tr").count(), survey.sectors.length);
  assert.equal(await page.locator("dd").first().innerText(), await page.evaluate(n => n.toLocaleString(), survey.holdings.population));
  await checkSurfaceProjection(page, survey);
  // The seeded home has at least two orbits. Only its placed planet is explored.
  const unseen = planet.orbit === 1 ? 2 : 1;
  assert.ok(!system.planets.some(p => p.orbit === unseen));
  const hidden = await page.request.get(surveyURL(unseen), { headers: { Authorization: authorization } });
  const absent = await page.request.get(surveyURL(10), { headers: { Authorization: authorization } });
  assert.equal(hidden.status(), 404);
  assert.equal(absent.status(), 404);
  assert.equal(await hidden.text(), await absent.text());
  assert.equal((await page.request.get(surveyURL(planet.orbit))).status(), 401);
  if (process.env.GB_SURVEY_SCREENSHOT) await page.screenshot({ path: process.env.GB_SURVEY_SCREENSHOT, fullPage: true });
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByRole("heading", { name: system.name, exact: true }).waitFor();
  return survey;
}

// Check the complete display against the response, including every omitted coordinate.
async function checkSurfaceProjection(page, { width, height, sectors }) {
  const map = page.getByRole("region", { name: "Surface map" });
  const rows = await map.locator(".surface-row").evaluateAll(rows => rows.map(row =>
    Array.from(row.children, cell => cell.outerHTML)));
  assert.equal(rows.length, height + 1);
  assert.ok(rows.every(row => row.length === width + 1));
  const legend = page.getByRole("list", { name: "Surface legend" });
  const unknown = await legend.locator(".tile-unlisted").evaluate(el => el.outerHTML);
  const controlled = new Map(sectors.map(s => [s.y * width + s.x, s.terrain]));
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const tile = rows[y + 1][x + 1];
      const terrain = controlled.get(y * width + x);
      if (terrain === undefined) assert.equal(tile, unknown);
      else assert.ok(tile.includes("tile-" + terrain + '"'), `(${x}, ${y}) should show ${terrain}`);
    }
  }
}

export async function checkSurveyTiles(page, homeURL, survey) {
  const url = homeURL + "/planets/" + survey.orbit + "/survey";
  const terrains = ["sea", "land", "mountain", "gas", "ice", "forest", "desert", "plated", "wasted", "unknown"];
  const surface = { ...survey, width: 21, height: 3,
    sectors: terrains.map((terrain, i) => ({ x: i * 2, y: i % 3, terrain })) };
  const originalSize = page.viewportSize();
  await page.setViewportSize({ width: 320, height: 700 });
  await page.route(url, route => route.fulfill({ json: surface }), { times: 1 });
  await page.getByRole("button", { name: `Survey ${survey.planet}, orbit ${survey.orbit}`, exact: true }).click();
  const table = page.getByRole("table", { name: "Controlled sectors" });
  const summary = page.getByText("Show controlled sector list", { exact: true });
  await summary.waitFor();
  assert.equal(await summary.evaluate(el => el.parentElement.open), false);
  assert.equal(await table.count(), 0);
  await checkSurfaceProjection(page, surface);
  const map = page.getByRole("region", { name: "Surface map" });
  assert.equal(await map.getAttribute("aria-describedby"), "surface-guide");
  assert.match(await page.locator("#surface-guide").innerText(), /Unlisted coordinates are unknown/);
  assert.equal(await map.locator(".surface-chart").getAttribute("aria-hidden"), "true");

  const palette = await page.getByRole("list", { name: "Surface legend" }).getByRole("listitem").evaluateAll(items => {
    function luminance(rgb) {
      const [r, g, b] = rgb.match(/\d+/g).map(n => Number(n) / 255)
        .map(c => c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4);
      return .2126 * r + .7152 * g + .0722 * b;
    }
    return items.map(item => {
      const chip = item.querySelector(".surface-tile");
      const style = getComputedStyle(chip);
      const a = luminance(style.color), b = luminance(style.backgroundColor);
      return { symbol: chip.textContent, fill: style.backgroundColor, ink: style.color, text: item.lastChild.textContent,
        contrast: (Math.max(a, b) + .05) / (Math.min(a, b) + .05) };
    });
  });
  assert.equal(palette.length, terrains.length + 1);
  assert.equal(new Set(palette.map(c => c.symbol)).size, palette.length);
  assert.equal(new Set(palette.map(c => c.fill)).size, palette.length);
  const labels = terrains.map(terrain => terrain === "unknown" ? "Controlled · terrain unknown" :
    terrain[0].toUpperCase() + terrain.slice(1));
  assert.deepEqual(palette.map(c => c.text).sort(), [...labels, "Unknown"].sort());
  assert.ok(palette.every(c => c.contrast >= 4.5));
  for (const [kind, label, fill] of [
    ["sea", "Sea", "rgb(71, 153, 237)"],
    ["ice", "Ice", "rgb(243, 248, 253)"],
    ["land", "Land", "rgb(136, 83, 47)"],
    ["unlisted", "Unknown", "rgb(38, 53, 48)"],
  ]) {
    const chip = palette.find(entry => entry.text === label);
    assert.equal(chip.fill, fill, label + " legend background");
    const tile = await map.locator(".tile-" + kind).first().evaluate(el => {
      const style = getComputedStyle(el);
      return [style.backgroundColor, style.color, el.textContent];
    });
    assert.deepEqual(tile, [fill, chip.ink, chip.symbol], label + " map tile");
  }
  const coords = await map.locator(".surface-row").evaluateAll(rows => {
    const cell = (x, y) => rows[y + 1].children[x + 1].getBoundingClientRect();
    const land = cell(2, 1), origin = cell(0, 0);
    return [land.x > origin.x, land.y > origin.y, cell(2, 0).x === land.x, cell(0, 1).y === land.y];
  });
  assert.deepEqual(coords, [true, true, true, true]);
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  assert.ok(await map.evaluate(el => el.scrollWidth > el.clientWidth));
  await page.getByRole("button", { name: "Sign out" }).focus();
  await page.keyboard.press("Tab");
  assert.ok(await map.evaluate(el => el === document.activeElement && el.matches(":focus-visible")));
  await page.keyboard.press("ArrowRight");
  await page.waitForFunction(() => document.activeElement.scrollLeft > 0);
  if (process.env.GB_SURVEY_MOBILE_SCREENSHOT) {
    await page.screenshot({ path: process.env.GB_SURVEY_MOBILE_SCREENSHOT, fullPage: true });
  }
  await page.emulateMedia({ forcedColors: "active" });
  assert.ok(await page.evaluate(() => matchMedia("(forced-colors: active)").matches));
  const symbols = await map.locator(".surface-tile").allInnerTexts();
  assert.deepEqual(new Set(symbols), new Set(palette.map(c => c.symbol)));
  await page.emulateMedia({ forcedColors: "none" });
  await page.keyboard.press("Tab");
  assert.ok(await summary.evaluate(el => el === document.activeElement && el.matches(":focus-visible")));
  await page.keyboard.press("Enter");
  await table.waitFor();
  assert.deepEqual(await table.getByRole("columnheader").allTextContents(), ["X", "Y", "Surface"]);
  assert.deepEqual(await table.getByRole("cell").allTextContents(),
    surface.sectors.flatMap(s => [String(s.x), String(s.y), s.terrain]));
  assert.equal(await table.getByRole("row").count(), surface.sectors.length + 1);
  await page.keyboard.press("Space");
  assert.equal(await summary.evaluate(el => el === document.activeElement && !el.parentElement.open), true);
  assert.equal(await table.count(), 0);
  await page.setViewportSize(originalSize);
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByRole("heading", { name: survey.star, exact: true }).waitFor();
}

export async function checkSurveyRecovery(page, homeURL, survey, ctl) {
  const url = homeURL + "/planets/" + survey.orbit + "/survey";
  const refresh = page.getByRole("button", { name: "Refresh", exact: true });
  const retry = page.getByRole("button", { name: "Retry" });
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route(url, async route => {
    await gate;
    await route.fulfill({ json: { ...survey, sectors: [] } });
  }, { times: 1 });
  await page.getByRole("button", { name: `Survey ${survey.planet}, orbit ${survey.orbit}`, exact: true }).click();
  try {
    await page.getByRole("status").filter({ hasText: "Reading planet survey" }).waitFor();
  } finally { release(); }
  await page.getByText("No controlled sectors on this planet.").waitFor();
  assert.equal(await page.getByText("Show controlled sector list", { exact: true }).count(), 0);
  await checkSurfaceProjection(page, { ...survey, sectors: [] });
  assert.deepEqual(await page.getByRole("list", { name: "Surface legend" }).getByRole("listitem").allTextContents(), ["–Unknown"]);
  await page.route(url, route => route.fulfill({ json: { ...survey, sectors: [{ x: survey.width, y: 0, terrain: "land" }] } }), { times: 1 });
  await refresh.click();
  await page.getByRole("alert").filter({ hasText: "Survey unavailable" }).waitFor();
  assert.equal(await page.getByRole("heading", { name: "Planetary holdings" }).count(), 0);
  await retry.click();
  await page.getByText("Show controlled sector list", { exact: true }).waitFor();

  ctl("quiesce");
  try {
    const denied = page.waitForResponse(url);
    await refresh.click();
    assert.equal((await denied).status(), 503);
    await page.getByRole("alert").waitFor();
    assert.equal(await page.locator(".survey-surface").count(), 0);
  } finally { ctl("resume"); }
  // Advance only the disposable fixture, through its private operator CLI.
  ctl("update");
  const afterTurn = page.waitForResponse(url);
  await retry.click();
  const current = await (await afterTurn).json();
  assert.deepEqual([current.star, current.planet], [survey.star, survey.planet]);
  await page.getByRole("heading", { name: "Planetary holdings" }).waitFor();
  assert.equal(await page.locator("table tbody tr").count(), current.sectors.length);
  assert.equal(await page.locator("dd").first().innerText(), await page.evaluate(n => n.toLocaleString(), current.holdings.population));
  await page.route(url, route => route.fulfill({ status: 404, body: "Not Found" }), { times: 1 });
  await refresh.click();
  await page.getByRole("alert").filter({ hasText: "no longer visible" }).waitFor();
  assert.equal(await page.locator(".survey-surface").count(), 0);
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByRole("heading", { name: survey.star, exact: true }).waitFor();
}
