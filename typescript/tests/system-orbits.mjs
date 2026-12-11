import assert from "node:assert/strict";

const plot = page => page.getByRole("group", { name: "Planet orbits" });
const markerName = p => `Orbit ${p.orbit}, ${p.known ? p.known.name + ", " + p.known.type : "unexplored"}`;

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

// Runs against both real two-player loopback and packaged HTTPS fixtures.
export async function inspectRealOrbits(page, system) {
  await checkGeometry(page, system);
  const planet = system.planets.find(p => p.known);
  const hidden = system.planets.filter(p => !p.known);
  assert.equal(await plot(page).getByRole("button", {name:/unexplored$/}).count(), hidden.length);
  const { name, type, x, y } = planet.known;
  const unseen = plot(page).getByRole("button", {name:markerName(hidden[0]), exact:true});
  await unseen.click();
  await page.getByRole("heading", {name:"Unexplored",exact:true}).waitFor();
  assert.equal(await unseen.getAttribute("aria-pressed"), "true");
  assert.equal(await page.getByLabel("Planet position relative to star").count(), 0);
  assert.equal(await page.getByRole("button", {name:/^Survey /}).count(), 0);
  const known = plot(page).getByRole("button", {name:markerName(planet), exact:true});
  await known.press("Enter");
  assert.equal(await known.getAttribute("aria-pressed"), "true");
  assert.deepEqual(await page.getByLabel("Planet position relative to star").locator("dd").allTextContents(),
    [x.toFixed(1), y.toFixed(1)]);
  const panel = page.getByRole("region", {name:system.name,exact:true});
  await panel.getByRole("heading", {name,exact:true}).waitFor();
  await panel.getByText(type, {exact:true}).waitFor();
  if (process.env.GB_SYSTEM_SCREENSHOT && system.planets.length === 6) await panel.screenshot({path:process.env.GB_SYSTEM_SCREENSHOT});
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
  const planets = worlds.map((v, i) => ({ orbit: i + 1,
    known: v && {name:names[i], type:"Terrestrial", x:v[0], y:v[1]} }));
  const system = {id:star.id, name:star.name, planets};
  const url = base + "/api/v1/me/systems/" + star.id;
  const reply = route => route.fulfill({json:system});
  await page.route(url, reply);
  try {
    await page.getByRole("button", {name:"Open " + star.name + " system",exact:true}).click();
    await checkGeometry(page, system);
    await plot(page).getByRole("button", {name:markerName(planets[7]),exact:true}).click();
    const panel = page.getByRole("region", {name:star.name,exact:true});
    if (process.env.GB_SYSTEM_DENSE_SCREENSHOT) await panel.screenshot({path:process.env.GB_SYSTEM_DENSE_SCREENSHOT});
    await page.setViewportSize({width:320,height:720});
    const points = await checkGeometry(page, system);
    assert.ok(await plot(page).locator(".solar-bearing line").count() > 0, "conjunction bearings retained");
    const first = plot(page).getByRole("button").first();
    await first.focus();
    for (const p of planets) {
      const button = plot(page).getByRole("button", {name:markerName(p),exact:true});
      if (p.orbit > 1) await page.keyboard.press("Tab");
      await page.keyboard.press("Space");
      assert.equal(await button.getAttribute("aria-pressed"), "true");
      assert.ok(await button.evaluate(el => el === document.activeElement && el.matches(":focus-visible") &&
        getComputedStyle(el).outlineStyle !== "none"));
      await page.getByRole("heading", {name:p.known?.name ?? "Unexplored",exact:true}).waitFor();
    }
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    if (process.env.GB_SYSTEM_MOBILE_SCREENSHOT) await panel.screenshot({path:process.env.GB_SYSTEM_MOBILE_SCREENSHOT});
    await page.getByRole("button", {name:"Refresh",exact:true}).click();
    assert.deepEqual(await checkGeometry(page, system), points);
    await navigation.getByRole("button", {name:"Home system",exact:true}).click();
    await page.getByText("Homeworld", {exact:true}).waitFor();
  } finally {
    await page.unroute(url, reply);
    await page.setViewportSize(viewport);
  }
}
