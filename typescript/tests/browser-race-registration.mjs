import assert from "node:assert/strict";
import {randomBytes} from "node:crypto";
import {execFileSync} from "node:child_process";
import {mkdir,readFile,writeFile} from "node:fs/promises";
import {join} from "node:path";

// Start a separate two-star world with only the bootstrap God enrolled, so a
// genuine approved registration has a homeworld available through the actor.
export async function checkPlacedDesign({browser,dir,hosted,env,startGame,god}){
 const home=join(dir,"placement-fixture");
 await mkdir(home,{mode:0o700});
 const settings={...env,GB_DB_PATH:join(home,"world.db"),GB_BROWSER_ACCOUNTS_DB:join(home,"accounts.db"),GB_ENROLL_AUTHORITY_FILE:""};
 const ctl=(...args)=>JSON.parse(execFileSync(join(dir,"gbctl"),["-json",...args],{cwd:home,env:{
  GBCTL_SERVER:"http://"+env.GB_ADMIN_ADDR,GBCTL_TOKEN:env.GB_ADMIN_TOKEN}}));
 let server=await startGame(settings,["-dev-browser"]);
 const page=await browser.newPage();
 try {
  ctl("universe","init","-seed","42","-stars","2","-min-planets","3","-max-planets","6");
  const world=ctl("enroll-game-id").game_id;
  await server.stop();
  const manifest=JSON.parse(await readFile(env.GB_ENROLL_AUTHORITY_FILE,"utf8"));
  manifest.game_id=world;
  settings.GB_ENROLL_AUTHORITY_FILE=join(home,"authority.json");
  await writeFile(settings.GB_ENROLL_AUTHORITY_FILE,JSON.stringify(manifest),{mode:0o600});
  const bootstrap=JSON.parse(await readFile(god.path,"utf8"));bootstrap.game_id=world;
  const input=join(home,"bootstrap.json");await writeFile(input,JSON.stringify(bootstrap),{mode:0o600});
  server=await startGame(settings,["-dev-browser"]);
  assert.equal(ctl("enroll","-f",input).result.placement.player_num,1);
  const url=hosted.url+"/game/home/";
  const name="new-designer",password=randomBytes(20).toString("hex");
  await page.goto(url);
  await page.getByRole("button",{name:"Request an account"}).click();
  await page.getByLabel("Requested username").fill(name);
  await page.getByLabel("New account password").fill(password);
  await page.getByLabel("Requested access").selectOption("new-race");
  await page.getByRole("button",{name:"Submit request"}).click();
  await page.getByText(/Request received/).waitFor();
  const [row]=ctl("accounts","list");assert.equal(row.target.game_id,world);
  const file=join(home,"review.json");
  await writeFile(file,JSON.stringify({id:row.id,username:name,target:row.target,action:"approve"}),{mode:0o600});
  await writeFile(file,JSON.stringify(ctl("accounts","preview","-f",file)));ctl("accounts","decide","-f",file);
  const login=async()=>{
   await page.getByLabel("Sign-in method").selectOption("account");
   await page.getByLabel("Username",{exact:true}).fill(name);
   await page.getByLabel("Account password").fill(password);
   await page.getByRole("button",{name:"Sign in",exact:true}).click();
  };
  const reg="http://"+env.GB_ADMIN_ADDR+"/admin/v1/registration";
  const headers={Authorization:"Bearer "+env.GB_ADMIN_TOKEN,"Content-Type":"application/json"};
  const post=(p,body)=>fetch(reg+p,{method:"POST",headers,body:JSON.stringify(body)});
  assert.equal((await post("/window",{game:world,open:true})).status,200);
  await login();await page.getByLabel("Name",{exact:true}).fill("Registered wayfarers");
  await page.getByRole("button",{name:"Submit design for review"}).click();
  await page.getByText(/Race design: submitted/).waitFor();
  const [design]=await (await fetch(reg+"/queue",{headers})).json();
  const decision={id:design.id,account:row.id,revision:design.revision,game:world,action:"approve"};
  for(let i=0;i<2;i++){
   const response=await post("/decision",decision);assert.equal(response.status,200);
   assert.equal((await response.json()).state,"placed");
  }
  await page.getByRole("button",{name:"Sign out"}).click();
  const game=page.waitForResponse(hosted.url+"/api/v1/me/home-system");
  await login();
  const view=await (await game).json();assert.equal(view.race,"Registered wayfarers");assert.equal(view.governor,0);
  await page.getByRole("region",{name:"Command console"}).getByText("Ready for a command.").waitFor();
 } finally {await page.close();await server.stop();}
}
