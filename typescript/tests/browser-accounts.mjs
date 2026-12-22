import {checkPlacedDesign} from "./browser-race-registration.mjs";
import assert from "node:assert/strict";
import {execFileSync} from "node:child_process";
import {randomBytes} from "node:crypto";
import {copyFile, mkdir, writeFile} from "node:fs/promises";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "playwright";

export async function checkBrowserAccounts({browser, dir, defaultURL, hosted, gameEnv, gameID, startGame, player, god}) {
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
  } finally {await enabled.stop();}
  try {
    await checkDurableAccounts({browser,tls,dir,defaultURL,hosted,env,startGame,player,gameID});
    await checkPlacedDesign({browser:tls,dir,hosted,env,startGame,god});
  }
  finally {await tls.close();}
}

async function checkDurableAccounts({browser,tls,dir,defaultURL,hosted,env,startGame,player,gameID}) {
  const home=join(dir,"private-accounts");
  await mkdir(home,{mode:0o700});
  const durable={...env,GB_BROWSER_ACCOUNTS_DB:join(home,"accounts.db")};
  let server=await startGame(durable,["-dev-browser"]);
  const admin="http://"+env.GB_ADMIN_ADDR+"/admin/v1/account-requests";
  const headers={Authorization:"Bearer "+env.GB_ADMIN_TOKEN,"Content-Type":"application/json"};
  const post=async(op,decision,auth=headers)=>fetch(admin+"/"+op,{method:"POST",headers:auth,body:JSON.stringify(decision)});
  const cases=[[browser,defaultURL,"deputy","link"],[tls,hosted.url,"designer","new-race"],[tls,hosted.url,"declined","account"]];
  const passwords=new Map();
  const receipts=new Map();
  const ctl=(...args)=>JSON.parse(execFileSync(join(dir,'gbctl'),['accounts',...args],{cwd:dir,env:{GBCTL_SERVER:'http://'+env.GB_ADMIN_ADDR,GBCTL_TOKEN:env.GB_ADMIN_TOKEN}}));
  try {
    for(const [driver,url,username,intent] of cases){
      const page=await driver.newPage();
      const password=randomBytes(20).toString("hex");
      passwords.set(username,password);
      try{
        await page.goto(url+"/game/home/");
        await page.getByRole("button",{name:"Request an account"}).click();
        await page.getByLabel("Requested username").fill(username);
        await page.getByLabel("New account password").fill(password);
        await page.getByLabel("Requested access").selectOption(intent);
        if(intent==="link"){
          await page.getByLabel("Player number").fill("2");
          await page.getByLabel("Existing race name").fill(player.name);
          await page.getByLabel("Existing governor number").fill("1");
        }
        await page.getByRole("button",{name:"Submit request"}).click();
        const receipt=await page.getByText(/Request received/).innerText();
        receipts.set(username,receipt.split(': ').at(-1));
        await page.getByLabel("Sign-in method").selectOption("account");
        await page.getByLabel("Username",{exact:true}).fill(username);
        await page.getByLabel("Account password",{exact:true}).fill(password);
        await page.getByRole("button",{name:"Sign in",exact:true}).click();
        await page.getByRole("alert").getByText(/Sign-in refused/).waitFor();
      }finally{await page.close();}
    }
    assert.equal((await fetch(admin)).status,401);
    const rows=ctl('list');
    assert.equal(rows.length,3);
    for(const row of rows){
      if(row.target.intent!=="account") assert.equal(row.target.game_id,gameID);
      assert.equal(receipts.get(row.username),row.id);
      const decision={id:row.id,username:row.username,target:row.target,action:row.username==="declined"?"reject":"approve"};
      assert.equal((await post("decide",decision,{"Content-Type":"application/json"})).status,401);
      const reviewFile=join(home,row.id+".json");
      await writeFile(reviewFile,JSON.stringify(decision),{mode:0o600});
      const reviewed=ctl("preview","-f",reviewFile);
      if(row.target.intent==="link"){
        assert.equal(reviewed.binding.governor_name,"Deputy");
        assert.equal((await post("decide",decision)).status,409);
      }
      await writeFile(reviewFile,JSON.stringify(reviewed));
      assert.equal(ctl("decide","-f",reviewFile).state,decision.action==="reject"?"rejected":"approved");
      assert.equal((await post("decide",reviewed)).status,200);
    }
    await server.stop();server=await startGame(durable,["-dev-browser"]);
    const reg="http://"+env.GB_ADMIN_ADDR+"/admin/v1/registration";
    const regPost=(p,body)=>fetch(reg+p,{method:"POST",headers,body:JSON.stringify(body)});
    assert.equal((await regPost("/window",{game:gameID,open:true})).status,200);
    for(const [driver,url,username,intent] of cases){
      const page=await driver.newPage();
      try{
        await page.goto(url+"/game/home/");
        await page.getByLabel("Sign-in method").selectOption("account");
        await page.getByLabel("Username",{exact:true}).fill(username);
        await page.getByLabel("Account password",{exact:true}).fill(passwords.get(username));
        const response=page.waitForResponse(url+"/auth/account");
        await page.getByRole("button",{name:"Sign in",exact:true}).click();
        const reply=await response;
        if(username==="declined"){assert.equal(reply.status(),401);continue;}
        const session=await reply.json();
        assert.ok(session.account_token);
        if(intent==="link"){
          const panel=page.getByRole("region",{name:"Command console"});
          await panel.getByText("Ready for a command.").waitFor();
          await panel.getByLabel("GB command").fill("dissolve");
          await panel.getByRole("button",{name:"Send",exact:true}).click();
          await panel.getByRole("log").getByText(/Only the race leader may dissolve/).waitFor();
        }else{
          await page.getByRole("button",{name:"Sign out"}).waitFor();
          assert.equal(session.game,undefined);
          await page.getByRole("heading",{name:"Racegen registration"}).waitFor();
          await page.getByLabel("Name",{exact:true}).fill("Test wayfarers");
          await page.getByRole("button",{name:"Save account draft"}).click();
          await page.getByText("Account draft saved.").waitFor();
          await page.getByRole("button",{name:"Sign out"}).click();
          await page.getByLabel("Sign-in method").selectOption("account");
          await page.getByLabel("Username",{exact:true}).fill(username);
          await page.getByLabel("Account password",{exact:true}).fill(passwords.get(username));
          await page.getByRole("button",{name:"Sign in",exact:true}).click();
          assert.equal(await page.getByLabel("Name",{exact:true}).inputValue(),"Test wayfarers");
          await page.getByRole("button",{name:"Submit design for review"}).click();
          await page.getByText(/Race design: submitted/).waitFor();
          assert.equal((await fetch(reg+"/queue")).status,401);
          const [sub]=await (await fetch(reg+"/queue",{headers})).json();
          assert.equal(sub.account,receipts.get(username));
          assert.equal(sub.spec.name,"Test wayfarers");
          assert.equal((await regPost("/decision",{game:gameID,account:sub.account,id:sub.id,revision:sub.revision,action:"reject"})).status,200);
          assert.equal(await page.getByRole("region",{name:"Command console"}).count(),0);
        }
      }finally{await page.close();}
    }
    await server.stop();
    const replacement={...durable,GB_DB_PATH:join(dir,"replacement-world.db"),GB_ENROLL_AUTHORITY_FILE:""};
    server=await startGame(replacement,["-dev-browser"]);
    const ctlEnv={GBCTL_SERVER:"http://"+env.GB_ADMIN_ADDR,GBCTL_TOKEN:env.GB_ADMIN_TOKEN};
    execFileSync(join(dir,"gbctl"),["universe","init","-seed","42","-stars","2","-min-planets","3","-max-planets","6"],{cwd:dir,env:ctlEnv});
    const options=await (await fetch(defaultURL+"/api/local/account-options")).json();
    assert.ok(options.request_game && options.request_game!==gameID);
    const response=await fetch(defaultURL+"/auth/account",{method:"POST",headers:{"Content-Type":"application/json",Origin:defaultURL},
      body:JSON.stringify({username:"deputy",password:passwords.get("deputy")})});
    assert.equal(response.status,200);
    const replaced=await response.json();
    assert.ok(replaced.account_token);
    assert.equal(replaced.game,undefined);
  }finally{await server.stop();}
}
