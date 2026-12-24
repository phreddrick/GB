import assert from "node:assert/strict";

const plot = page => page.getByRole("group", { name: "Planet orbits" });
const kinds = ["Class M", "Asteroid", "Airless", "Iceball", "Jovian", "Waterball", "Forest", "Desert", "unknown"];
const typeName = p => {
  const kind = p.type ?? p.known?.type;
  return kinds.includes(kind) && kind !== "unknown" ? kind : "Unknown";
};
const markerName = p => p.known ? `Survey ${p.known.name}, ${typeName(p)}, orbit ${p.orbit} (explored)`
  : `Inspect ${p.name === undefined ? "" : p.name + ", "}orbit ${p.orbit}, ${typeName(p)}, unexplored`;

async function checkGeometry(page, system) {
  const chart = plot(page);
  await chart.getByRole("img", {name: "Central star " + system.name}).waitFor();
  const markers = chart.getByRole("button");
  assert.deepEqual(await markers.allTextContents(), system.planets.map(p => String(p.orbit)));
  const measurements = await chart.evaluate(el => {
    const bounds = el.getBoundingClientRect();
    const center = node => {
      const b = node.getBoundingClientRect();
      return { x: b.x + b.width / 2 - bounds.x - bounds.width / 2,
        y: b.y + b.height / 2 - bounds.y - bounds.height / 2, width: b.width };
    };
    const rings = [...el.querySelectorAll(".solar-ring")];
    return {
      star: center(el.querySelector(".solar-star circle")),
      leaders: [...el.querySelectorAll(".solar-bearing line")].map(line => {
        const relative = (x, y) => {
          const point = new DOMPoint(x, y).matrixTransform(line.getScreenCTM());
          return {x:point.x - bounds.x - bounds.width / 2, y:point.y - bounds.y - bounds.height / 2};
        };
        return {from:relative(line.x1.baseVal.value, line.y1.baseVal.value),
          to:relative(line.x2.baseVal.value, line.y2.baseVal.value)};
      }),
      rings: rings.map(r => ({ radius: r.getBoundingClientRect().width / 2, stroke: getComputedStyle(r).stroke })),
      buttons: [...el.querySelectorAll("button")].map(center), width: bounds.width,
    };
  });
  const { star, rings, buttons, width } = measurements;
  assert.ok(star.width > 4 && Math.hypot(star.x, star.y) < 1);
  assert.equal(rings.length, system.planets.length);
  for (const [i, p] of system.planets.entries()) {
    const b = buttons[i], r = rings[i];
    assert.equal(await markers.nth(i).getAttribute("aria-label"), markerName(p));
    assert.equal(await markers.nth(i).getAttribute("title"), markerName(p));
    assert.ok(r.stroke !== "none" && r.radius > (i ? rings[i - 1].radius : star.width));
    assert.ok(Math.abs(Math.hypot(b.x, b.y) - r.radius) < 1, "marker is on its numbered ring");
    assert.ok(b.width >= 24 && Math.max(Math.abs(b.x), Math.abs(b.y)) + b.width / 2 < width / 2);
    if (p.known && (p.known.x || p.known.y)) {
      const leader = measurements.leaders.find(l => Math.hypot(b.x - l.to.x, b.y - l.to.y) < 1);
      const bearing = leader?.from ?? b;
      const length = Math.hypot(p.known.x, p.known.y);
      assert.ok(Math.hypot(bearing.x - r.radius * p.known.x / length,
        bearing.y + r.radius * p.known.y / length) < 1, "explored planet's signed bearing on its ring");
    }
    for (const other of buttons.slice(0, i)) {
      assert.ok(Math.hypot(b.x - other.x, b.y - other.y) >= b.width, "planet targets overlap");
    }
  }
  return buttons;
}

async function touchMarker(page, button) {
  await button.scrollIntoViewIfNeeded();
  const box = await button.boundingBox();
  const cdp = await page.context().newCDPSession(page);
  try {
    await cdp.send("Emulation.setTouchEmulationEnabled", {enabled:true});
    await cdp.send("Input.dispatchTouchEvent", {type:"touchStart",touchPoints:[{x:box.x+box.width/2,y:box.y+box.height/2}]});
    await cdp.send("Input.dispatchTouchEvent", {type:"touchEnd",touchPoints:[]});
  } finally {
    await cdp.send("Emulation.setTouchEmulationEnabled", {enabled:false});
    await cdp.detach();
  }
}

// Runs against both real two-player loopback and packaged HTTPS fixtures.
export async function inspectRealOrbits(page, system, systemURL, homeIcon, checkSession) {
  await checkGeometry(page, system);
  const planet = system.planets.find(p => p.known);
  const hidden = system.planets.filter(p => !p.known);
  assert.equal(await plot(page).getByRole("button", {name:/unexplored$/}).count(), hidden.length);
  for (const p of hidden) {
    assert.deepEqual(Object.keys(p).sort(), ["known", "name", "orbit", "type"]);
    assert.equal(p.known, null);
    assert.ok(p.name, "terminal-visible planet name");
    assert.ok(kinds.includes(p.type) && p.type !== "unknown", "real unexplored planet has a canonical type");
  }
  const { name, type, x, y } = planet.known;
  const unseen = plot(page).getByRole("button", {name:markerName(hidden[0]), exact:true});
  await unseen.hover();
  await unseen.focus();
  await page.getByRole("heading", {name:hidden[0].name,exact:true}).waitFor();
  assert.match(await page.locator("#orbit-detail .orbit-number").innerText(), /Unexplored/);
  await unseen.click();
  await page.getByRole("heading", {name:hidden[0].name,exact:true}).waitFor();
  assert.equal(await page.locator("#orbit-detail .orbit-type").innerText(), typeName(hidden[0]));
  assert.equal(await unseen.getAttribute("data-selected"), "true");
  assert.equal(await page.getByLabel("Planet position relative to star").count(), 0);
  assert.equal(await page.locator("#orbit-detail button").count(), 0);
  const known = plot(page).getByRole("button", {name:markerName(planet), exact:true});
  await known.focus();
  assert.equal(await known.getAttribute("aria-pressed"), null);
  assert.equal(await known.locator("svg").innerHTML(), homeIcon);
  assert.deepEqual(await page.getByLabel("Planet position relative to star").locator("dd").allTextContents(),
    [x.toFixed(1), y.toFixed(1)]);
  const panel = page.getByRole("region", {name:system.name,exact:true});
  await panel.getByRole("heading", {name,exact:true}).waitFor();
  await panel.getByText(type, {exact:true}).waitFor();
  if (process.env.GB_SYSTEM_SCREENSHOT && system.planets.length === 6) await panel.screenshot({path:process.env.GB_SYSTEM_SCREENSHOT});
  const viewport = page.viewportSize();
  const url = systemURL + "/planets/" + planet.orbit + "/surface";
  const reads = [];
  const record = r => { if (r.url().endsWith("/surface")) reads.push(r.url()); };
  page.on("request", record);
  try {
    for (const action of ["click", "Enter", "Space", "touch"]) {
      if (action === "touch") await page.setViewportSize({width:320,height:720});
      await unseen.press("Space");
      await page.getByRole("heading", {name:hidden[0].name,exact:true}).waitFor();
      await known.focus();
      await panel.getByRole("heading", {name,exact:true}).waitFor();
      assert.deepEqual(reads, [], "inspection and keyboard focus must not request a surface");
      const response = page.waitForResponse(url);
      if (action === "click") await known.click();
      else if (action === "touch") await touchMarker(page, known);
      else await page.keyboard.press(action);
      assert.equal((await response).status(), 200);
      await page.getByRole("heading", {name:"Planetary holdings"}).waitFor();
      await checkSession("/" + system.name + "/" + name);
      await page.getByRole("button", {name:"Back to solar system"}).click();
      await panel.getByRole("group", {name:"Planet orbits"}).waitFor();
      await checkSession("/" + system.name);
      assert.deepEqual(reads.splice(0), [url], action + " must request only the selected orbit once");
    }
  } finally {
    page.off("request", record);
    await page.setViewportSize(viewport);
  }
}

export async function checkDenseOrbits(page, base) {
  const viewport = page.viewportSize();
  const navigation = page.getByRole("navigation", { name: "Signed-in views" });
  const stars = page.waitForResponse(base + "/api/v1/me/systems");
  await navigation.getByRole("button", {name:"Universe",exact:true}).click();
  const [star] = (await (await stars).json()).stars;
  // Adjacent explored bodies in conjunction, a zero vector and unknown slots.
  const worlds = [[22, 0], [33, 0], [44, 0], null, [0, 0], [0, 55], null, [-88, -40], null, null];
  const names = ["Opal", "Tarn", "Mica", "", "Flint", "Rime", "", "Basalt"];
  const planets = worlds.map((v, i) => ({ orbit: i + 1, type:kinds[i % kinds.length],
    known: v && {name:names[i], type:kinds[i], x:v[0], y:v[1]} }));
  const system = {id:star.id, name:star.name, planets};
  const url = base + "/api/v1/me/systems/" + star.id;
  let map = system;
  const reply = route => route.fulfill({json:map});
  async function checkIcons() {
    const icons = await plot(page).locator("button .planet-icon").evaluateAll(els => els.map(el => {
      const icon = el.getBoundingClientRect(), target = el.parentElement.getBoundingClientRect();
      const fits = icon.width >= 14 && icon.left >= target.left && icon.right <= target.right &&
        icon.top >= target.top && icon.bottom <= target.bottom;
      return {shape:el.innerHTML, fits, dashed:getComputedStyle(el.parentElement).borderTopStyle === "dashed"};
    }));
    assert.equal(icons.length, 10);
    assert.ok(icons.every(i => i.fits));
    assert.equal(new Set(icons.slice(0, 9).map(i => i.shape)).size, 9, "distinct shapes independent of color");
    assert.equal(icons[0].shape, icons[9].shape, "same type icon regardless of exploration");
    assert.deepEqual(icons.map(i => i.dashed), planets.map(p => !p.known));
  }
  await page.route(url, reply);
  try {
    await page.getByRole("button", {name:"Open " + star.name + " system",exact:true}).click();
    await checkGeometry(page, system);
    await checkIcons();
    await plot(page).getByRole("button", {name:markerName(planets[7]),exact:true}).focus();
    const panel = page.getByRole("region", {name:star.name,exact:true});
    if (process.env.GB_SYSTEM_DENSE_SCREENSHOT) await panel.screenshot({path:process.env.GB_SYSTEM_DENSE_SCREENSHOT});
    const basalt = planets[7];
    const basaltURL = url + "/planets/" + basalt.orbit + "/surface";
    await page.route(basaltURL, route => route.fulfill({json:{system:star.id, star:star.name, orbit:basalt.orbit,
      planet:basalt.known.name, width:1, height:1, sectors:[{x:0,y:0,terrain:"desert",controlled:false}],
      ships:[], holdings:{population:0,troops:0,resources:0}}}), {times:1});
    await plot(page).getByRole("button", {name:markerName(basalt),exact:true}).click();
    await page.getByRole("heading", {name:"Planet Basalt",exact:true}).waitFor();
    await page.getByRole("button", {name:"Back to solar system"}).click();
    await plot(page).waitFor();
    await page.setViewportSize({width:320,height:720});
    const points = await checkGeometry(page, system);
    await checkIcons();
    assert.ok(await plot(page).locator(".solar-bearing line").count() > 0, "conjunction bearings retained");
    // Hit the unexplored Iceball with a real touch event at phone width.
    const ice = plot(page).getByRole("button", {name:markerName(planets[3]),exact:true});
    await touchMarker(page, ice);
    await page.locator("#orbit-detail .orbit-type").filter({hasText:"Iceball"}).waitFor();
    assert.equal(await ice.getAttribute("data-selected"), "true");
    await page.getByRole("button", {name:"Sign out",exact:true}).focus();
    for (const p of planets) {
      const button = plot(page).getByRole("button", {name:markerName(p),exact:true});
      await page.keyboard.press("Tab");
      if (!p.known) await page.keyboard.press("Space");
      assert.equal(await button.getAttribute("data-selected"), "true");
      assert.ok(await button.evaluate(el => el === document.activeElement && el.matches(":focus-visible") &&
        getComputedStyle(el).outlineStyle !== "none"));
      await page.getByRole("heading", {name:p.known?.name ?? "Unexplored",exact:true}).waitFor();
      assert.equal(await page.locator("#orbit-detail .orbit-type").innerText(), typeName(p));
      assert.equal(await panel.locator("#orbit-detail button").count(), 0);
    }
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    if (process.env.GB_SYSTEM_MOBILE_SCREENSHOT) await panel.screenshot({path:process.env.GB_SYSTEM_MOBILE_SCREENSHOT});
    await page.getByRole("button", {name:"Refresh",exact:true}).click();
    assert.deepEqual(await checkGeometry(page, system), points);
    const refresh = page.getByRole("button", {name:"Refresh",exact:true});
    for (const [stage, details] of [
      [5, [/can halve/]],
      [14, [/already cleared civilians, troops and control/, /next full update advances to stage 15 and can halve/]],
      [15, [/next full update ends the nova before planets are processed/]],
    ]) {
      map = {...system, nova_stage:stage};
      await refresh.click();
      const warning = page.getByRole("region", {name:"Active hazards"});
      await warning.getByText("Nova in progress · Stage " + stage).waitFor();
      await warning.getByText(/Ships in this system can take damage/).waitFor();
      assert.equal(await warning.getByText(/unloading civilians/i).count(), stage === 15 ? 0 : 1);
      for (const detail of details) await warning.getByText(detail).waitFor();
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    }
    map = {...system, nova_stage:0, planets:planets.map(p => p.orbit===1
      ? {...p, known:{...p.known, civilian_support_risk:true}} : p)};
    await refresh.click();
    const risk = page.getByRole("region", {name:"Active hazards"});
    await risk.getByText(/Starvation can reduce/).waitFor();
    await risk.getByText("Opal", {exact:true}).waitFor();
    assert.equal(await page.getByText(/Nova in progress/).count(), 0);
    for (const invalid of [{...planets[0], type:"bogus"}, {...planets[0], type:"Forest"}, {...planets[3], owner:2}, {...planets[3], name:42}]) {
      map = {...system, planets:planets.map(p => p.orbit === invalid.orbit ? invalid : p)};
      const loaded = page.waitForResponse(url);
      await page.getByRole("button", {name:/^(Retry|Refresh)$/}).first().click();
      await loaded;
      await page.getByRole("alert").waitFor();
      assert.equal(await plot(page).count(), 0);
    }
    // A pre-type server still supplies explored labels, and no inferred type for an unexplored orbit.
    map = {...system, planets:planets.map(({orbit,known}) => ({orbit,known}))};
    await page.getByRole("button", {name:"Retry",exact:true}).click();
    await checkGeometry(page, map);
    await page.getByText("Hazard data unavailable. Current nova status is unknown.").waitFor();
    assert.equal(await page.getByRole("region", {name:"Active hazards"}).count(), 0);
    await plot(page).getByRole("button",{name:"Inspect orbit 4, Unknown, unexplored",exact:true}).click();
    assert.equal(await page.locator("#orbit-detail .orbit-type").innerText(), "Unknown");
    await navigation.getByRole("button", {name:"Home system",exact:true}).click();
    await page.getByText("Homeworld", {exact:true}).waitFor();
  } finally {
    await page.unroute(url, reply);
    await page.setViewportSize(viewport);
  }
}
