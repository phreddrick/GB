import assert from "node:assert/strict";
import {execFileSync} from "node:child_process";
import {randomBytes} from "node:crypto";
import {copyFile, writeFile} from "node:fs/promises";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "playwright";

export async function checkBrowserAccounts({browser, dir, defaultURL, hosted, gameEnv, gameID, startGame, player}) {
  const database = join(dir, "browser-accounts.db");
  await copyFile(gameEnv.GB_DB_PATH, database);
  const env = {...gameEnv, GB_DB_PATH:database};
  const secrets = Object.fromEntries(["governor","member","newcomer"].map(k => [k, randomBytes(24).toString("hex")]));
  const seed = join(dir, "seed-accounts");
  execFileSync("go", ["build","-o",seed,"./test/testdata/browser-accounts"], {cwd:fileURLToPath(new URL("../../go/",import.meta.url))});
  const hashes = JSON.parse(execFileSync(seed, [], {cwd:dir,input:JSON.stringify(secrets)}));
  // Pin the revision from a successful legacy login, exactly as an operator can.
  const before = await startGame(env, ["-dev-browser"]);
  let revision;
  try {
    const fallback = await browser.newPage();
    try {
      await fallback.route("**/api/local/account-options", route => route.fulfill({status:404,body:""}));
      await fallback.goto(defaultURL+"/game/home/");
      await fallback.getByLabel("Race password", {exact:true}).waitFor();
      assert.equal(await fallback.getByLabel("Sign-in method").count(),0);
      await fallback.getByLabel("Race name",{exact:true}).fill(player.name);
      await fallback.getByLabel("Governor number").fill("1");
      await fallback.getByLabel("Race password",{exact:true}).fill(player.passwords[0]);
      await fallback.getByLabel("Governor password",{exact:true}).fill(secrets.governor);
      await fallback.getByRole("button",{name:"Sign in",exact:true}).click();
      await fallback.getByRole("button",{name:"Sign out"}).waitFor();
    } finally {await fallback.close();}
    const options = await fetch(defaultURL + "/api/local/account-options");
    assert.deepEqual(await options.json(), {account_login:false});
    const response = await fetch(defaultURL + "/auth/login", {method:"POST",headers:{"Content-Type":"application/json"},
      body:JSON.stringify({race:player.name,governor:1,race_password:player.passwords[0],governor_password:secrets.governor})});
    assert.equal(response.status, 200);
    const {token} = await response.json();
    revision = JSON.parse(Buffer.from(token.split(".")[1],"base64url")).revision;
  } finally { await before.stop(); }
  const membership = {game_id:gameID,player:2,race:player.name,governor:1,governor_name:"Deputy",credential_revision:revision};
  const file = join(dir, "browser-accounts.json");
  const accounts = [{id:"placed",username:"member",verifier:hashes[0],memberships:[membership]},
    {id:"applicant",username:"newcomer",verifier:hashes[1],memberships:[]}];
  await writeFile(file, JSON.stringify({version:1,accounts}), {mode:0o600});
  const enabled = await startGame({...env,GB_BROWSER_ACCOUNTS_FILE:file}, ["-dev-browser"]);
  const tls = await chromium.launch({executablePath:process.env.CHROME_BIN || undefined,
    args:["--ignore-certificate-errors-spki-list="+hosted.spki]});
  try {
    for (const [driver,url] of [[browser,defaultURL],[tls,hosted.url]]) {
      const page = await driver.newPage();
      try {
        await page.goto(url+"/game/home/");
        const method = page.getByLabel("Sign-in method");
        async function login(username,password) {
          await method.selectOption("account");
          await page.getByLabel("Username",{exact:true}).fill(username);
          await page.getByLabel("Account password").fill(password);
          const response = page.waitForResponse(url+"/auth/account");
          await page.getByRole("button",{name:"Sign in",exact:true}).click();
          return response;
        }
        assert.equal((await login("newcomer",secrets.member)).status(),401);
        await page.getByRole("alert").getByText(/Sign-in refused/).waitFor();
        const newSession = await (await login("newcomer",secrets.newcomer)).json();
        await page.getByText("Signed in as applicant.").waitFor();
        assert.equal(newSession.game,undefined);
        assert.equal(await page.getByRole("region",{name:"Command console"}).count(),0);
        const read = await page.evaluate(async token => (await fetch("/api/v1/me/home-system",{headers:{Authorization:"Bearer "+token}})).status,newSession.account_token);
        assert.equal(read,401);
        await page.getByRole("button",{name:"Sign out"}).click();
        const session = await (await login("member",secrets.member)).json();
        assert.ok(session.game.command_ticket);
        const home = await page.evaluate(async token => (await fetch("/api/v1/me/home-system",{headers:{Authorization:"Bearer "+token}})).json(),session.game.token);
        assert.equal(home.governor,1);
        const panel=page.getByRole("region",{name:"Command console"});
        await panel.getByText("Ready for a command.").waitFor();
        await panel.getByLabel("GB command").fill("dissolve");
        await panel.getByRole("button",{name:"Send",exact:true}).click();
        await panel.getByRole("log").getByText(/Only the race leader may dissolve/).waitFor();
        await page.getByRole("button",{name:"Sign out"}).click();
        await method.waitFor();
      } finally {await page.close();}
    }
  } finally {await tls.close();await enabled.stop();}
}
