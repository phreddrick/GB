// Disposable loopback issuer. The browser navigates both origins; gb-server
// performs discovery, real code exchange, PKCE and remote signature verification.
import assert from "node:assert/strict";
import {execFileSync} from "node:child_process";
import {createHash,generateKeyPairSync,randomBytes,sign,X509Certificate} from "node:crypto";
import {readFile,writeFile,mkdir} from "node:fs/promises";
import {createServer} from "node:https";
import {join} from "node:path";
import {chromium} from "playwright";

export async function checkOIDCBrowser({dir,startGame,env,hosted}) {
 const home=join(dir,"oidc-fixture");await mkdir(home,{mode:0o700});
 const certPath=join(home,"issuer.pem"), keyPath=join(home,"tls.key");
 execFileSync("openssl",["req","-x509","-newkey","rsa:2048","-nodes","-keyout",keyPath,"-out",certPath,"-subj","/CN=localhost","-addext","subjectAltName=DNS:localhost","-days","1"],{stdio:"ignore"});
 const cert=await readFile(certPath);
 const secret=randomBytes(32).toString("hex");
 const client="disposable-browser",callback=hosted.url+"/auth/oidc/callback";
 const keys=generateKeyPairSync("rsa",{modulusLength:2048});
 const spki=createHash("sha256").update(new X509Certificate(cert).publicKey.export({type:"spki",format:"der"})).digest("base64");
 const jwk={...keys.publicKey.export({format:"jwk"}),kid:"fixture",alg:"RS256",use:"sig"};
 const codes=new Map();let issuer,sub="approved-subject",fault="",exchanges=0;
 const json=(res,value)=>{res.setHeader("Content-Type","application/json");res.end(JSON.stringify(value));};
 const provider=createServer({cert,key:await readFile(keyPath)},async(req,res)=>{
  const u=new URL(req.url,issuer), q=u.searchParams;
  switch(u.pathname) {
  case "/.well-known/openid-configuration":return json(res,{issuer,authorization_endpoint:issuer+"/authorize",token_endpoint:issuer+"/token",jwks_uri:issuer+"/keys",id_token_signing_alg_values_supported:["RS256"]});
  case "/keys":return json(res,{keys:[jwk]});
  case "/authorize":{
   if(q.get("response_type")!=="code" || q.get("client_id")!==client || q.get("redirect_uri")!==callback || !q.get("state") || !q.get("nonce") || q.get("code_challenge_method")!=="S256"){res.writeHead(400).end();return}
   const code=randomBytes(20).toString("hex");codes.set(code,{challenge:q.get("code_challenge"),nonce:q.get("nonce")});
   const back=new URL(callback);back.searchParams.set("code",code);back.searchParams.set("state",fault==="state"?"incorrect":q.get("state"));res.writeHead(302,{Location:back.href}).end();return;
  }
  case "/token":{
   let text="";for await(const chunk of req)text+=chunk;
   const fields=new URLSearchParams(text),code=fields.get("code"),v=codes.get(code);codes.delete(code);
   if(!v || req.headers.authorization!=="Basic "+Buffer.from(client+":"+secret).toString("base64") || fields.get("redirect_uri")!==callback || createHash("sha256").update(fields.get("code_verifier")||"").digest("base64url")!==v.challenge){res.writeHead(400).end();return;}
   exchanges++;const now=Math.floor(Date.now()/1000);
   const encode=obj=>Buffer.from(JSON.stringify(obj)).toString("base64url");
   const data=encode({alg:"RS256",kid:"fixture"})+"."+encode({iss:fault==="issuer"?issuer+"/wrong":issuer,sub,aud:fault==="audience"?"other":client,nonce:fault==="nonce"?"wrong":v.nonce,iat:now,exp:now+90,email:"same@example.invalid"});
   return json(res,{token_type:"Bearer",access_token:randomBytes(16).toString("hex"),id_token:data+"."+sign("sha256",Buffer.from(fault==="signature"?data+"invalid":data),keys.privateKey).toString("base64url")});
  }
  default:res.writeHead(404).end();
  }
 });
 await new Promise(resolve=>provider.listen(0,"127.0.0.1",resolve));issuer="https://localhost:"+provider.address().port;
 const settings=join(home,"settings.json");
 await writeFile(settings,JSON.stringify({issuer,client_id:client,client_secret:secret,redirect_uri:callback}),{mode:0o600});
 const opts={...env,GB_BROWSER_ACCOUNTS_DB:join(home,"accounts.db"),GB_BROWSER_OIDC_FILE:settings,SSL_CERT_FILE:certPath};
 let game;let browser;
 try{
  game=await startGame(opts,["-dev-browser"]);
  browser=await chromium.launch({executablePath:process.env.CHROME_BIN||undefined,args:["--ignore-certificate-errors-spki-list="+hosted.spki+","+spki]});
  const page=await browser.newPage();const base=hosted.url+"/game/home/";
  const trace=[];page.on("response",r=>{const p=new URL(r.url()).pathname;if(p.startsWith("/auth/") || p==="/authorize")trace.push([p,r.status()]);});
  await page.goto(base);
  for (const path of ["start","finish"]) {
   const status=await page.evaluate(async path=>(await fetch("/auth/oidc/"+path,{method:"POST",headers:{"Content-Type":"text/plain"},body:"{}"})).status,path);
   assert.equal(status,415);
  }
  const capabilities=await page.evaluate(async()=> (await fetch("/api/local/account-options")).json());
  assert.deepEqual(Object.keys(capabilities).sort(),["account_login","request_accounts","request_game"]);
  await page.getByRole("button",{name:"Request an account"}).click();
  await page.getByLabel("Requested username").fill("external-player");
  await page.getByLabel("Request with identity provider").check();
  await page.getByRole("button",{name:"Submit request"}).click();
  try{await page.getByText(/Give this private receipt/).waitFor({timeout:8000});}catch{throw Error("OIDC request flow "+JSON.stringify(trace)+"; current path "+new URL(page.url()).pathname);}
  const login=()=>page.getByRole("button",{name:"Sign in with identity provider"}).click();
  await login();await page.getByText(/Sign-in refused/).waitFor();
  const ctl=(...args)=>JSON.parse(execFileSync(join(dir,"gbctl"),["accounts",...args],{env:{GBCTL_SERVER:"http://"+env.GB_ADMIN_ADDR,GBCTL_TOKEN:env.GB_ADMIN_TOKEN}}));
  const [row]=ctl("list");assert.equal(row.external.subject,sub);assert.equal(row.external.issuer,issuer);assert.equal(row.state,"pending");
  const file=join(home,"decision.json");await writeFile(file,JSON.stringify({id:row.id,username:row.username,target:row.target,external:row.external,action:"approve"}),{mode:0o600});
  await writeFile(file,JSON.stringify(ctl("preview","-f",file)));assert.equal(ctl("decide","-f",file).state,"approved");
  const principal=join(home,"principal.json");
  await writeFile(principal,JSON.stringify({account:row.id,external:row.external}),{mode:0o600});
  assert.equal(ctl("approver-status","-f",principal).enabled,false);
  assert.equal(ctl("grant-approver","-f",principal).enabled,true);
  const adminCLI=(...args)=>{const out=execFileSync(join(dir,"gbctl"),["-json",...args],{cwd:home,env:{GBCTL_SERVER:"http://"+env.GB_ADMIN_ADDR,GBCTL_TOKEN:env.GB_ADMIN_TOKEN}});return args[0]==="credentials"?undefined:JSON.parse(out);};
  const restart=async()=>{await game.stop();game=await startGame(opts,["-dev-browser"]);};
  const definitions=await page.evaluate(async()=>(await fetch("/api/enroll/options")).json());
  await initializeReviewWorld(home,adminCLI,opts,definitions,restart);
  await page.goto(base);const signed=page.waitForResponse(r=>new URL(r.url()).pathname==="/auth/oidc/finish");
  await login();await page.getByText("Signed in as "+row.id+".").waitFor();
  const {account_token:reviewToken,game:gameGrant}=await (await signed).json();assert.equal(gameGrant,undefined);
  await page.getByRole("button",{name:"Review account requests"}).waitFor();
  const decision=await exerciseReview({page,base,ctl,principal,env,dir,reviewToken});
  await restart();
  await page.goto(base);const replayLogin=page.waitForResponse(r=>new URL(r.url()).pathname==="/auth/oidc/finish");await login();
  const fresh=(await (await replayLogin).json()).account_token;
  assert.equal(await reviewPost(page,fresh,"design-decision",decision),200);
  await page.getByText("Signed in as "+row.id+".").waitFor();
  ctl("revoke-approver","-f",principal);
  await page.getByRole("button",{name:"Review submitted race designs"}).click();
  await page.getByText(/Review unavailable or changed/).waitFor();
  const query=join(home,"event.json");await writeFile(query,JSON.stringify({account:row.id}),{mode:0o600});
  const revoke=ctl("approver-event","-f",query);
  assert.equal(revoke.action,"revoke");
  assert.equal(ctl("approver-status","-f",principal).enabled,false);
  const replacementPage=await browser.newPage();sub="replacement-subject";
  await replacementPage.goto(base);await replacementPage.getByRole("button",{name:"Request an account"}).click();
  await replacementPage.getByLabel("Requested username").fill("recovery-proof");await replacementPage.getByLabel("Request with identity provider").check();
  await replacementPage.getByRole("button",{name:"Submit request"}).click();await replacementPage.getByText(/Give this private receipt/).waitFor();
  await replacementPage.close();
  const proof=ctl("list").find(r=>r.username==="recovery-proof");
  await writeFile(file,JSON.stringify({account:row.id,revocation:revoke.generation,previous:row.external,replacement:proof.external,receipt:proof.id}));
  ctl("rebind-approver","-f",file);
  assert.equal(ctl("approver-event","-f",query).action,"rebind");
  assert.equal(await page.evaluate(async token=>(await fetch("/api/local/account",{headers:{Authorization:"Bearer "+token}})).status,fresh),401);
  await page.goto(base);await login();await page.getByText("Signed in as "+row.id+".").waitFor();
  assert.equal(await page.getByRole("button",{name:"Review account requests"}).count(),0);
  await restart();
  assert.equal(await page.getByRole("region",{name:"Command console"}).count(),0);
  assert.equal(await page.evaluate(async()=> (await fetch("/auth/oidc/finish",{method:"POST",headers:{"Content-Type":"application/json"},body:"{}"})).status),401);
  await page.getByRole("button",{name:"Sign out"}).click();
  sub="different-subject";await login();await page.getByText(/Sign-in refused/).waitFor();
  for (fault of ["state","nonce","issuer","signature","audience"]){
   await page.goto(base);
   const denied=page.waitForResponse(r=>new URL(r.url()).pathname==="/auth/oidc/callback" && r.status()===401);
   await login();await denied;await page.getByText("sign-in refused",{exact:true}).waitFor();
  }
  assert.ok(exchanges>=6);
  fault="";
  await page.goto(base);
  const password=randomBytes(20).toString("hex");
  const receipt=await page.evaluate(async password=>{
   const r=await fetch("/api/local/account-requests",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({username:"local-player",password,target:{intent:"account"}})});
   return (await r.json()).receipt;
  },password);
  const local=ctl("list").find(r=>r.id===receipt);
  assert.ok(local);
  await writeFile(file,JSON.stringify({id:local.id,username:local.username,target:local.target,action:"approve"}));
  await writeFile(file,JSON.stringify(ctl("preview","-f",file)));ctl("decide","-f",file);
  await page.getByRole("button",{name:"Link identity provider to my approved account"}).click();
  await page.getByLabel("Existing account username").fill(local.username);
  await page.getByLabel("Existing account password").fill(password);
  await page.getByRole("button",{name:"Verify account and continue to provider"}).click();
  await page.getByText("Signed in as "+local.id+".").waitFor();
  await page.getByRole("button",{name:"Sign out"}).click();await login();
  await page.getByText("Signed in as "+local.id+".").waitFor();
 }finally{await browser?.close();await game?.stop();await new Promise(resolve=>provider.close(resolve));}
}

// Only the host-side CLI can grant or revoke. The review UI receives the
// ordinary account session through the real provider and private HTTPS route.
async function exerciseReview({page,base,ctl,principal,env,dir,reviewToken}) {
 const cli=(...args)=>JSON.parse(execFileSync(join(dir,"gbctl"),["-json",...args],{env:{
  GBCTL_SERVER:"http://"+env.GB_ADMIN_ADDR, GBCTL_TOKEN:env.GB_ADMIN_TOKEN}}));

 const world=cli("enroll-game-id").game_id;
 const reg="http://"+env.GB_ADMIN_ADDR+"/admin/v1/registration";
 assert.equal((await fetch(reg+"/window",{method:"POST",headers:{Authorization:"Bearer "+env.GB_ADMIN_TOKEN,
  "Content-Type":"application/json"},body:JSON.stringify({game:world,open:true})})).status,200);
 const bearer={Authorization:"Bearer "+reviewToken,"Content-Type":"application/json"};
 const operatorAttempt=await fetch("http://"+env.GB_ADMIN_ADDR+"/admin/v1/registration/window",{method:"POST",headers:bearer,body:JSON.stringify({game:world,open:false})});
 assert.equal(operatorAttempt.status,401);
 assert.deepEqual(await page.evaluate(async token=>{
  const headers={Authorization:"Bearer "+token,"Content-Type":"application/json"};
  return await Promise.all([fetch("/api/v1/me/home-system",{headers}),fetch("/admin/v1/registration/window",{method:"POST",headers,body:"{}"}),fetch("/api/local/review/accounts",{method:"POST",headers:{...headers,"Content-Type":"text/plain"},body:"{}"})].map(async r=>(await r).status));
 },reviewToken),[401,404,415]);
 const applicant=await page.context().browser().newPage();
 try {
  await applicant.goto(base);
  const password=randomBytes(20).toString("hex");
  await applicant.getByRole("button",{name:"Request an account"}).click();
  await applicant.getByLabel("Requested username").fill("candidate");
  await applicant.getByLabel("New account password").fill(password);
  await applicant.getByLabel("Requested access").selectOption("new-race");
  await applicant.getByRole("button",{name:"Submit request"}).click();
  await applicant.getByText(/Request received/).waitFor();
  assert.equal(await page.getByRole("link",{name:"Open standalone Racegen"}).count(),0);
  assert.equal(await page.getByRole("link",{name:"Species editor",exact:true}).count(),0);
  const target={intent:"link",game_id:world,player:2,race:"Existing fixture",governor:0};
  const link=await applicant.evaluate(async ({target,password})=>(await (await fetch("/api/local/account-requests",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({username:"mapped-fixture",password,target})})).json()).receipt,{target,password});
  const claim={id:link,username:"mapped-fixture",target,action:"approve"};
  for(const route of ["preview","decide"]){assert.equal(await reviewPost(page,reviewToken,route,claim),409);}
  await page.getByRole("button",{name:"Review account requests"}).click();
  await page.getByRole("heading",{name:"candidate"}).waitFor();
  assert.equal(await page.getByText("mapped-fixture",{exact:true}).count(),0);
  const claimFile=join(dir,"mapped-claim.json");
  await writeFile(claimFile,JSON.stringify(claim),{mode:0o600});
  const verified=ctl("preview","-f",claimFile);assert.equal(verified.binding.player,2);assert.equal(verified.binding.governor,0);
  await writeFile(claimFile,JSON.stringify(verified));assert.equal(ctl("decide","-f",claimFile).decided_by,"private-admin");
  await page.getByRole("button",{name:"Review account requests"}).click();
  await page.getByRole("button",{name:"Review approval"}).click();
  assert.equal(ctl("list").find(r=>r.username==="candidate").state,"pending");
  await page.getByRole("button",{name:"Confirm decision"}).click();
  await page.getByText("Decision recorded.").waitFor();
  const actor=ctl("list").find(r=>r.username==="external-player");
  assert.equal(ctl("list").find(r=>r.username==="candidate").decided_by,"account:"+actor.id);
  await applicant.getByLabel("Sign-in method").selectOption("account");
  await applicant.getByLabel("Username",{exact:true}).fill("candidate");
  await applicant.getByLabel("Account password").fill(password);
  const response=applicant.waitForResponse(r=>new URL(r.url()).pathname==="/auth/account");
  await applicant.getByRole("button",{name:"Sign in",exact:true}).click();
  const {account_token}=await (await response).json();
  const denials=await applicant.evaluate(async token=>Promise.all(["accounts","preview","decide","designs","design-decision"].map(async path=>(await fetch("/api/local/review/"+path,{method:"POST",headers:{Authorization:"Bearer "+token,"Content-Type":"application/json"},body:"{}"})).status)),account_token);
  assert.deepEqual(denials,[403,403,403,403,403]);
  await applicant.getByLabel("Name",{exact:true}).fill("Submitted fixture");
  await applicant.getByRole("button",{name:"Submit design for review"}).click();
  await applicant.getByText(/Race design: submitted/).waitFor();
  await page.getByRole("button",{name:"Review submitted race designs"}).click();
  await page.getByText(/Requester candidate · Account/).waitFor();
  const [submitted]=await (await fetch(reg+"/queue",{headers:{Authorization:"Bearer "+env.GB_ADMIN_TOKEN}})).json();
  assert.equal(await applicant.getByRole("link",{name:"Species editor",exact:true}).count(),1);
  const edit={game:world,revision:0,submit:true,spec:submitted.spec};
  const reviewerEdit=await page.evaluate(async ({token,edit})=>(await fetch("/api/local/registration/edit",{method:"POST",headers:{Authorization:"Bearer "+token,"Content-Type":"application/json"},body:JSON.stringify(edit)})).status,{token:reviewToken,edit});
  assert.equal(reviewerEdit,409);
  const decision={account:submitted.account,id:submitted.id,game:submitted.game,revision:submitted.revision,action:"approve"};
  await page.getByRole("button",{name:"Review placement"}).click();
  await page.getByRole("button",{name:"Confirm decision"}).click();
  await page.getByText("Decision recorded.").waitFor();
  assert.deepEqual(await (await fetch(reg+"/queue",{headers:{Authorization:"Bearer "+env.GB_ADMIN_TOKEN}})).json(),[]);
  const applicantID=ctl("list").find(r=>r.username==="candidate").id;
  const receipt=await (await fetch(reg+"/receipt?"+new URLSearchParams({account:applicantID,game:world}),{headers:{Authorization:"Bearer "+env.GB_ADMIN_TOKEN}})).json();
  assert.equal(receipt.state,"placed");assert.equal(receipt.approved_by,"account:"+actor.id);
  assert.equal(receipt.approval_grant,ctl("list").find(r=>r.username==="candidate").grant_generation);
  // Exercise a second real submission through the independent decline path.
  const rejectedUser="decline-fixture",newTarget={intent:"new-race",game_id:world};
  const rejectionID=await applicant.evaluate(async ({username,password,target})=>(await (await fetch("/api/local/account-requests",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({username,password,target})})).json()).receipt,{username:rejectedUser,password,target:newTarget});
  assert.ok(rejectionID);
  const access={id:rejectionID,username:rejectedUser,target:newTarget,action:"approve"};
  assert.equal(await reviewPost(page,reviewToken,"decide",access),200);
  const status=await applicant.evaluate(async ({username,password,edit})=>{
   const login=await fetch("/auth/account",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({username,password})});
   const session=await login.json();
   return (await fetch("/api/local/registration/edit",{method:"POST",headers:{Authorization:"Bearer "+session.account_token,"Content-Type":"application/json"},body:JSON.stringify(edit)})).status;
  },{username:rejectedUser,password,edit:{...edit,spec:{...edit.spec,name:"Decline fixture"}}});
  assert.equal(status,200);
  await page.getByRole("button",{name:"Review submitted race designs"}).click();
  await page.getByText(/Requester decline-fixture · Account/).waitFor();
  await page.getByRole("button",{name:"Review decline"}).click();
  await page.getByRole("button",{name:"Confirm decision"}).click();
  await page.getByText("Decision recorded.").waitFor();
  const declined=await (await fetch(reg+"/receipt?"+new URLSearchParams({account:rejectionID,game:world}),{headers:{Authorization:"Bearer "+env.GB_ADMIN_TOKEN}})).json();
  assert.equal(declined.state,"declined");assert.equal(declined.decline_grant,receipt.approval_grant);
  return decision;
 } finally {await applicant.close();}
}

async function reviewPost(page,token,path,body){
 return page.evaluate(async ({token,path,body})=>(await fetch("/api/local/review/"+path,{method:"POST",headers:{Authorization:"Bearer "+token,"Content-Type":"application/json"},body:JSON.stringify(body)})).status,{token,path,body});
}

async function initializeReviewWorld(dir,cli,opts,defs,restart){
 cli("universe","init","-seed","42","-stars","8","-min-planets","3","-max-planets","6");
 const world=cli("enroll-game-id").game_id;
 const manifest={schema_version:1,operator_id:"review-fixture",game_id:world,bootstrap_enabled:true,accounts:[]};
 const inputs=[];
 for(const [account,god] of [["initial",true],["existing",false]]){
  const files=["race","gov"].map(role=>join(dir,account+"-"+role));
  for(const path of files)await writeFile(path,randomBytes(24).toString("hex"),{mode:0o600});
  const out=join(dir,account+"-auth.json");
  cli("credentials","prepare","-account",account,"-race-file",files[0],"-governor-file",files[1],"-out",out,...(god?["--god-bootstrap"]:[]));
  const binding=JSON.parse(await readFile(out,"utf8"));manifest.accounts.push(binding);
  const request={credential_version:binding.credential_version,request_id:"place-"+account,game_id:world,account_id:account,god,guest:false,
   spec:{name:god?"Bootstrap fixture":"Existing fixture",race_type:0,homeworld:0,attributes:Object.fromEntries(defs.attributes.map(a=>[a.key,a.default])),sector_compat:defs.sectors.map(s=>["Land","Plated"].includes(s.name)?100:0)}};
  const input=join(dir,account+"-place.json");await writeFile(input,JSON.stringify(request),{mode:0o600});inputs.push(input);
 }
 opts.GB_ENROLL_AUTHORITY_FILE=join(dir,"authority.json");
 await writeFile(opts.GB_ENROLL_AUTHORITY_FILE,JSON.stringify(manifest),{mode:0o600});
 await restart();for(const path of inputs)cli("enroll","-f",path);
}
