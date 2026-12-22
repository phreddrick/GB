import {useState,type FormEvent} from "react";

export async function beginProvider(input:object) {
 const response=await fetch("/auth/oidc/start",{method:"POST",credentials:"same-origin",redirect:"error",cache:"no-store",
 headers:{"Content-Type":"application/json"},body:JSON.stringify(input)});
 if(!response.ok)throw Error();
 const {url}=await response.json();
 if(typeof url!=="string" || new URL(url).protocol!=="https:")throw Error();
 location.assign(url);
}

export function ProviderLogin(){
 const [message,setMessage]=useState("");
 const [link,setLink]=useState(false);
 async function connect(event:FormEvent<HTMLFormElement>){
  event.preventDefault();const fields=new FormData(event.currentTarget);event.currentTarget.reset();
  try{await beginProvider({mode:"link",username:fields.get("username"),password:fields.get("password")});}
  catch{setMessage("Could not verify the account for linking.");}
 }
 return <section aria-label="Identity provider">
  <button onClick={()=>void beginProvider({mode:"login"}).catch(()=>setMessage("Provider sign-in unavailable."))}>Sign in with identity provider</button>
  <button onClick={()=>setLink(!link)} aria-expanded={link}>Link identity provider to my approved account</button>
  {link && <form onSubmit={connect}><label>Existing account username<input name="username" autoComplete="username" required/></label>
  <label>Existing account password<input name="password" type="password" autoComplete="current-password" required/></label>
  <button>Verify account and continue to provider</button></form>}
  {message && <p role="alert">{message}</p>}
 </section>
}
