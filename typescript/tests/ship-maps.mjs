import { chromium } from "playwright";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { copyFile } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

export async function checkShipMaps({browser, dir, url, spki, player, placement, gameEnv, startGame, probe = false, ctl}) {
  const database = join(dir, "browser-ships.db");
  await copyFile(gameEnv.GB_DB_PATH, database); // source engine has stopped
  const seed = join(dir, "seed-browser-ships");
  execFileSync("go", ["build", "-o", seed, "./test/testdata/browser-ships"], {
    cwd:fileURLToPath(new URL("../../go/", import.meta.url)),
  });
  execFileSync(seed, probe ? ["probes"] : [], {cwd:dir});
  const game = await startGame({...gameEnv, GB_DB_PATH:database}, ["-dev-browser"]);
  const tlsBrowser = spki && await chromium.launch({executablePath: process.env.CHROME_BIN || undefined,
    args: ["--ignore-certificate-errors-spki-list=" + spki]});
  const page = await (tlsBrowser || browser).newPage();
  const orders = [];
  const frames = [];
  page.on("websocket", socket => socket.on("framesent", ({payload}) => {
    frames.push(payload);
    if (typeof payload === "string" && payload.startsWith("order #") && payload.includes(" map ")) orders.push(payload);
  }));
  async function signIn() {
    await page.getByLabel("Race name", {exact:true}).fill(player.name);
    await page.getByLabel("Race password", {exact:true}).fill(player.passwords[0]);
    await page.getByLabel("Governor password", {exact:true}).fill(player.passwords[1]);
    await page.getByRole("button", {name:"Sign in", exact:true}).click();
    await page.getByText("Homeworld", {exact:true}).waitFor();
  }
  try {
    await page.goto(url + "/game/home/");
    await signIn();
    if (probe) {
      await checkProbeOrders({page, url, placement, orders, frames, ctl});
      return;
    }
    await page.getByRole("button", {name:new RegExp("Survey .*orbit " + (placement.home_planet+1) + "$")}).click();
    const ships = page.getByRole("list", {name:"Planetary ships"});
    const shuttle = ships.getByRole("listitem").filter({hasText:"#3 Skylark"});
    await shuttle.getByText(/^Landed · Sector/).waitFor();
    const surfaceURL = url + "/api/v1/me/home-system/planets/" + (placement.home_planet+1) + "/surface";
    const panel = page.getByRole("region", {name:"Command console"});
    async function commandRead(command, path) {
      await panel.getByText("Ready for a command.").waitFor();
      const read = page.waitForResponse(path);
      await panel.getByLabel("GB command").fill(command);
      await panel.getByRole("button", {name:"Send",exact:true}).click();
      const response = await read;
      assert.equal(response.status(), 200);
      return response.json();
    }
    await shuttle.getByRole("button", {name:/Select .*Skylark/}).click();
    const shipPane = page.getByRole("region", {name:"Ship navigation"});
    const details = shipPane.getByLabel("Ship details");
    const fact = label => details.locator("div").filter({has:page.getByText(label, {exact:true})}).locator("dd");
    assert.equal(await fact("Fuel").textContent(), "80.0 / 100");
    assert.equal(await fact("Crew").textContent(), "2 / 10");
    assert.equal(await fact("Mass").textContent(), "5.00");
    assert.equal(await fact("Damage").textContent(), "0%");
    const homeSurface = await commandRead("survey", surfaceURL);
    const homePath = "/" + homeSurface.star + "/" + homeSurface.planet;
    const scopePath = panel.getByLabel("Command scope and action points").locator("code");
    assert.ok((await panel.getByRole("log").textContent()).includes("=== " + homePath + "  ("));
    assert.equal(await scopePath.textContent(), homePath);
    const ownedTile = page.getByRole("region", {name:"Surface map"}).locator(".tile-controlled").first();
    await ownedTile.click();
    const sector = await ownedTile.getAttribute("data-cell");
    await page.getByRole("button", {name:"Build ship", exact:true}).click();
    const build = page.getByRole("dialog", {name:"Build ship"});
    assert.match(await build.textContent(), new RegExp("Sector " + (Number(sector) % homeSurface.width) + ", " + Math.floor(Number(sector) / homeSurface.width)));
    const hull = build.getByLabel("Hull type");
    await hull.selectOption(":");
    assert.equal(await hull.locator("option[value=s]").count(), 0, "factory-only Shuttle is excluded");
    assert.ok(await build.getByRole("button", {name:"Confirm build"}).isEnabled());
    await build.getByRole("button", {name:"Cancel",exact:true}).click();
    await build.waitFor({state:"hidden"});
    assert.ok(!frames.some(frame => frame.startsWith("build ")), "cancel did not send a command");
    await commandRead("cs #3", surfaceURL);
    const shipScope = await scopePath.textContent();
    assert.ok(shipScope.endsWith("/#3"));
    const reload = page.waitForResponse(surfaceURL);
    await page.getByRole("button", {name:"Refresh",exact:true}).click();
    await reload;
    await shuttle.getByText(/^Landed · Sector/).waitFor();
    await panel.getByText("Ready for a command.").waitFor();
    assert.equal(await scopePath.textContent(), shipScope);
    const planetEntries = () => frames.filter(line => line.startsWith("cs #planet:"));
    assert.deepEqual(planetEntries(), ["cs #planet:" + placement.home_star + "/" + homeSurface.orbit]);
    const after = await commandRead("launch #3", surfaceURL);
    assert.match(await panel.getByRole("log").textContent(), /launched from planet/);
    assert.equal(after.orbiting.length, 1);
    const {details: launched, ...launchedIdentity} = after.orbiting[0];
    assert.deepEqual(launchedIdentity, {number:3,name:"Skylark",type:"Shuttle"});
    assert.ok(launched.fuel < 80);
    await shipPane.getByText(/Skylark/).first().waitFor();
    await details.getByText(launched.fuel.toFixed(1) + " / 100", {exact:true}).waitFor();
    assert.deepEqual(after.ships.map(sh => sh.number), [placement.government_ship]);
    await shuttle.getByText("In orbit", {exact:true}).waitFor();
    assert.deepEqual(await page.locator(".surface-chart .ship-count").allTextContents(), ["1"]);
    const nav = page.getByRole("navigation",{name:"Signed-in views"});
    await nav.getByRole("button",{name:"Universe"}).click();
    const deep = page.getByRole("list",{name:"Interstellar ships"});
    await deep.getByText("X 14200.25 · Y -12700.5").waitFor();
    assert.match(await deep.textContent(), /#4 Far Scout/);
    assert.equal(await shipPane.count(), 0, "Leaving Survey clears its ship selection.");
    assert.equal(await page.locator(".space-marker").count(), 1);
    if (process.env.GB_SHIP_CHART_SCREENSHOT) await page.locator(".universe-map").screenshot({path: process.env.GB_SHIP_CHART_SCREENSHOT});
    await page.getByRole("button",{name:"Zoom in",exact:true}).click();
    const refreshed = await commandRead("who", url + "/api/v1/me/systems");
    const {navigation: scout, destination, details: courseDetails, ...scoutIdentity} = refreshed.interstellar[0];
    assert.equal(refreshed.interstellar.length, 1);
    const outer = refreshed.unexplored[0];
    assert.deepEqual(destination, {label:outer.name, x:outer.x, y:outer.y});
    const route = page.locator(".ship-routes g");
    const description = label => deep.getByText("Destination: " + label, {exact:false});
    await description(outer.name).waitFor();
    const outerDot = page.getByRole("button", {name:`Inspect ${outer.name}, unexplored, at ${outer.x}, ${outer.y}`});
    async function checkRouteAlignment(endMarker) {
      const [start, end] = await route.evaluate(group => {
        const [a,b] = group.querySelectorAll("line");
        const screenPoint = (x,y) => {
          const p = new DOMPoint(x.baseVal.value, y.baseVal.value).matrixTransform(a.getScreenCTM());
          return [p.x,p.y];
        };
        return [screenPoint(a.x1,a.y1), screenPoint(b.x2,b.y2)];
      });
      for (const [xy, marker] of [[start,page.locator(".space-marker")], [end,endMarker]]) {
        const box = await marker.boundingBox();
        assert.ok(box && Math.abs(xy[0]-box.x-box.width/2)<1 && Math.abs(xy[1]-box.y-box.height/2)<1,
          "route endpoint stays centered on its plotted marker");
      }
      assert.equal(await route.locator("line").first().getAttribute("marker-end"), "url(#route-arrow)");
      assert.equal(await route.evaluate(el => getComputedStyle(el).pointerEvents), "none");
    }
    await checkRouteAlignment(outerDot);
    await page.locator(".star-field").evaluate(el => el.scrollBy(31,18));
    await checkRouteAlignment(outerDot);
    assert.equal(scout.speed, 2);
    assert.match(scout.key, /^[A-Z2-7]{26,64}$/);
    assert.equal(typeof courseDetails.fuel, "number");
    assert.deepEqual(scoutIdentity, {number:4,name:"Far Scout",type:"Shuttle",x:14200.25,y:-12700.5});
    assert.equal(await page.getByLabel("Zoom level").textContent(), "2×");
    await page.getByRole("button",{name:"Fit map",exact:true}).click();
    await checkRouteAlignment(outerDot);
    const all = [...refreshed.stars, ...refreshed.unexplored, ...refreshed.interstellar];
    const xs=all.map(p=>p.x), ys=all.map(p=>p.y);
    const x0=Math.min(...xs), x1=Math.max(...xs), y0=Math.min(...ys), y1=Math.max(...ys);
    const extent=Math.max((x1-x0)/160,(y1-y0)/76);
    const [left,top]=await page.locator(".space-marker").evaluate(el=>[parseFloat(el.style.left),parseFloat(el.style.top)]);
    assert.ok(Math.abs(left-(50+(14200.25-(x1+x0)/2)/extent/2))<0.001);
    assert.ok(Math.abs(top-(50-(-12700.5-(y1+y0)/2)/extent))<0.001);
    const navigation = page.getByRole("region", {name:"Ship navigation"});
    const response = page.getByRole("region", {name:"Map order response"});
    const draft = panel.getByLabel("GB command");
    const chartPath = url + "/api/v1/me/systems";
    assert.equal(await route.getAttribute("data-selected"), "false");
    assert.equal((await commandRead("order #4 speed 0", chartPath)).interstellar[0].destination, undefined);
    await route.waitFor({state:"detached"});
    assert.equal(await description(outer.name).count(), 0);
    await commandRead("order #4 speed 2", chartPath);
    await description(outer.name).waitFor();
    await draft.fill("survey");
    await page.locator(".space-marker").focus();
    await page.locator(".space-marker").press("Enter");
    assert.equal(await deep.getByRole("button").getAttribute("aria-pressed"), "true");
    assert.equal(await route.getAttribute("data-selected"), "true");
    assert.equal(await route.evaluate(el => getComputedStyle(el).strokeDasharray), "none");
    const star = String(placement.home_star);
    const source = star + "/" + (placement.home_planet + 1);
    const targetOrbit = placement.home_planet === 0 ? 2 : 1;
    const chartURL = url + "/api/v1/me/systems";
    const systemURL = chartURL + "/" + star;
    async function review(action) {
      await navigation.getByRole("button",{name: action === "start" ? "Review start at speed 1" : "Review destination",exact:true}).click();
    }
    async function confirm(action, readURL, expected) {
      const before = orders.length;
      const read = page.waitForResponse(readURL);
      const button = navigation.getByRole("button", {name:"Confirm " + action});
      // Two activations before the browser receives the response must send once.
      await button.evaluate(el => { el.click(); el.click(); });
      await read;
      await response.getByText(expected).waitFor();
      assert.equal(orders.length, before + 1);
      assert.equal(await draft.inputValue(), "survey");
    }
    await navigation.getByRole("button",{name:"Pick destination on map"}).click();
    const unknown = refreshed.unexplored[0];
    const inspect = page.getByRole("button", {name:`Inspect ${unknown.name}, unexplored, at ${unknown.x}, ${unknown.y}`});
    await inspect.press("Enter");
    await page.getByRole("status").filter({hasText:unknown.name + " · Unexplored"}).waitFor();
    assert.equal(await navigation.getByLabel("Map destination").inputValue(), "");
    assert.equal(await navigation.getByLabel("Map destination").getByRole("option",{name:unknown.name}).count(), 0);
    assert.deepEqual(orders, []);
    await page.getByRole("button",{name:/^Choose .* as destination, star/}).press("Space");
    assert.equal(await navigation.getByLabel("Map destination").inputValue(), star);
    await review("destination");
    await navigation.getByRole("button",{name:"Cancel review"}).click();
    await review("destination");
    assert.deepEqual(orders, []);
    await confirm("destination", chartURL, /#4 destination .*speed 2/);
    const homeStar = refreshed.stars.find(st => st.id === placement.home_star);
    await description(homeStar.name).waitFor();
    await checkRouteAlignment(page.getByRole("button", {name:`Open ${homeStar.name} at ${homeStar.x}, ${homeStar.y}`}));
    assert.equal(await navigation.getByRole("button",{name:"Review start at speed 1"}).count(), 0);
    await page.getByRole("button",{name:/^Open .* system$/}).click();
    await navigation.getByText(/#4 Far Scout/).waitFor();
    const homeName = refreshed.stars.find(s => s.id === placement.home_star).name;
    await scopePath.getByText("/" + homeName, {exact:true}).waitFor();
    assert.equal(await draft.inputValue(), "survey");
    const displayed = await commandRead("map", systemURL);
    assert.equal(displayed.nova_stage, 13);
    const warning = page.getByRole("region", {name:"Active hazards"});
    await warning.getByText("Nova in progress · Stage 13").waitFor();
    await warning.getByText(/next full update advances to stage 14/).waitFor();
    const toxic = displayed.planets.find(p => p.known?.toxic_sector_risk);
    assert.ok(toxic, "explored fixture planet exceeds the environmental damage threshold");
    await warning.getByRole("listitem").filter({hasText:toxic.known.name}).getByText(/randomly chosen sector/).waitFor();
    assert.equal(await warning.evaluate(el => el.parentElement.getAttribute("aria-live")), "polite");
    if (process.env.GB_HAZARD_SCREENSHOT) await warning.screenshot({path:process.env.GB_HAZARD_SCREENSHOT});
    const unseen = displayed.planets.find(p => !p.known && p.name);
    assert.ok(unseen, "a real unexplored planet in the displayed system");
    const target = star + "/" + unseen.orbit;
    const destinationReply = (number, speed) =>
      "#" + number + " destination /" + homeName + "/" + unseen.name + " (map " + target + "); speed " + speed + ".";
    assert.deepEqual(await navigation.getByLabel("Map destination").locator("option").evaluateAll(opts => opts.map(o => o.value)),
      ["", ...displayed.planets.map(p => star + "/" + p.orbit)]);
    assert.ok((await panel.getByRole("log").textContent()).includes("Star /" + homeName + " —"));
    await commandRead("cs #3", systemURL);
    await panel.getByLabel("Command scope and action points").getByText("ship", {exact:true}).waitFor();
    const manualScope = await scopePath.textContent();
    const reread = page.waitForResponse(systemURL);
    await page.getByRole("button", {name:"Refresh", exact:true}).click();
    await reread;
    await page.getByRole("group", {name:"Planet orbits"}).waitFor();
    await panel.getByText("Ready for a command.", {exact:true}).waitFor();
    assert.equal(await scopePath.textContent(), manualScope);
    assert.deepEqual(frames.filter(line => line.startsWith("cs #star:")), ["cs #star:" + star]);
    await draft.fill("survey");
    const remoteStar = (Number(star) + 1) % 256;
    await page.route(chartURL, route => route.fulfill({json:{stars:[
      {id:Number(star),name:homeName,x:0,y:0},
      {id:remoteStar,name:"Remote",x:10,y:20},
    ]}}), {times:1});
    await page.route(chartURL + "/" + remoteStar, async route => {
      assert.equal(await route.request().headerValue("X-GB-Orbit-Names"), "1");
      await route.fulfill({json:{
        id:remoteStar, name:"Remote", planets:[
          {orbit:1, known:{name:"Known world",type:"earth",x:1,y:2}},
          {orbit:2, known:null}, // Slot without destination metadata.
          {orbit:3, known:null, name:"Outer world"},
        ],
      }});
    }, {times:1});
    await navigation.getByRole("button",{name:"Browse explored systems"}).click();
    await navigation.getByLabel("Destination system").selectOption(String(remoteStar));
    await navigation.getByLabel("Map destination").selectOption(remoteStar + "/3");
    assert.deepEqual(await navigation.getByLabel("Map destination").locator("option").evaluateAll(options => options.map(option => option.value)),
      ["", String(remoteStar), remoteStar + "/1", remoteStar + "/3"]);
    await review("destination");
    await navigation.getByText(/Remote \/ Outer world/).last().waitFor();
    assert.equal(orders.length, 1, "reviewing a remote destination did not send an order");
    await navigation.getByRole("button", {name:"Cancel review", exact:true}).click();
    await navigation.getByRole("button", {name:"Use current map destinations"}).click();
    await navigation.getByLabel("Map destination").selectOption(target);
    await review("destination");
    await confirm("destination", systemURL, destinationReply(4, 2));
    const fleet = page.getByRole("list",{name:"Ships in orbit"});
    await fleet.getByText("#3 Skylark · Shuttle").waitFor();
    const badge = page.locator(".orbit-fleet-badge");
    assert.equal(await badge.count(), 1);
    if (process.env.GB_SHIP_SYSTEM_SCREENSHOT) await page.locator("section").filter({has:fleet}).last().screenshot({path: process.env.GB_SHIP_SYSTEM_SCREENSHOT});
    await badge.click();
    assert.equal(await fleet.getByRole("button").getAttribute("aria-pressed"), "true");
    await navigation.getByRole("button",{name:"Pick destination on map"}).click();
    await page.getByRole("button",{name:"Choose " + unseen.name + " as destination, orbit " + unseen.orbit + " (unexplored)", exact:true}).press("Enter");
    assert.equal(orders.length, 2, "choosing an unexplored orbit does not send an order");
    assert.equal(await scopePath.textContent(), manualScope);
    assert.equal(await navigation.getByLabel("Map destination").inputValue(), target);
    await review("start");
    await confirm("start", systemURL, /Speed unchanged/);
    await review("destination");
    await confirm("destination", systemURL, destinationReply(3, 0));
    await review("start");
    await confirm("start", systemURL, destinationReply(3, 1));
    await navigation.getByLabel("Ship details").locator("div").filter({has:page.getByText("Speed", {exact:true})}).getByText(/^1 \/ /).waitFor();
    assert.equal(orders[0].split(" ").at(-1), scout.key);
    assert.equal(orders[1].split(" ").at(-1), scout.key);
    const shuttleKey = orders[2].split(" ").at(-1);
    assert.notEqual(shuttleKey, scout.key);
    assert.ok(orders.slice(2).every(line => line.endsWith(" " + shuttleKey)));
    assert.deepEqual(orders.map(line => line.slice(0, line.lastIndexOf(" "))), [
      "order #4 map space destination " + star, "order #4 map space destination " + target,
      "order #3 map " + source + " start " + target, "order #3 map " + source + " destination " + target,
      "order #3 map " + source + " start " + target]);
    assert.deepEqual(planetEntries(), ["cs #planet:" + source], "choosing an orbit as an order target keeps console scope");
    // Both are explored. Name-prefix lookup for Arc would select Arcadia at the earlier orbit.
    const arcOrbit = Math.max(targetOrbit, homeSurface.orbit);
    const priorOutput = await panel.getByRole("log").textContent();
    await page.getByRole("button",{name:new RegExp("^Survey Arc, .*orbit " + arcOrbit + " ")}).press("Enter");
    const exact = await commandRead("survey", systemURL + "/planets/" + arcOrbit + "/surface");
    assert.equal(exact.planet, "Arc");
    assert.ok((await panel.getByRole("log").textContent()).startsWith(priorOutput + "=== /" + homeName + "/Arc  ("));
    assert.equal(await scopePath.textContent(), "/" + homeName + "/Arc");
    assert.deepEqual(planetEntries(), ["cs #planet:" + source, "cs #planet:" + star + "/" + arcOrbit]);
    await page.getByRole("button", {name:"Back to solar system"}).click();
    await scopePath.getByText("/" + homeName, {exact:true}).waitFor();
    await page.getByRole("button",{name:new RegExp("^Survey .*orbit " + (placement.home_planet+1) + " ") }).press("Enter");
    await shuttle.getByText("In orbit", {exact:true}).waitFor();
    assert.match(await panel.getByRole("log").textContent(), /launched from planet/);
    // Confirm from the actual home sector. The command response triggers a
    // fresh Survey from the actor on both the loopback and HTTPS transports.
    const site = homeSurface.sectors.find(cell => cell.controlled);
    await page.getByRole("region", {name:"Surface map"}).locator(`[data-cell="${site.y * homeSurface.width + site.x}"]`).click();
    await page.getByRole("button", {name:"Build ship", exact:true}).click();
    await hull.selectOption(":");
    assert.equal(await scopePath.textContent(), homePath);
    const buildRefresh = page.waitForResponse(systemURL + "/planets/" + homeSurface.orbit + "/surface");
    await build.getByRole("button", {name:"Confirm build"}).click();
    const buildResponse = await buildRefresh;
    assert.equal(buildResponse.status(), 200);
    const built = await buildResponse.json();
    assert.deepEqual(frames.filter(frame => frame.startsWith("build ")), [`build : ${site.x},${site.y} #planet:${source}`]);
    const priorIds = new Set([...after.ships, ...after.orbiting].map(ship => ship.number));
    const added = built.ships.filter(ship => !priorIds.has(ship.number));
    assert.deepEqual(added.map(ship => [ship.type, ship.x, ship.y]), [["Space Probe", site.x, site.y]]);
    const newShip = ships.getByRole("listitem").filter({has: page.getByRole("button", {name:`Select #${added[0].number} Space Probe`, exact:true})});
    await newShip.getByText(`Landed · Sector ${site.x}, ${site.y}`, {exact:true}).waitFor();
    // A legacy/read-only login gets the real actor views, but no command ticket.
    await page.getByRole("button",{name:"Sign out"}).click();
    await page.route("**/auth/login", async route => {
      const request = route.request();
      const headers = { ...request.headers() };
      delete headers["x-gb-console"];
      await route.continue({headers});
    }, {times:1});
    const login = page.waitForResponse(url + "/auth/login");
    await signIn();
    assert.equal((await (await login).json()).command_ticket, undefined);
    await nav.getByRole("button",{name:"Universe"}).click();
    await deep.getByRole("button").press("Enter");
    await navigation.getByLabel("Map destination").selectOption(star);
    assert.ok(await navigation.getByRole("button",{name:"Review destination"}).isDisabled());
    await navigation.getByText("Command access is unavailable for this sign-in.").waitFor();
    assert.equal(await response.count(), 0, "new session has no previous order feedback");
    assert.equal(orders.length, 5);
  } finally {
    await page.close();
    if (tlsBrowser) await tlsBrowser.close();
    await game.stop();
  }
}

async function checkProbeOrders({page, url, placement, orders, frames, ctl}) {
  const consoleRegion = page.getByRole("region", {name:"Command console"});
  const navigation = page.getByRole("region", {name:"Ship navigation"});
  const reply = page.getByRole("region", {name:"Map order response"});
  const draft = consoleRegion.getByLabel("GB command");
  const button = name => navigation.getByRole("button", {name, exact:true});
  const chartURL = url + "/api/v1/me/systems";
  const systemURL = chartURL + "/" + placement.home_star;
  const ready = () => consoleRegion.getByText("Ready for a command.", {exact:true}).waitFor();
  await ready();
  // Only an explicit console submission belongs in command history.
  const beforeTyped = frames.length;
  await draft.fill("wHo");
  await draft.press("Enter");
  await consoleRegion.getByRole("log").getByText(/Vesper/).waitFor();
  await ready();
  assert.deepEqual(frames.slice(beforeTyped), ["wHo"]);
  const preOrdersFrames = frames.length;
  await draft.fill("ExAmInE T");
  const chartRead = page.waitForResponse(chartURL);
  await page.getByRole("navigation", {name:"Signed-in views"}).getByRole("button", {name:"Universe"}).click();
  const chart = await chartRead;
  const projection = await chart.json();
  const scout = projection.interstellar.find(ship => ship.name === "Scout Probe");
  assert.deepEqual(scout.navigation.probe, {mode:"off", can_scout:true, can_survey:false});
  // Ask the real server for its older map-order schema using the same player
  // session. No probe field may leak into the prior bundle's strict decoder.
  const authorization = await chart.request().headerValue("authorization");
  assert.ok(authorization);
  const legacy = await page.evaluate(async ({url, authorization}) => {
    const result = await fetch(url, {headers: {
      authorization, "X-GB-Map-Ships":"1", "X-GB-Map-Orders":"1",
    }});
    return result.ok ? result.json() : null;
  }, {url:chartURL, authorization});
  assert.deepEqual(legacy?.interstellar.find(ship => ship.number === scout.number)?.navigation,
    {key:scout.navigation.key, speed:2});
  await page.getByRole("list", {name:"Interstellar ships"}).getByRole("button", {name:/Scout Probe/}).click();
  assert.ok(await button("Survey this system").isDisabled());
  assert.ok(await button("Stop automation").isDisabled());
  await button("Scout nearest star").press("Space");
  await navigation.getByText(/Starts a stopped probe at speed 1/).waitFor();
  assert.ok(await button("Confirm scout").evaluate(el => document.activeElement === el));
  const point = projection.unexplored[0];
  await page.getByRole("button", {name:`Inspect ${point.name}, unexplored, at ${point.x}, ${point.y}`}).press("Enter");
  await page.getByText(`${point.name} · Unexplored · X ${point.x} · Y ${point.y}`,{exact:true}).waitFor();
  assert.equal(await navigation.getByLabel("Map destination").inputValue(), "");
  assert.deepEqual(frames.slice(preOrdersFrames), []);
  await page.getByRole("button",{name:"Zoom in",exact:true}).click();
  await button("Cancel review").press("Space");
  assert.deepEqual(orders, []);

  async function confirm(name, readURL, text, keyboard = false) {
    const count = orders.length;
    const read = page.waitForResponse(readURL);
    if (keyboard) await button(name).press("Space");
    else await button(name).evaluate(el => { el.click(); el.click(); });
    await reply.getByText(text).waitFor();
    const refreshed = await read;
    assert.equal(refreshed.status(), 200);
    await ready();
    assert.equal(orders.length, count + 1);
    assert.equal(await draft.inputValue(), "ExAmInE T");
    return refreshed.json();
  }

  await button("Scout nearest star").click();
  assert.equal(orders.length, 0);
  let refreshed = await confirm("Confirm scout", chartURL, /\/explore scout/);
  assert.deepEqual(refreshed.interstellar[0].navigation, {
    ...scout.navigation, probe:{...scout.navigation.probe, mode:"scout"},
  });
  await navigation.getByText("Last seen automation: Scout nearest unexplored star", {exact:true}).waitFor();
  assert.equal(await page.getByLabel("Zoom level").textContent(), "2×");
  await page.getByText(`${point.name} · Unexplored · X ${point.x} · Y ${point.y}`,{exact:true}).waitFor();
  await draft.press("Control+p");
  assert.equal(await draft.inputValue(), "wHo");
  await draft.press("ArrowDown");
  assert.equal(await draft.inputValue(), "ExAmInE T");
  assert.equal(orders.length, 1);
  await button("Stop automation").press("Space");
  assert.equal(orders.length, 1);
  refreshed = await confirm("Confirm stop automation", chartURL, /\/explore off/, true);
  assert.deepEqual(refreshed.interstellar[0].navigation, scout.navigation);

  await page.getByLabel("Selected star").selectOption(String(placement.home_star));
  const open = page.getByRole("button", {name:/^Open .* system$/}).first();
  await open.click();
  const fleet = page.getByRole("list", {name:"Ships in orbit"});
  const survey = fleet.getByRole("button", {name:/Survey Probe/});
  await survey.press("Enter");
  await navigation.getByLabel("Ship details").locator("div").filter({has:page.getByText("Speed", {exact:true})}).getByText(/^0 \/ /).waitFor();
  await button("Survey this system").click();
  assert.equal(orders.length, 2);
  // A real disposable scheduled-engine segment reloads the actor's ship
  // instance between review and confirmation. The stopped probe remains in
  // the same physical place. The old capability must still be refused.
  ctl("segment");
  refreshed = await confirm("Confirm survey", systemURL, /Ship selection expired/);
  const readSurvey = () => refreshed.planets[placement.home_planet].known.orbiting.find(ship => ship.number === 3);
  assert.equal(readSurvey().navigation.probe.mode, "off");
  assert.equal(readSurvey().navigation.speed, 0);
  await navigation.waitFor({state:"hidden"});

  await survey.click();
  await button("Survey this system").press("Space");
  assert.equal(orders.length, 3);
  refreshed = await confirm("Confirm survey", systemURL, /\/explore survey/, true);
  assert.equal(readSurvey().navigation.probe.mode, "survey");
  assert.equal(readSurvey().navigation.speed, 1);
  await navigation.getByText("Last seen automation: Survey this system", {exact:true}).waitFor();
  await navigation.getByLabel("Ship details").locator("div").filter({has:page.getByText("Speed", {exact:true})}).getByText(/^1 \/ /).waitFor();

  await page.getByRole("button", {name:"Back to universe"}).click();
  await page.getByRole("list", {name:"Interstellar ships"}).getByRole("button", {name:/Scout Probe/}).click();
  await button("Scout nearest star").click();
  await confirm("Confirm scout", chartURL, /\/explore scout/);
  ctl("segment");
  const arrived = page.waitForResponse(chartURL);
  await page.getByRole("button", {name:"Refresh", exact:true}).click();
  const discovered = await (await arrived).json();
  const star = discovered.stars.find(st => st.name === point.name && st.x === point.x && st.y === point.y);
  assert.ok(star, "real Scout movement discovered the inspected star");
  assert.ok(!discovered.interstellar?.some(ship => ship.number === scout.number));
  const arrivedURL = chartURL + "/" + star.id;
  const systemRead = page.waitForResponse(arrivedURL);
  await page.getByRole("button", {name:`Open ${star.name} at ${star.x}, ${star.y}`}).press("Enter");
  const res = await systemRead;
  assert.equal(await res.request().headerValue("X-GB-Star-Orbit-Ships"), "1");
  const arrivedSystem = await res.json();
  assert.deepEqual(arrivedSystem.star_orbit.map(sh => sh.number), [scout.number]);
  assert.ok(arrivedSystem.planets.every(p => !p.known));
  assert.equal(await page.locator(".solar-plot .orbit-fleet-badge").count(), 0);
  const older = await page.evaluate(async ({url, authorization}) => (await fetch(url, {headers:{
    authorization, "X-GB-Map-Ships":"1", "X-GB-Map-Orders":"1", "X-GB-Probe-Orders":"1", "X-GB-Orbit-Types":"1",
  }})).json(), {url:arrivedURL, authorization});
  const {star_orbit, nova_stage, ...priorShape} = arrivedSystem;
  assert.equal(nova_stage, 0);
  assert.deepEqual(older, {...priorShape, planets:priorShape.planets.map(({name, ...slot}) => slot)});
  const atStar = page.getByRole("list",{name:"Ships in star orbit"}).getByRole("button",{name:/Scout Probe/});
  await atStar.press("Enter");
  await navigation.getByText(star.name + " · Star orbit", {exact:false}).waitFor();
  await button("Survey this system").press("Space");
  assert.equal(orders.length, 5);
  refreshed = await confirm("Confirm survey", arrivedURL, /\/explore survey/, true);
  assert.equal(refreshed.star_orbit[0].navigation.probe.mode, "survey");
  await button("Stop automation").click();
  refreshed = await confirm("Confirm stop automation", arrivedURL, /\/explore off/);
  assert.equal(refreshed.star_orbit[0].navigation.probe.mode, "off");
  assert.equal(refreshed.star_orbit[0].navigation.speed, 2);

  // The same scheduled segment left the dry Survey Probe safely in place.
  // Reopen its system and check the real actor projection, browser status and
  // the stricter old decoder's unchanged response shape.
  await page.getByRole("button", {name:"Back to universe"}).click();
  await page.getByLabel("Selected star").selectOption(String(placement.home_star));
  const fuelRead = page.waitForResponse(systemURL);
  await open.click();
  const fuelResponse = await fuelRead;
  assert.equal(await fuelResponse.request().headerValue("X-GB-Probe-Fuel"), "1");
  const fuelView = await fuelResponse.json();
  const fuelProbeAt = view => view.planets[placement.home_planet].known.orbiting.find(ship => ship.number === 3).navigation.probe;
  assert.deepEqual(fuelProbeAt(fuelView), {mode:"survey", can_scout:true, can_survey:true, fuel_state:"stranded"});
  await survey.press("Enter");
  await navigation.getByText("Paused. No reachable refueling stop has been confirmed. The probe checks again on later turns.", {exact:true}).waitFor();
  const priorFuelShape = await page.evaluate(async ({url, authorization}) => (await fetch(url, {headers: {
    authorization, "X-GB-Map-Ships":"1", "X-GB-Map-Orders":"1", "X-GB-Probe-Orders":"1",
  }})).json(), {url:systemURL, authorization});
  assert.deepEqual(fuelProbeAt(priorFuelShape), {mode:"survey", can_scout:true, can_survey:true});

  // Give the new browser an actual legacy-shaped reply from the server's
  // opt-in projection. The navigation control still works without fuel status.
  await page.route(systemURL, async route => {
    const headers = await route.request().allHeaders();
    delete headers["x-gb-probe-fuel"];
    await route.continue({headers});
  });
  const legacyRead = page.waitForResponse(systemURL);
  await page.getByRole("button", {name:"Refresh", exact:true}).click();
  assert.deepEqual(fuelProbeAt(await (await legacyRead).json()), fuelProbeAt(priorFuelShape));
  await page.unroute(systemURL);
  if (!await navigation.isVisible()) await survey.press("Enter");
  await navigation.getByText("Last seen automation: Survey this system", {exact:true}).waitFor();
  assert.equal(await navigation.getByText(/No reachable refueling stop/).count(), 0);
  assert.equal(await draft.inputValue(), "ExAmInE T");

  const origin = placement.home_star + "/" + (placement.home_planet + 1);
  assert.deepEqual(orders.map(line => line.slice(0, line.lastIndexOf(" "))), [
    "order #4 map space explore scout",
    "order #4 map space explore off",
    "order #3 map " + origin + " explore survey",
    "order #3 map " + origin + " explore survey",
    "order #4 map space explore scout",
    "order #4 map " + star.id + " explore survey",
    "order #4 map " + star.id + " explore off",
  ]);
  assert.notEqual(orders[2].split(" ").at(-1), orders[3].split(" ").at(-1));
  assert.deepEqual(frames.slice(preOrdersFrames), [
    ...orders.slice(0, 2), "cs #star:" + placement.home_star, ...orders.slice(2, 5),
    "cs #star:" + star.id, ...orders.slice(5), "cs #star:" + placement.home_star,
  ], "one scope change per system entry, and only the confirmed ship orders");
}
