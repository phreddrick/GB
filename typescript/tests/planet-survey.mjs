import assert from "node:assert/strict";

export async function checkPlayerSurvey(page, homeURL, system, authorization) {
  const planet = system.planets.find(p => p.home);
  const surveyURL = orbit => homeURL + "/planets/" + orbit + "/surface";
  const selected = page.waitForResponse(surveyURL(planet.orbit));
  await page.getByRole("button", { name: `Survey ${planet.name}, orbit ${planet.orbit}`, exact: true }).click();
  const response = await selected;
  assert.equal(response.status(), 200);
  assert.equal(response.headers()["cache-control"], "no-store");
  const survey = await response.json();
  assert.deepEqual([survey.star, survey.planet, survey.orbit], [system.name, planet.name, planet.orbit]);
  assert.equal(survey.sectors.length, survey.width * survey.height);
  assert.equal(survey.sectors.filter(c => c.controlled).length, planet.sectors);
  const owned = survey.sectors.find(c => c.controlled);
  assert.ok(Number.isInteger(owned.civilian_population) && owned.civilian_population > 0);
  assert.ok(survey.sectors.filter(c => !c.controlled).every(c => c.civilian_population === undefined));
  assert.equal(planet.sectors, 1);
  assert.ok(new Set(survey.sectors.map(s => s.terrain)).size > 1);
  assert.deepEqual(survey.ships.map(s => s.number), system.ships.map(s => s.number));

  await page.getByRole("heading", { name: "Planetary holdings" }).waitFor();
  assert.equal(await page.locator("table tbody tr").count(), planet.sectors);
  assert.equal(await page.locator("dd").first().innerText(), await page.evaluate(n => n.toLocaleString(), survey.holdings.population));
  await checkSurfaceProjection(page, survey);
  const fills = await page.locator(".surface-chart .surface-tile").evaluateAll(tiles => tiles.map(t => getComputedStyle(t).backgroundColor));
  assert.ok(new Set(fills).size > 1, "sparse real fixture rendered a monochrome map");
  const map = page.getByRole("region", { name: "Surface map" });
  assert.equal(page.viewportSize().width, 1280);
  await map.locator(".tile-controlled").click();
  await page.locator(".sector-inspector").getByText("Civilians: " + owned.civilian_population.toLocaleString(), {exact:true}).waitFor();
  const dimensions = await map.evaluate(el => [el.scrollLeft, el.scrollWidth, el.clientWidth]);
  assert.equal(dimensions[0], 0);
  assert.equal(dimensions[1], dimensions[2], `desktop ${survey.width}-column surface should fit without scrolling`);
  const markedTile = map.locator(".tile-controlled:has(.ship-count)");
  for (const part of [markedTile, markedTile.locator(".ship-count")]) {
    const box = await part.boundingBox();
    assert.ok(box && box.width > 0 && box.height > 0 && box.x >= 0 && box.y >= 0 &&
      box.x + box.width <= page.viewportSize().width && box.y + box.height <= page.viewportSize().height,
      "the controlled tile and its landed ship badge must be visible before scrolling");
  }
  // The seeded home has at least two orbits. Only its placed planet is explored.
  const unseen = planet.orbit === 1 ? 2 : 1;
  assert.ok(!system.planets.some(p => p.orbit === unseen));
  const hidden = await page.request.get(surveyURL(unseen), { headers: { Authorization: authorization } });
  const absent = await page.request.get(surveyURL(10), { headers: { Authorization: authorization } });
  assert.equal(hidden.status(), 404);
  assert.equal(absent.status(), 404);
  assert.equal(await hidden.text(), await absent.text());
  assert.equal((await page.request.get(surveyURL(planet.orbit))).status(), 401);
  if (survey.width === 23 && process.env.GB_SURVEY_SCREENSHOT) await page.screenshot({ path: process.env.GB_SURVEY_SCREENSHOT, fullPage: true });
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByRole("heading", { name: system.name, exact: true }).waitFor();
  return survey;
}

// Compare every coordinate and overlay to the actual response.
async function checkSurfaceProjection(page, { width, height, sectors, ships }) {
  const map = page.getByRole("region", { name: "Surface map" });
  const tiles = await map.locator(".surface-row").evaluateAll(rows => rows.slice(1).map(row =>
    Array.from(row.children).slice(1).map(el => [el.className, el.querySelector(".ship-count")?.textContent])));
  assert.equal(tiles.length, height);
  assert.ok(tiles.every(row => row.length === width));
  for (const { x, y, terrain, controlled } of sectors) {
    const [classes, badge] = tiles[y][x];
    assert.ok(classes.split(" ").includes("tile-" + terrain));
    assert.equal(classes.includes("tile-controlled"), controlled);
    assert.equal(Number(badge || 0), ships.filter(s => s.x === x && s.y === y).length);
  }
}

export async function checkSurveyTiles(page, homeURL, survey) {
  const url = homeURL + "/planets/" + survey.orbit + "/surface";
  const terrains = ["sea", "land", "mountain", "gas", "ice", "forest", "desert", "plated", "wasted", "unknown"];
  const surface = { ...survey, width: 21, height: 3,
    sectors: Array.from({length:63}, (_, i) => ({ x:i % 21, y:Math.floor(i / 21), terrain:terrains[i % 10], controlled:i === 23, ...(i === 23 ? {civilian_population:0} : {}) })),
    ships: [{number:7,name:"Beacon",type:"Probe",x:2,y:1},{number:21,name:"Tide",type:"Shuttle",x:2,y:1}] };
  const originalSize = page.viewportSize();
  await page.setViewportSize({ width: 320, height: 700 });
  await page.route(url, route => route.fulfill({ json: surface }), { times: 1 });
  await page.getByRole("button", { name: `Survey ${survey.planet}, orbit ${survey.orbit}`, exact: true }).click();
  const table = page.getByRole("table", { name: "Surface sectors" });
  const summary = page.getByText("Show controlled sector list", { exact: true });
  await summary.waitFor();
  assert.equal(await summary.evaluate(el => el.parentElement.open), false);
  assert.equal(await table.count(), 0);
  await checkSurfaceProjection(page, surface);
  const map = page.getByRole("region", { name: "Surface map" });
  assert.equal(await map.getAttribute("aria-describedby"), "surface-guide");
  assert.match(await page.locator("#surface-guide").innerText(), /Outlined sectors are yours/);
  assert.equal(await map.locator(".surface-chart").getAttribute("aria-hidden"), "true");

  const palette = await page.getByRole("list", { name: "Surface legend" }).getByRole("listitem").evaluateAll(items => {
    function luminance(rgb) {
      const [r, g, b] = rgb.match(/\d+/g).map(n => Number(n) / 255)
        .map(c => c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4);
      return .2126 * r + .7152 * g + .0722 * b;
    }
    return items.slice(0, -2).map(item => {
      const chip = item.querySelector(".surface-tile");
      const style = getComputedStyle(chip);
      const a = luminance(style.color), b = luminance(style.backgroundColor);
      return { symbol: chip.textContent, fill: style.backgroundColor, ink: style.color, text: item.lastChild.textContent,
        contrast: (Math.max(a, b) + .05) / (Math.min(a, b) + .05) };
    });
  });
  assert.equal(palette.length, terrains.length);
  assert.equal(new Set(palette.map(c => c.symbol)).size, palette.length);
  assert.equal(new Set(palette.map(c => c.fill)).size, palette.length);
  const labels = terrains.map(terrain => terrain === "unknown" ? "Unknown terrain" :
    terrain[0].toUpperCase() + terrain.slice(1));
  assert.deepEqual(palette.map(c => c.text).sort(), labels.sort());
  assert.ok(palette.every(c => c.contrast >= 4.5));
  for (const [kind, label, fill] of [
    ["sea", "Sea", "rgb(71, 153, 237)"],
    ["ice", "Ice", "rgb(243, 248, 253)"],
    ["land", "Land", "rgb(136, 83, 47)"],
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
  for (let i = 0; i < 20; i++) await page.keyboard.press("ArrowRight");
  await page.waitForFunction(() => document.activeElement.scrollLeft > 0);
  const stacked = map.locator(".tile-controlled");
  await stacked.click();
  await page.getByText("Sector 2, 1 · Gas", {exact:true}).waitFor();
  await page.locator(".sector-inspector").getByText("Civilians: 0", {exact:true}).waitFor();
  assert.match(await page.locator(".sector-inspector").innerText(), /Controlled by you · #7 Beacon · Probe; #21 Tide · Shuttle/);
  if (process.env.GB_SURVEY_MOBILE_SCREENSHOT) {
    await page.screenshot({ path: process.env.GB_SURVEY_MOBILE_SCREENSHOT, fullPage: true });
  }
  await map.focus();
  await page.emulateMedia({ forcedColors: "active" });
  assert.ok(await page.evaluate(() => matchMedia("(forced-colors: active)").matches));
  const symbols = await map.locator(".surface-tile").evaluateAll(chips => chips.map(c => c.firstChild.textContent));
  assert.deepEqual(new Set(symbols), new Set(palette.map(c => c.symbol)));
  await page.emulateMedia({ forcedColors: "none" });
  await page.keyboard.press("Tab");
  assert.ok(await page.getByRole("button", {name:"Build ship", exact:true}).evaluate(el => el === document.activeElement));
  await page.keyboard.press("Tab");
  assert.ok(await summary.evaluate(el => el === document.activeElement && el.matches(":focus-visible")));
  await page.keyboard.press("Enter");
  await table.waitFor();
  assert.deepEqual(await table.getByRole("columnheader").allTextContents(), ["X", "Y", "Terrain", "Your control", "Landed ships"]);
  assert.equal(await table.getByRole("row").count(), 2);
  await page.getByLabel("Show sectors").selectOption("all");
  assert.equal(await table.getByRole("row").count(), surface.sectors.length + 1);
  await page.getByLabel("Show sectors").selectOption("ships");
  assert.deepEqual(await table.getByRole("cell").allTextContents(), ["2","1","Gas","Yes","#7 Beacon · Probe; #21 Tide · Shuttle"]);
  await summary.focus();
  await page.keyboard.press("Space");
  assert.equal(await summary.evaluate(el => el === document.activeElement && !el.parentElement.open), true);
  assert.equal(await table.count(), 0);
  await page.setViewportSize(originalSize);
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByRole("heading", { name: survey.star, exact: true }).waitFor();
}

export async function checkSurveyRecovery(page, homeURL, survey, ctl) {
  const url = homeURL + "/planets/" + survey.orbit + "/surface";
  const refresh = page.getByRole("button", { name: "Refresh", exact: true });
  const retry = page.getByRole("button", { name: "Retry" });
  const empty = { ...survey, sectors:survey.sectors.map(c => ({...c,controlled:false})), ships:[] };
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route(url, async route => {
    await gate;
    await route.fulfill({ json: empty });
  }, { times: 1 });
  await page.getByRole("button", { name: `Survey ${survey.planet}, orbit ${survey.orbit}`, exact: true }).click();
  try {
    await page.getByRole("status").filter({ hasText: "Reading planet survey" }).waitFor();
  } finally { release(); }
  await page.getByText("No controlled sectors on this planet.").waitFor();
  await page.getByText("Inspect surface sectors", { exact: true }).waitFor();
  await checkSurfaceProjection(page, empty);
  assert.equal(await page.locator(".surface-chart .tile-controlled").count(), 0);
  const cell = survey.sectors[0];
  for (const bad of [
    { ...survey, sectors:survey.sectors.slice(1) },
    { ...survey, sectors:[cell, ...survey.sectors.slice(0, -1)] },
    { ...survey, sectors:[{...cell, x:survey.width}, ...survey.sectors.slice(1)] },
    { ...survey, sectors:[{...cell, owner:2}, ...survey.sectors.slice(1)] },
    { ...survey, ships:survey.ships.map(ship => ({...ship,y:survey.height})) },
  ]) {
    await page.route(url, route => route.fulfill({json:bad}), {times:1});
    await page.getByRole("button", {name:/^(Refresh|Retry)$/}).click();
    await page.getByRole("alert").filter({ hasText:"Survey unavailable" }).waitFor();
    assert.equal(await page.getByRole("heading", { name:"Planetary holdings" }).count(), 0);
  }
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
  assert.equal(await page.locator("table tbody tr").count(), current.sectors.filter(c => c.controlled).length || current.sectors.length);
  assert.equal(await page.locator("dd").first().innerText(), await page.evaluate(n => n.toLocaleString(), current.holdings.population));
  await page.route(url, route => route.fulfill({ status: 404, body: "Not Found" }), { times: 1 });
  await refresh.click();
  await page.getByRole("alert").filter({ hasText: "no longer visible" }).waitFor();
  assert.equal(await page.locator(".survey-surface").count(), 0);
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByRole("heading", { name: survey.star, exact: true }).waitFor();
}
