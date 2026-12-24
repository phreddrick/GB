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
  assert.equal(await response.request().headerValue("x-gb-unexplored-names"), "1");
  assert.equal(await response.request().headerValue("x-gb-star-settlements"), "1");
  const { stars, unexplored } = await response.json();
  assert.equal(unexplored.length, 1); // The other fixture race's home.
  assert.deepEqual(Object.keys(unexplored[0]).sort(), ["name", "x", "y"]);
  assert.deepEqual(stars.map(s => s.name), [homeName]); // Exactly one explored star per fixture race.
  assert.deepEqual(Object.keys(stars[0]).sort(), ["id", "name", "settled", "x", "y"]);
  assert.equal(stars[0].settled, true);
  const picker = page.getByLabel("Selected star");
  await picker.waitFor();
  if (beforeScope !== null) assert.equal(await scope.textContent(), beforeScope);
  const unknown = unexplored[0];
  assert.ok(unknown.name && unknown.name !== homeName);
  assert.deepEqual(await picker.locator("option").allTextContents(), [`${homeName} (${stars[0].x}, ${stars[0].y}) · Settled by your race`,
    `${unknown.name} (${unknown.x}, ${unknown.y}) · Unexplored`]);
  assert.equal(await page.getByRole("button", { name: /^Open .* at / }).count(), 1);
  const field = page.getByRole("group", { name: "Star positions" });
  assert.deepEqual((await field.locator(".star-labels text").allTextContents()).sort(), [homeName, unknown.name].sort());
  assert.equal(await field.locator(".map-star").getAttribute("aria-description"), "Settled by your race");
  const dot = field.getByRole("button", {name:`Inspect ${unknown.name}, unexplored, at ${unknown.x}, ${unknown.y}`});
  assert.ok(await dot.isVisible());
  assert.equal(await dot.evaluate(el => el.tabIndex), 0);
  assert.equal(await field.locator("button, a, [tabindex]").count(), 2);
  await page.getByText("1 unexplored", { exact: true }).waitFor();
  const center = await field.locator(".map-star").boundingBox();
  const other = await dot.boundingBox();
  assert.equal(Math.sign(other.x + other.width/2 - center.x - center.width/2), Math.sign(unexplored[0].x - stars[0].x));
  assert.equal(Math.sign(other.y + other.height/2 - center.y - center.height/2), Math.sign(stars[0].y - unexplored[0].y));
  const activity = [];
  const observe = () => activity.push("request");
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Network.enable");
  cdp.on("Network.webSocketFrameSent", () => activity.push("frame"));
  page.on("request", observe);
  try {
    if (await page.evaluate(() => navigator.maxTouchPoints > 0)) await dot.tap();
    else await dot.click();
    const info = page.getByRole("status").filter({hasText:`${unknown.name} · Unexplored · X ${unknown.x} · Y ${unknown.y}`});
    await info.waitFor();
    await dot.focus();
    await dot.press("Space");
    assert.equal(await dot.getAttribute("aria-pressed"), "true");
    assert.ok(await dot.evaluate(el => el === document.activeElement));
    assert.ok(other.width >= 24 && other.height >= 24);
    const contrast = await dot.evaluate(el => {
      const light = color => color.match(/\d+/g).slice(0,3).reduce((sum,c,i) => {
        const v = Number(c)/255;
        return sum + [0.2126,0.7152,0.0722][i]*(v <= .04045 ? v/12.92 : ((v+.055)/1.055)**2.4);
      },0);
      const point = light(getComputedStyle(el.querySelector(".unexplored-dot")).backgroundColor);
      const field = light(getComputedStyle(el.closest(".star-field")).backgroundColor);
      return (Math.max(point,field)+.05)/(Math.min(point,field)+.05);
    });
    assert.ok(contrast >= 3, "dim interactive dot has graphical contrast against the chart");
    assert.equal(await page.getByRole("button",{name:/^Open .* system$/}).count(), 0);
    assert.deepEqual(activity, []);
  } finally {
    page.off("request", observe);
    await cdp.detach();
  }
  const auth = await response.request().headerValue("authorization");
  const legacyChart = await page.evaluate(async ({url, auth}) =>
    (await fetch(url, {headers:{Authorization:auth}})).json(), {url:response.url(), auth});
  const legacyStars = stars.map(({settled, ...legacy}) => legacy);
  assert.deepEqual(legacyChart, {stars:legacyStars});
  const namesOnly = await page.evaluate(async ({url,auth}) =>
    (await fetch(url,{headers:{Authorization:auth,"X-GB-Unexplored-Names":"1"}})).json(), {url:response.url(),auth});
  assert.deepEqual(namesOnly, {stars:legacyStars});
  const coordinates = await page.evaluate(async ({url,auth}) =>
    (await fetch(url,{headers:{Authorization:auth,"X-GB-Unexplored-Positions":"1"}})).json(), {url:response.url(),auth});
  assert.deepEqual(coordinates, {stars:legacyStars, unexplored:[{x:unknown.x, y:unknown.y}]});
  if (process.env.GB_UNIVERSE_SCREENSHOT) await page.screenshot({ path: process.env.GB_UNIVERSE_SCREENSHOT });
  const detail = page.waitForResponse(base + "/api/v1/me/systems/" + stars[0].id);
  const marker = field.getByRole("button",{name:/^Open /});
  assert.equal(await marker.evaluate(el => el.tabIndex), 0);
  await marker.focus();
  await marker.press("Enter");
  const mapResponse = await detail;
  assert.equal(await mapResponse.request().headerValue("x-gb-orbit-types"), "1");
  assert.equal(await mapResponse.request().headerValue("x-gb-orbit-names"), "1");
  const system = await mapResponse.json();
  assert.equal(await mapResponse.request().headerValue("x-gb-system-hazards"), "1");
  assert.equal(system.nova_stage, 0);
  await page.getByText("No active nova reported.", {exact:true}).waitFor();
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
  assert.deepEqual(legacy.map, {id:system.id, name:system.name, planets:system.planets.map(({orbit, known}) => {
    if (!known) return {orbit, known};
    const {toxic_sector_risk, civilian_support_risk, ...original} = known;
    return {orbit, known:original};
  })});
  assert.equal(system.planets.find(p => p.known).type, known[0].known.type);
  const denied = await page.evaluate(async ({id,own,orbit,auth}) => {
    const requests = [`systems/${id}`, `systems/${id}/planets/1/surface`,
      `systems/${own}/planets/${orbit}/surface`, "help/shout", "help/quit"];
    return Promise.all(requests.map(async path => {
      const res = await fetch("/api/v1/me/" + path, {headers:{Authorization:auth, "X-GB-System-Hazards":"1", "X-GB-Orbit-Names":"1", "X-GB-Orbit-Types":"1", "X-GB-Unexplored-Positions":"1", "X-GB-Unexplored-Names":"1"}});
      return [res.status, res.headers.get("cache-control"), await res.text()];
    }));
  }, {id:1-stars[0].id,own:stars[0].id,orbit:system.planets.find(p => p.known === null).orbit,auth});
  assert.ok(denied.every(([status,cache,body]) => status === 404 && cache === "no-store" && body === denied[0][2]));
  const legacyHome = await page.evaluate(async ({base,auth}) =>
    (await fetch(base + "/api/v1/me/home-system", {headers:{Authorization:auth}})).json(), {base,auth});
  assert.deepEqual(legacyHome.system, {...home, planets:home.planets.map(({type,...rest}) => rest)});
  if (beforeScope !== null) await scope.locator("code").getByText("/" + system.name, {exact:true}).waitFor();
  const orbitScope = beforeScope === null ? null : await scope.textContent();
  await inspectRealOrbits(page, system, mapResponse.url(), homeIcon, async path => {
    if (transcript !== null) {
      assert.equal(await log.textContent(), transcript);
      await scope.locator("code").getByText(path, {exact:true}).waitFor();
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
  if (beforeScope !== null) assert.equal(await scope.textContent(), orbitScope);
  const mark = await emblem.locator("g").innerHTML();
  assert.ok(mark.includes("<rect"));
  if (process.env.GB_PROFILE_SCREENSHOT) await page.screenshot({ path: process.env.GB_PROFILE_SCREENSHOT });
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await emblem.waitFor();
  assert.equal(await emblem.locator("g").innerHTML(), mark);
  await page.getByRole("link", { name: "Home system" }).click();
  await page.getByRole("heading", { name: homeName, exact: true }).waitFor();
  if (transcript !== null) assert.equal(await log.textContent(), transcript);
  return {mark, inspected: unknown.name};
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
    assert.equal(await page.getByRole("group", {name:"Map zoom"}).count(), 0);
    // No explored stars: plot actual, unselectable positions with an accessible summary.
    const dots = [{x: 700, y: 200}, {x: 900, y: 200}];
    await page.route(path, route => route.fulfill({json:{stars:[], unexplored:dots}}), {times:1});
    await page.getByRole("button", {name:"Refresh"}).click();
    await page.getByText("2 unexplored", {exact:true}).waitFor();
    const field = page.getByRole("group", {name:"Star positions"});
    assert.equal(await field.locator("button, a, [tabindex]").count(), 0);
    assert.equal(await page.getByLabel("Selected star").count(), 0);
    const positions = () => field.locator(".unexplored-dot").evaluateAll(items =>
      items.map(el => [parseFloat(el.style.left), parseFloat(el.style.top)]));
    assert.deepEqual(await positions(), [[10, 50], [90, 50]]);
    // Even the one-star case respects the full bounds, without anchoring the axes at zero.
    await page.route(path, route => route.fulfill({json:{
      stars:[{id:2, name:"West", x:700, y:200}], unexplored:[dots[1]]}}), {times:1});
    await page.getByRole("button", {name:"Refresh"}).click();
    await page.getByLabel("Selected star").waitFor();
    assert.deepEqual(await positions(), [[90, 50]]);
    assert.equal(await field.getByRole("button").evaluate(el => el.style.left), "10%");
    const dot = field.locator(".unexplored-dot");
    await dot.scrollIntoViewIfNeeded();
    const box = await dot.boundingBox();
    await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
    assert.equal(await page.getByLabel("Selected star").inputValue(), "2");
    assert.equal(await field.getByRole("button").count(), 1);
    const invalidCharts = [
      {stars: [{name:"Incomplete"}]},
      {stars: [{id:1, name:"Bad flag", x:0, y:0, settled:"false"}]},
      {stars: [], unexplored: [{x:1, y:2, name:"Hidden", settled:true}]},
      {stars: [], unexplored: [{x:1, y:2, name:42}]},
      {stars: [], unexplored: [{x:1, y:2, name:"Hel", planets:[]}]},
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
    const picker = page.getByLabel("Selected star");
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
