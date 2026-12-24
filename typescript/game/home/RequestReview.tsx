import { useState } from "react";
import type { components } from "../../shared/contract";

type Design = components["schemas"]["AccountDesign"] & {requester:string};
type AccountRequest = components["schemas"]["ReviewedAccountRequest"];
type Action = "approve" | "reject";
type Queue = "accounts" | "designs";
type Choice = {description: string; route: string; decision: object};

export function RequestReview({token}: {token: string}) {
  const [accounts, setAccounts] = useState<AccountRequest[]>([]);
  const [designs, setDesigns] = useState<Design[]>([]);
  const [queue, setQueue] = useState<Queue>("accounts");
  const [next, setNext] = useState("");
  const [choice, setChoice] = useState<Choice>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");

  async function post<T>(route: string, data: object): Promise<T> {
    const res = await fetch("/api/local/review/" + route, {method: "POST", cache: "no-store",
      credentials: "omit", redirect: "error", headers: {Authorization: "Bearer " + token,
        "Content-Type": "application/json"}, body: JSON.stringify(data)});
    if (!res.ok) throw Error();
    return res.json() as Promise<T>;
  }
  async function run(fn: () => Promise<void>) {
    setBusy(true); setMessage(""); setChoice(undefined);
    try { await fn(); } catch {
      setAccounts([]); setDesigns([]); setNext("");
      setMessage("Review unavailable or changed. Refresh the queue before making another decision.");
    } finally { setBusy(false); }
  }
  async function load(q: Queue, after = "") {
    setQueue(q); setNext(""); setAccounts([]); setDesigns([]);
    if (q === "accounts") {
      const page = await post<{requests: AccountRequest[]; next: string}>(q, {after});
      setAccounts(page.requests.filter(row => row.target.intent !== "link")); setNext(page.next);
      if (!page.requests.length) setMessage("No pending account requests on this page.");
    } else {
      const rows = (await post<{requester:string;design:components["schemas"]["AccountDesign"]}[]>(q, {after})).map(({requester,design})=>({...design,requester}));
      setDesigns(rows); setNext(rows.length === 50 ? rows[49].account : "");
      if (!rows.length) setMessage("No submitted designs on this page.");
    }
  }
  function preview(r: AccountRequest, action: Action) {
    void run(async () => {
      const decision = await post<object>("preview", {id:r.id, username:r.username, target:r.target,
        external:r.external, action});
      setChoice({description: action + " account request for " + r.username, route:"decide",decision});
    });
  }
  function selectDesign(d: Design, action: Action) {
    setChoice({description:action + " design " + d.spec.name, route:"design-decision",
      decision:{account:d.account,game:d.game,id:d.id,revision:d.revision,action}});
  }
  return <section aria-label="Request review"><h3>Request review</h3>
    <button disabled={busy} onClick={() => void run(() => load("accounts"))}>Review account requests</button>
    <button disabled={busy} onClick={() => void run(() => load("designs"))}>Review submitted race designs</button>
    {accounts.map(r => <article key={r.id}><h4>{r.username}</h4>
      <p>Receipt {r.id}</p>
      <p>{r.target.intent === "link" ? `Existing race ${r.target.race} · player ${r.target.player} · governor ${r.target.governor}` :
        r.target.intent === "new-race" ? "Account with a new Racegen design" : "Account only"}</p>
      {"game_id" in r.target && <p>Game {r.target.game_id}</p>}
      <p>{r.external ? r.external.issuer + " · " + r.external.subject : "Local password request"}</p>
      <button disabled={busy} onClick={() => preview(r,"approve")}>Review approval</button>
      <button disabled={busy} onClick={() => preview(r,"reject")}>Review rejection</button></article>)}
    {designs.map(d => <article key={d.id}><h4>{d.spec.name}</h4>
      <p>Requester {d.requester} · Account {d.account} · Game {d.game} · Revision {d.revision} · {d.state}</p>
      <details><summary>Race profile</summary><pre>{JSON.stringify(d.spec,null,2)}</pre></details>
      <button disabled={busy} onClick={() => selectDesign(d,"approve")}>Review placement</button>
      <button disabled={busy} onClick={() => selectDesign(d,"reject")}>Review decline</button></article>)}
    {next && <button disabled={busy} onClick={() => void run(() => load(queue,next))}>Next page</button>}
    {choice && <section aria-label="Confirm decision"><p>{choice.description}</p>
      <pre>{JSON.stringify(choice.decision,null,2)}</pre>
      <button disabled={busy} onClick={() => void run(async () => {
        await post(choice.route,choice.decision);
        try { await load(queue); setMessage("Decision recorded."); }
        catch { setMessage("Decision recorded. Refresh the queue to see its current state."); }
      })}>Confirm decision</button>
      <button disabled={busy} onClick={() => setChoice(undefined)}>Cancel</button></section>}
    <p role="status">{message}</p></section>;
}
