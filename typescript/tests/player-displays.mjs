import { inspectRealOrbits } from "./system-orbits.mjs";
import assert from "node:assert/strict";

const nav = page => page.getByRole("navigation", { name: "Signed-in views" });
const openView = (page, name) => nav(page).getByRole("button", { name, exact: true }).click();

export async function checkPlayerDisplays(page, base, player, placement, home) {
  const homeName = home.name;
  const planet = home.planets.find(p => p.home);
  // Both disposable players enroll with a Class M homeworld.
  assert.equal(planet.type, "Class M");
  const row = page.locator(".orbits li").filter({has:page.getByRole("button", {name:`Survey ${planet.name}, orbit ${planet.orbit}`,exact:true})});
  await row.getByText("Homeworld", {exact:true}).waitFor();
  await row.getByText(planet.type, {exact:true}).waitFor();
  const icon = row.locator("button .planet-icon");
  assert.equal(await icon.getAttribute("aria-hidden"), "true");
  assert.ok(await icon.isVisible());
  const homeIcon = await icon.innerHTML();
  const log = page.getByRole("log");
  const transcript = await log.count() ? await log.textContent() : null;
  const scope = page.getByLabel("Command scope and action points");
  const beforeScope = transcript === null ? null : await scope.textContent();
  const universe = page.waitForResponse(base + "/api/v1/me/systems");
  await openView(page, "Universe");
  const response = await universe;
  assert.equal(response.status(), 200);
  assert.equal(response.headers()["cache-control"], "no-store");
  assert.equal(await response.request().headerValue("x-gb-unexplored-positions"), "1");
  const { stars, unexplored } = await response.json();
  assert.equal(unexplored.length, 1); // The other fixture race's home.
  assert.deepEqual(Object.keys(unexplored[0]).sort(), ["x", "y"]);
  assert.deepEqual(stars.map(s => s.name), [homeName]); // Exactly one explored star per fixture race.
  assert.deepEqual(Object.keys(stars[0]).sort(), ["id", "name", "x", "y"]);
  const picker = page.getByLabel("Selected system");
  await picker.waitFor();
  if (beforeScope !== null) assert.equal(await scope.textContent(), beforeScope);
  assert.deepEqual(await picker.locator("option").allTextContents(), [`${homeName} (${stars[0].x}, ${stars[0].y})`]);
  assert.equal(await page.getByRole("button", { name: /^Open .* at / }).count(), 1);
  const field = page.getByRole("group", { name: "Star positions" });
  const dot = field.locator(".unexplored-dot");
  assert.ok(await dot.isVisible());
  assert.equal(await dot.getAttribute("aria-hidden"), "true");
  assert.equal(await field.locator("button, a, [tabindex]").count(), 1);
  await page.getByText("1 unexplored", { exact: true }).waitFor();
  const center = await field.locator("button").boundingBox();
  const other = await dot.boundingBox();
  assert.equal(Math.sign(other.x + other.width/2 - center.x - center.width/2), Math.sign(unexplored[0].x - stars[0].x));
  assert.equal(Math.sign(other.y + other.height/2 - center.y - center.height/2), Math.sign(stars[0].y - unexplored[0].y));
  const auth = await response.request().headerValue("authorization");
  const legacyChart = await page.evaluate(async ({url, auth}) =>
    (await fetch(url, {headers:{Authorization:auth}})).json(), {url:response.url(), auth});
  assert.deepEqual(legacyChart, {stars});
  if (process.env.GB_UNIVERSE_SCREENSHOT) await page.screenshot({ path: process.env.GB_UNIVERSE_SCREENSHOT });
  const detail = page.waitForResponse(base + "/api/v1/me/systems/" + stars[0].id);
  const marker = field.getByRole("button");
  assert.equal(await marker.evaluate(el => el.tabIndex), 0);
  await marker.focus();
  await marker.press("Enter");
  const mapResponse = await detail;
  assert.equal(await mapResponse.request().headerValue("x-gb-orbit-types"), "1");
  const system = await mapResponse.json();
  assert.equal(system.id, stars[0].id);
  assert.ok(system.planets.length >= 2);
  assert.deepEqual(system.planets.map(p => p.orbit), system.planets.map((_, i) => i + 1));
  const known = system.planets.filter(p => p.known);
  assert.equal(known.length, 1);
  const legacy = await page.evaluate(async ({url,auth}) => {
    const r = await fetch(url, {headers:{Authorization:auth}});
    return {status:r.status, map:await r.json()};
  }, {url:mapResponse.url(), auth});
  assert.equal(legacy.status, 200);
  assert.deepEqual(legacy.map, {...system, planets:system.planets.map(({orbit, known}) => ({orbit, known}))});
  assert.equal(system.planets.find(p => p.known).type, known[0].known.type);
  const denied = await page.evaluate(async ({id,own,orbit,auth}) => {
    const requests = [`systems/${id}`, `systems/${id}/planets/1/surface`,
      `systems/${own}/planets/${orbit}/surface`, "help/shout", "help/quit"];
    return Promise.all(requests.map(async path => {
      const res = await fetch("/api/v1/me/" + path, {headers:{Authorization:auth, "X-GB-Orbit-Types":"1"}});
      return [res.status, res.headers.get("cache-control"), await res.text()];
    }));
  }, {id:1-stars[0].id,own:stars[0].id,orbit:system.planets.find(p => p.known === null).orbit,auth});
  assert.ok(denied.every(([status,cache,body]) => status === 404 && cache === "no-store" && body === denied[0][2]));
  const legacyHome = await page.evaluate(async ({base,auth}) =>
    (await fetch(base + "/api/v1/me/home-system", {headers:{Authorization:auth}})).json(), {base,auth});
  assert.deepEqual(legacyHome.system, {...home, planets:home.planets.map(({type,...rest}) => rest)});
  await inspectRealOrbits(page, system, mapResponse.url(), homeIcon, async () => {
    if (transcript !== null) {
      assert.equal(await log.textContent(), transcript);
      assert.equal(await scope.textContent(), beforeScope);
    }
  });
  await page.getByRole("button", {name:"Back to universe"}).click();
  await picker.waitFor();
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
  const path = base + "/api/v1/me/systems";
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
    // No explored stars: plot actual, unselectable positions with an accessible summary.
    const dots = [{x: 700, y: 200}, {x: 900, y: 200}];
    await page.route(path, route => route.fulfill({json:{stars:[], unexplored:dots}}), {times:1});
    await page.getByRole("button", {name:"Refresh"}).click();
    await page.getByText("2 unexplored", {exact:true}).waitFor();
    const field = page.getByRole("group", {name:"Star positions"});
    assert.equal(await field.locator("button, a, [tabindex]").count(), 0);
    assert.equal(await page.getByLabel("Selected system").count(), 0);
    const positions = () => field.locator(".unexplored-dot").evaluateAll(items =>
      items.map(el => [parseFloat(el.style.left), parseFloat(el.style.top)]));
    assert.deepEqual(await positions(), [[10, 50], [90, 50]]);
    // Even the one-star case respects the full bounds, without anchoring the axes at zero.
    await page.route(path, route => route.fulfill({json:{
      stars:[{id:2, name:"West", x:700, y:200}], unexplored:[dots[1]]}}), {times:1});
    await page.getByRole("button", {name:"Refresh"}).click();
    await page.getByLabel("Selected system").waitFor();
    assert.deepEqual(await positions(), [[90, 50]]);
    assert.equal(await field.getByRole("button").evaluate(el => el.style.left), "10%");
    const dot = field.locator(".unexplored-dot");
    await dot.scrollIntoViewIfNeeded();
    const box = await dot.boundingBox();
    await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
    assert.equal(await page.getByLabel("Selected system").inputValue(), "0");
    assert.equal(await field.getByRole("button").count(), 1);
    const invalidCharts = [
      {stars: [{name:"Incomplete"}]},
      {stars: [], unexplored: [{x:1, y:2, name:"Hidden"}]},
      {stars: [], unexplored: [{x:1, y:2, id:8}]},
      {stars: [], unexplored: [{x:1}]},
      {stars: [{id:2, name:"West", x:0, y:0}], unexplored: Array(256).fill(dots[0])},
    ];
    for (const invalid of invalidCharts) {
      await page.route(path, route => route.fulfill({json:invalid}), {times:1});
      await page.getByRole("button", {name:/^(Refresh|Retry)$/}).click();
      await page.getByRole("alert").filter({hasText:"Universe unavailable"}).waitFor();
    }
    const stars = [{ id: 2, name: "West", x: -120, y: -10 }, { id: 17, name: "North", x: 10, y: 80 }];
    await page.route(path, route => route.fulfill({ json: { stars } }), { times: 1 });
    await page.getByRole("button", { name: "Retry" }).click();
    const picker = page.getByLabel("Selected system");
    await picker.focus();
    await page.keyboard.press("ArrowDown");
    const north = page.getByRole("button", { name: "Open North at 10, 80" });
    const west = page.getByRole("button", { name: "Open West at -120, -10" });
    assert.equal(await north.getAttribute("data-selected"), "true");
    const a = await north.boundingBox(), b = await west.boundingBox();
    assert.ok(a.x > b.x && a.y < b.y);
    await page.route(path + "/2", route => route.fulfill({json:{id:2,name:"West",planets:[]}}), {times:1});
    await west.click();
    await page.getByText("No planets orbit this star.").waitFor();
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
