import { chromium } from "playwright";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { copyFile } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

export async function checkShipMaps({browser, dir, url, spki, player, placement, gameEnv, startGame}) {
  const database = join(dir, "browser-ships.db");
  await copyFile(gameEnv.GB_DB_PATH, database); // source engine has stopped
  const seed = join(dir, "seed-browser-ships");
  execFileSync("go", ["build", "-o", seed, "./test/testdata/browser-ships"], {
    cwd:fileURLToPath(new URL("../../go/", import.meta.url)),
  });
  execFileSync(seed, [], {cwd:dir});
  const game = await startGame({...gameEnv, GB_DB_PATH:database}, ["-dev-browser"]);
  const tlsBrowser = spki && await chromium.launch({executablePath: process.env.CHROME_BIN || undefined,
    args: ["--ignore-certificate-errors-spki-list=" + spki]});
  const page = await (tlsBrowser || browser).newPage();
  try {
    await page.goto(url + "/game/home/");
    await page.getByLabel("Race name", {exact:true}).fill(player.name);
    await page.getByLabel("Race password", {exact:true}).fill(player.passwords[0]);
    await page.getByLabel("Governor password", {exact:true}).fill(player.passwords[1]);
    await page.getByRole("button", {name:"Sign in", exact:true}).click();
    await page.getByText("Homeworld", {exact:true}).waitFor();
    await page.getByRole("button", {name:/^Survey .*orbit/}).click();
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
    const after = await commandRead("launch #3", surfaceURL);
    assert.match(await panel.getByRole("log").textContent(), /launched from planet/);
    assert.deepEqual(after.orbiting, [{number:3,name:"Skylark",type:"Shuttle"}]);
    assert.deepEqual(after.ships.map(sh => sh.number), [placement.government_ship]);
    await shuttle.getByText("In orbit", {exact:true}).waitFor();
    assert.deepEqual(await page.locator(".surface-chart .ship-count").allTextContents(), ["1"]);
    const nav = page.getByRole("navigation",{name:"Signed-in views"});
    await nav.getByRole("button",{name:"Universe"}).click();
    const deep = page.getByRole("list",{name:"Interstellar ships"});
    await deep.getByText("X 14200.25 · Y -12700.5").waitFor();
    assert.match(await deep.textContent(), /#4 Far Scout/);
    assert.equal(await page.locator(".space-marker").count(), 1);
    if (process.env.GB_SHIP_CHART_SCREENSHOT) await page.locator(".universe-map").screenshot({path: process.env.GB_SHIP_CHART_SCREENSHOT});
    const refreshed = await commandRead("who", url + "/api/v1/me/systems");
    assert.deepEqual(refreshed.interstellar, [{number:4,name:"Far Scout",type:"Shuttle",x:14200.25,y:-12700.5}]);
    const all = [...refreshed.stars, ...refreshed.unexplored, ...refreshed.interstellar];
    const xs=all.map(p=>p.x), ys=all.map(p=>p.y);
    const x0=Math.min(...xs), x1=Math.max(...xs), y0=Math.min(...ys), y1=Math.max(...ys);
    const extent=Math.max((x1-x0)/160,(y1-y0)/76);
    const [left,top]=await page.locator(".space-marker").evaluate(el=>[parseFloat(el.style.left),parseFloat(el.style.top)]);
    assert.ok(Math.abs(left-(50+(14200.25-(x1+x0)/2)/extent/2))<0.001);
    assert.ok(Math.abs(top-(50-(-12700.5-(y1+y0)/2)/extent))<0.001);
    await page.getByRole("button",{name:/^Open .* system$/}).click();
    const fleet = page.getByRole("list",{name:"Ships in orbit"});
    await fleet.getByText("#3 Skylark · Shuttle").waitFor();
    assert.equal(await page.locator(".solar-planet .orbit-fleet-badge").count(), 1);
    if (process.env.GB_SHIP_SYSTEM_SCREENSHOT) await page.locator("section").filter({has:fleet}).last().screenshot({path: process.env.GB_SHIP_SYSTEM_SCREENSHOT});
    await commandRead("order #3 speed 1", url + "/api/v1/me/systems/" + placement.home_star);
    assert.match(await panel.getByRole("log").textContent(), /Skylark\s+1\s/);
    await page.locator(".solar-planet").filter({has:page.locator(".orbit-fleet-badge")}).press("Enter");
    await shuttle.getByText("In orbit", {exact:true}).waitFor();
    assert.match(await panel.getByRole("log").textContent(), /launched from planet/);
  } finally {
    await page.close();
    if (tlsBrowser) await tlsBrowser.close();
    await game.stop();
  }
}
