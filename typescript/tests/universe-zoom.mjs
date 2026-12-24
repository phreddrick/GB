import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const center = async locator => {
  const box = await locator.boundingBox();
  assert.ok(box);
  return {x: box.x + box.width / 2, y: box.y + box.height / 2};
};

export async function checkUniverseZoom(page, base) {
  const path = base + "/api/v1/me/systems";
  const nav = page.getByRole("navigation", { name: "Signed-in views" });
  const field = page.getByRole("group", { name: "Star positions" });
  const zoomIn = page.getByRole("button", {name:"Zoom in", exact:true});
  const zoomOut = page.getByRole("button", {name:"Zoom out", exact:true});
  const fit = page.getByRole("button", {name:"Fit map", exact:true});
  const level = page.getByLabel("Zoom level");
  const picker = page.getByLabel("Selected star");
  const anchor = {settled:true, id:9, name:"Anchor", x:0, y:0};
  const twin = {settled:false, id:11, name:"Twin", x:12, y:0};
  const anchorButton = field.getByRole("button", {name:"Open Anchor at 0, 0"});
  const twinButton = field.getByRole("button", {name:"Open Twin at 12, 0"});
  const mobile = await page.context().newCDPSession(page);
  const originalViewport = page.viewportSize();
  const dot = {x:-400, y:-150};
  const ship = {number:4, name:"Far scout", type:"Shuttle", x:400, y:150};
  // Exercise all 256 star slots, including a visible anonymous dot near the pair.
  const unexplored = [dot, {x:-14,y:4}, ...Array.from({length:252}, (_, i) =>
    ({x:-385+(i%28)*28, y:-140+Math.floor(i/28)*30}))];
  let chart = {stars:[anchor, twin], unexplored, interstellar:[ship]};
  const chartRead = route => route.fulfill({json:chart});
  const scroll = () => field.evaluate(el => [el.scrollLeft, el.scrollTop]);
  const detailReads = [];
  const detail = async route => {
    const id = Number(route.request().url().split("/").at(-1));
    detailReads.push(id);
    await route.fulfill({json:{id, name:id === twin.id ? twin.name : anchor.name, planets:[]}});
  };
  await page.route(path, chartRead);
  await page.route(path + "/*", detail);
  try {
    await page.setViewportSize({width:1150, height:820});
    await nav.getByRole("button", {name:"Universe"}).click();
    await anchorButton.waitFor();
    assert.equal(await level.textContent(), "1×");
    assert.ok(await fit.isDisabled() && await zoomOut.isDisabled());
    assert.equal(await twinButton.getAttribute("aria-description"), "Explored · no settlement");
    const symbol = button => button.locator("span").evaluate(el => {
      const css = getComputedStyle(el);
      return [css.backgroundColor, css.transform, css.borderRadius];
    });
    const [settled, explored] = await Promise.all([symbol(anchorButton), symbol(twinButton)]);
    assert.notEqual(settled[0], explored[0]);
    assert.notDeepEqual(settled.slice(1), explored.slice(1));
    const cursor = await center(twinButton);
    await page.mouse.move(cursor.x, cursor.y);
    await page.keyboard.down("Control");
    try {
      // Exercise fractional device input on the same off-center star as a mouse detent.
      const scale = () => field.locator(".star-plane").evaluate(el => parseFloat(el.style.width) / 100);
      for (const dy of [-2, -3, 1]) {
        const before = await scale();
        await page.mouse.wheel(0, dy);
        await page.waitForFunction(previous => parseFloat(document.querySelector(".star-plane").style.width) / 100 !== previous, before);
        const after = await scale();
        assert.ok(dy < 0 ? after > before : after < before);
        assert.ok(Math.abs(after - before) < 0.05, "fine pinch changes the scale gradually");
        const anchored = await center(twinButton);
        assert.ok(Math.abs(anchored.x - cursor.x) < 2 && Math.abs(anchored.y - cursor.y) < 2);
      }
      await page.mouse.wheel(0, 120);
      await page.waitForFunction(() => document.querySelector(".star-plane").style.width === "100%");
      await page.mouse.wheel(0, -120);
      await page.waitForFunction(() => document.querySelector("output[aria-label='Zoom level']")?.textContent === "2×");
      const anchored = await center(twinButton);
      assert.ok(Math.abs(anchored.x - cursor.x) < 2 && Math.abs(anchored.y - cursor.y) < 2, "wheel zoom retains the point under the cursor");
      await page.mouse.wheel(0, 120);
      await page.waitForFunction(() => document.querySelector("output[aria-label='Zoom level']")?.textContent === "1×");
    } finally {
      await page.keyboard.up("Control");
    }
    // Button steps from a fractional scale must still stop exactly at the upper limit.
    await page.keyboard.down("Control");
    try {
      await page.mouse.wheel(0, -5);
      await page.waitForFunction(() => parseFloat(document.querySelector(".star-plane").style.width) > 100);
    } finally {
      await page.keyboard.up("Control");
    }
    for (let i = 0; i < 4; i++) await zoomIn.click();
    assert.equal(await level.textContent(), "16×");
    assert.ok(await zoomIn.isDisabled());
    await fit.click();
    const gap = (await center(twinButton)).x - (await center(anchorButton)).x;
    assert.ok(gap > 0 && gap < 32);
    const initialShip = await center(field.locator(".space-marker"));
    const initialStar = await center(anchorButton);
    const initialDot = await center(field.locator(".unexplored-dot").first());
    await zoomIn.click();
    let a = await center(anchorButton), b = await center(twinButton);
    assert.ok(Math.abs(b.x - a.x - gap*2) < 1);
    const expandedShip = await center(field.locator(".space-marker"));
    const expandedDot = await center(field.locator(".unexplored-dot").first());
    assert.ok(Math.abs(expandedShip.x - a.x - 2*(initialShip.x-initialStar.x)) < 2);
    assert.ok(Math.abs(expandedDot.y - a.y - 2*(initialDot.y-initialStar.y)) < 2);
    chart = {...chart, stars:[twin,anchor]};
    await page.getByRole("button",{name:"Refresh",exact:true}).click();
    await page.waitForFunction(() => document.querySelector(".chart-controls option")?.value === "11");
    assert.equal(await picker.inputValue(), String(anchor.id), "implicit first selection survives reordering");
    assert.equal(await level.textContent(), "2×");
    await zoomIn.click();
    await zoomOut.click();
    assert.equal(await level.textContent(), "2×");
    await fit.click();
    assert.deepEqual(await scroll(), [0,0]);
    assert.ok(Math.abs((await center(twinButton)).x-(await center(anchorButton)).x-gap) < 1);

    await page.setViewportSize({width:320,height:700});
    for (let i=0; i<4; i++) await zoomIn.click();
    assert.equal(await level.textContent(), "16×");
    assert.ok(await zoomIn.isDisabled());
    await field.scrollIntoViewIfNeeded();
    a = await center(anchorButton);
    b = await center(twinButton);
    assert.ok(b.x-a.x > 32, "nearby stars have separate pointer targets");
    const hidden = field.locator(".unexplored-dot");
    assert.equal(await hidden.count(), 254);
    assert.equal(await field.locator("button, a, [tabindex]").count(), 3);
    const passive = await center(hidden.nth(1));
    assert.ok(await field.evaluate((el, p) => el.querySelector(".star-plane") === document.elementFromPoint(p.x,p.y), passive));
    await page.mouse.click(passive.x, passive.y);
    assert.equal(await picker.inputValue(), String(anchor.id));
    assert.deepEqual(detailReads, []);
    await field.scrollIntoViewIfNeeded();
    a = await center(anchorButton);
    assert.ok(await anchorButton.evaluate((el, p) => el.contains(document.elementFromPoint(p.x,p.y)), a));
    const start = await scroll();
    await page.mouse.move(a.x,a.y);
    await page.mouse.down();
    await page.mouse.move(a.x+32,a.y-20,{steps:5});
    await page.mouse.up();
    let [left, top] = await scroll();
    assert.ok(Math.abs(left-start[0]+32)<2 && Math.abs(top-start[1]-20)<2);
    assert.deepEqual(detailReads, [], "drag from an explored marker did not open it");
    await field.focus();
    await field.press("ArrowRight");
    await page.waitForFunction(old => document.querySelector(".star-field").scrollLeft > old, left);
    await field.press("Tab");
    assert.ok(await twinButton.evaluate(el => document.activeElement === el));

    await mobile.send("Emulation.setTouchEmulationEnabled", {enabled:true});
    await field.scrollIntoViewIfNeeded();
    const f = await center(field);
    assert.ok(await field.evaluate((el,p) => el.contains(document.elementFromPoint(p.x,p.y)), f));
    const beforeSwipe = await scroll();
    const touch = (type,x,y) => mobile.send("Input.dispatchTouchEvent",
      {type, touchPoints:type === "touchEnd" ? [] : [{x,y}]});
    await touch("touchStart", f.x, f.y);
    for (let i=1; i<=6; i++) await touch("touchMove", f.x-i*9, f.y+i*3);
    await page.waitForFunction(old => document.querySelector(".star-field").scrollLeft > old+10, beforeSwipe[0]);
    // The next check needs a stationary camera even if Chromium flings on lift.
    const motion = await field.evaluateHandle(el => {
      const state = {ended:false};
      el.addEventListener("scrollend", () => { state.ended = true; }, {once:true});
      return state;
    });
    await touch("touchEnd");
    await page.waitForFunction(state => state.ended, motion);
    await motion.dispose();
    assert.deepEqual(detailReads, []);
    await mobile.send("Emulation.setTouchEmulationEnabled", {enabled:false});

    // Moving a distant ship changes the fitted bounds. The same world point
    // should stay under the center of the viewport and selection follows its ID.
    await picker.selectOption(String(twin.id));
    const relativeX = () => twinButton.evaluate(el => {
      const r = el.getBoundingClientRect(), field = el.closest(".star-field").getBoundingClientRect();
      return r.left + r.width/2 - (field.left+field.width/2);
    });
    assert.ok(Math.abs(await relativeX()) < 2);
    chart = {...chart, stars:[anchor,twin], interstellar:[{...ship,x:520}]};
    const read = page.waitForResponse(path);
    const panel = page.getByRole("region",{name:"Command console"});
    await panel.getByLabel("GB command").fill("who");
    await panel.getByRole("button",{name:"Send",exact:true}).click();
    assert.equal((await read).status(), 200);
    await page.getByText("X 520 · Y 150",{exact:true}).waitFor();
    assert.equal(await picker.inputValue(), String(twin.id));
    assert.equal(await level.textContent(), "16×");
    const offset = await relativeX();
    assert.ok(Math.abs(offset) < 2, "refreshed star offset from viewport center: " + offset);

    await field.scrollIntoViewIfNeeded();
    const label = await field.locator(".star-labels g[data-selected=true] text").boundingBox();
    const neighbor = await anchorButton.locator("span").boundingBox();
    assert.ok(label.y >= neighbor.y + neighbor.height || label.y+label.height <= neighbor.y || label.x >= neighbor.x+neighbor.width || label.x+label.width <= neighbor.x, "selected label leaves the adjacent star visible");
    if (process.env.GB_ZOOM_SCREENSHOT) await page.screenshot({path:process.env.GB_ZOOM_SCREENSHOT});
    await twinButton.click();
    await page.getByText("No planets orbit this star.").waitFor();
    assert.deepEqual(detailReads,[twin.id]);
    await page.getByRole("button",{name:"Back to universe"}).click();
    await zoomIn.click();
    await anchorButton.focus();
    await anchorButton.press("Enter");
    await page.getByText("No planets orbit this star.").waitFor();
    assert.deepEqual(detailReads,[twin.id,anchor.id]);

    chart = {stars:[anchor]};
    await page.getByRole("button",{name:"Back to universe"}).click();
    await zoomIn.click();
    await fit.click();
    assert.equal(await anchorButton.evaluate(el=>el.style.left),"50%");
    assert.equal(await anchorButton.evaluate(el=>el.style.top),"50%");
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth));
    // At fit, wheel scrolling over the map still scrolls the page.
    await field.scrollIntoViewIfNeeded();
    const initialY = await page.evaluate(()=>window.scrollY);
    await field.hover();
    await page.mouse.wheel(0,150);
    await page.waitForFunction(y => window.scrollY > y, initialY);

    // Named points can share a name or position. Inspection follows the complete
    // visible tuple across snapshot reordering and transition into exploration.
    const near = {name:"Near", x:-14, y:4};
    const sameName = {name:"Near", x:-14, y:7};
    const dense = unexplored.slice(2).map((p,i) => ({...p, name:"Distant " + i}));
    chart = {stars:[], unexplored:[near,sameName,...dense]};
    const refresh = async () => {
      const received = page.waitForResponse(path);
      await page.getByRole("button",{name:"Refresh",exact:true}).click();
      await received;
    };
    await refresh();
    const dots = field.getByRole("button",{name:/^Inspect /});
    await dots.first().waitFor();
    assert.equal(await dots.count(), 254);
    const allLabels = field.locator(".star-labels text");
    const expected = [near,sameName,...dense].map(p => p.name).sort();
    assert.deepEqual((await allLabels.allTextContents()).sort(), expected);
    assert.equal(await field.locator(".inspect-star[tabindex='0']").count(), 1);
    await picker.selectOption({label:"Near (-14, 7) · Unexplored"});
    const selectedDot = field.getByRole("button",{name:"Inspect Near, unexplored, at -14, 7"});
    await zoomIn.click();
    await zoomIn.click();
    assert.deepEqual((await allLabels.allTextContents()).sort(), expected);
    await selectedDot.focus();
    await selectedDot.press("ArrowLeft");
    const nearDot = field.getByRole("button",{name:"Inspect Near, unexplored, at -14, 4"});
    assert.ok(await nearDot.evaluate(el => el === document.activeElement && el.matches(":focus-visible")));
    await nearDot.press("Enter");
    await page.getByText("Near · Unexplored · X -14 · Y 4",{exact:true}).waitFor();
    chart = {...chart, unexplored:[...dense,sameName,near]};
    await refresh();
    await page.waitForFunction(() => document.querySelector(".inspect-star:last-of-type")?.getAttribute("aria-pressed") === "true");
    assert.equal(await picker.locator("option:checked").textContent(), "Near (-14, 4) · Unexplored");
    assert.equal(await level.textContent(), "4×");
    chart = {stars:[{...near,id:38}], unexplored:[sameName,...dense]};
    await refresh();
    await page.getByRole("button",{name:"Open Near system"}).waitFor();
    assert.equal(await picker.inputValue(), "38");
    assert.equal(await field.locator(".map-star").getAttribute("aria-description"), "Explored · settlement unknown");
    assert.deepEqual(detailReads,[twin.id,anchor.id], "inspection and discovery refresh made no system reads");
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth));

    // A representative fitted chart should label every star in place without
    // collisions. Use the actual name lengths shipped with the game.
    const names = (await readFile(new URL("../../source/star.list", import.meta.url), "utf8")).trim().split(/\r?\n/).slice(0,100);
    const points = names.map((name, i) => ({name, x:(i%10)*90 + (i*37%41), y:Math.floor(i/10)*40 + (i*17%19)}));
    chart = {stars:points.slice(0,8).map((p,id) => ({...p,id,settled:id < 2})), unexplored:points.slice(8)};
    await page.setViewportSize({width:1280, height:820});
    await fit.click();
    await refresh();
    await page.waitForFunction(() => document.querySelectorAll(".star-labels text").length === 100);
    assert.deepEqual((await allLabels.allTextContents()).sort(), [...names].sort());
    const colors = await page.locator(".universe-map").evaluate(panel => {
      const color = selector => getComputedStyle(panel.querySelector(selector)).backgroundColor;
      const glyphs = [".map-star[data-settlement=settled] span", ".map-star[data-settlement=none] span", ".inspect-star .unexplored-dot"];
      const keys = [".settled-key", ".explored-key", ".chart-legend .unexplored-dot"];
      return {points:glyphs.map(color), legend:keys.map(color), field:color(".star-field"),
        label:getComputedStyle(panel.querySelector(".star-labels g[data-selected=false] text")).fill};
    });
    assert.deepEqual(colors.points, colors.legend);
    assert.equal(new Set(colors.points).size, 3);
    const luminance = rgb => rgb.match(/\d+/g).map(Number).reduce((sum, c, i) => {
      const v = c / 255;
      return sum + [0.2126, 0.7152, 0.0722][i] * (v <= .04045 ? v/12.92 : ((v+.055)/1.055)**2.4);
    }, 0);
    const contrast = color => (luminance(color)+.05)/(luminance(colors.field)+.05);
    assert.ok(colors.points.every(color => contrast(color) >= 3));
    assert.ok(contrast(colors.label) >= 4.5);
    const overlaps = () => allLabels.evaluateAll(nodes => {
      const boxes = nodes.map(n => n.getBoundingClientRect());
      return boxes.reduce((sum, a, i) => sum + boxes.slice(i+1).filter(b =>
        a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom).length, 0);
    });
    assert.equal(await overlaps(), 0, "100-star fit keeps names readable");
    if (process.env.GB_STAR_LABELS_SCREENSHOT) await page.locator(".universe-map").screenshot({path:process.env.GB_STAR_LABELS_SCREENSHOT});
    const font = await allLabels.first().evaluate(el => getComputedStyle(el).fontSize);
    await zoomIn.click();
    assert.equal(await allLabels.first().evaluate(el => getComputedStyle(el).fontSize), font);
    assert.equal(await overlaps(), 0, "labels reflow at zoom");
  } finally {
    await mobile.detach();
    await page.unroute(path,chartRead);
    await page.unroute(path+"/*",detail);
    await page.setViewportSize(originalViewport);
    await nav.getByRole("button", {name:"Home system"}).click();
    await page.getByText("Homeworld",{exact:true}).waitFor();
  }
}
