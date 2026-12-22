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
  await game.stop();game=await startGame(opts,["-dev-browser"]);
  await page.goto(base);await login();await page.getByText("Signed in as "+row.id+".").waitFor();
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
