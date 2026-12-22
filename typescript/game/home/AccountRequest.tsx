import {beginProvider} from "./ProviderLogin";
import { useState, type FormEvent } from "react";
import type { components } from "../../shared/contract";

type Target = components["schemas"]["BrowserAccountRequest"]["target"];

export function AccountRequest({ game,oidc }: { game: string;oidc:boolean }) {
  const [external,setExternal]=useState(false);
  const [open, setOpen] = useState(false);
  const [intent, setIntent] = useState("account");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");

  async function request(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const form = event.currentTarget;
    const fields = new FormData(form);
    let target: Target = { intent: "account" };
    if (intent === "link") {
      target = { intent, game_id: game, player: Number(fields.get("player")),
        race: String(fields.get("race")), governor: Number(fields.get("governor")) };
    } else if (intent === "new-race") {
      target = { intent, game_id: game };
    }
    if(external && oidc){
      setBusy(true);
      try{await beginProvider({mode:"request",username:fields.get("username"),target});}
      catch{setMessage("Provider request unavailable.");setBusy(false);}
      return;
    }
    const password = String(fields.get("password"));
    const length = new TextEncoder().encode(password).length;
    if (length < 12 || length > 72) {
      setMessage("Use a password of 12 to 72 UTF-8 bytes.");
      return;
    }
    form.querySelector<HTMLInputElement>('input[type="password"]')!.value = "";
    setBusy(true);
    setMessage("");
    try {
      const response = await fetch("/api/local/account-requests", {
        method: "POST", credentials: "omit", cache: "no-store", redirect: "error",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: fields.get("username"), password, target }),
      });
      const reply = response.ok ? await response.json() : undefined;
      if (reply?.received === true && typeof reply.receipt === "string" && /^[A-Za-z0-9_-]{16,64}$/.test(reply.receipt)) {
        setMessage("Request received. Save this private receipt and give it to your operator for review: " + reply.receipt);
        setOpen(false);
      } else {
        setMessage(response.status === 400 ? "Check the username, password length and requested game."
          : "Request unavailable. Try again later.");
      }
    } catch {
      setMessage("Request status unknown. Contact your operator before submitting again.");
    } finally {
      setBusy(false);
    }
  }

  return <section aria-label="Account requests">
    {!open && <button type="button" onClick={() => { setMessage(""); setOpen(true); }}>Request an account</button>}
    {open && <form onSubmit={request}>
      <h3>Request an account</h3>
      <label>Requested username<input name="username" pattern="[A-Za-z0-9_\-]{1,64}" maxLength={64} autoComplete="username" required /></label>
      {oidc && <label><input type="checkbox" checked={external} onChange={e=>setExternal(e.target.checked)}/>Request with identity provider</label>}
      {!external && <><label>New account password<input name="password" type="password" maxLength={72} autoComplete="new-password" required /></label>
      <small>Use 12 to 72 UTF-8 bytes.</small></>}
      <label>Requested access<select value={intent} onChange={e => setIntent(e.target.value)}>
        <option value="account">Account only</option>
        {game && <option value="link">Link an existing race and governor</option>}
        {game && <option value="new-race">Request a new race through Racegen</option>}
      </select></label>
      {intent === "link" && <>
        <label>Player number<input name="player" type="number" min="2" required /></label>
        <label>Existing race name<input name="race" required maxLength={64} /></label>
        <label>Existing governor number<input name="governor" type="number" defaultValue="0" min="0" max="5" required /></label>
      </>}
      {intent === "new-race" && <p>Approval opens your account. When registration opens, save and submit your design from your account home. Placement requires operator approval.</p>}
      <button disabled={busy}>Submit request</button>
      <button type="button" disabled={busy} onClick={() => setOpen(false)}>Cancel request</button>
    </form>}
    {message && <p role="status">{message}</p>}
  </section>;
}
