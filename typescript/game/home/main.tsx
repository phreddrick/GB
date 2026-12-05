import { useEffect, useRef, useState, type FormEvent } from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { Layout } from "../../shared/Layout";
import type { components } from "../../shared/contract";
import { isHomeView, isLoginToken } from "../../shared/validators.js";
import "./style.css";

type Login = components["schemas"]["Login"];
type View = components["schemas"]["HomeView"];
const privateRequest: RequestInit = { credentials: "omit", cache: "no-store", redirect: "error", referrerPolicy: "no-referrer" };

function SignIn({ busy, message, submit }: { busy: boolean; message: string; submit: (login: Login) => void }) {
  const [legacy, setLegacy] = useState(false);
  function signIn(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const fields = new FormData(form);
    const identity = { race: String(fields.get("race")), governor: Number(fields.get("governor")) };
    const racePassword = String(fields.get("race_password"));
    const login: Login = legacy ? { ...identity, password: racePassword } :
      { ...identity, race_password: racePassword, governor_password: String(fields.get("governor_password")) };
    form.querySelectorAll<HTMLInputElement>('input[type="password"]').forEach(input => { input.value = ""; });
    submit(login);
  }
  return <section className="panel home-login"><h2>Player sign-in</h2>
    <form onSubmit={signIn}>
      <div className="fields">
        <label>Race name<input name="race" autoComplete="username" required /></label>
        <label>Governor number<input name="governor" type="number" min="0" max="5" defaultValue="0" required /></label>
      </div>
      <label>Race password<input name="race_password" type="password" autoComplete="off" required /></label>
      {!legacy && <label>Governor password<input name="governor_password" type="password" autoComplete="off" required /></label>}
      <label className="legacy"><input type="checkbox" checked={legacy} onChange={e => setLegacy(e.target.checked)} />Legacy single-password account</label>
      {message && <p role="alert" className="problem">{message}</p>}
      <button disabled={busy}>{busy ? "Signing in…" : "Sign in"}</button>
    </form>
    <p className="note">Your session ends when you leave or reload this page.</p>
  </section>;
}

function SystemView({ view }: { view: View }) {
  const system = view.system;
  if (!system) return <section className="panel"><h2>No visible home system</h2>
    <p>This governor has no explored home system assigned to them.</p></section>;
  return <>
    <section className="system-banner"><div className="system-emblem" aria-hidden="true"><i /></div>
      <div><p>Home star</p><h2>{system.name}</h2></div>
    </section>
    <div className="system-columns">
      <section className="panel"><h2>Explored planets</h2>
        {system.planets.length ? <ol className="orbits">{system.planets.map(p =>
          <li key={p.orbit}><span className="orbit-number">Orbit {p.orbit}</span><div><strong>{p.name}</strong>
            {p.home && <small>Homeworld</small>}</div><span>{p.sectors} controlled {p.sectors === 1 ? "sector" : "sectors"}</span></li>
        )}</ol> : <p>No explored planets in view.</p>}
      </section>
      <section className="panel"><h2>Local fleet</h2>
        {system.ships.length ? <ul className="fleet">{system.ships.map(ship =>
          <li key={ship.number}><strong>{ship.name || ship.type} <small>#{ship.number}</small></strong>
            <span>{ship.name ? ship.type + " · " : ""}{ship.location}</span></li>
        )}</ul> : <p>No assigned ships in visible orbits.</p>}
      </section>
    </div>
  </>;
}

function Home() {
  const token = useRef("");
  const pending = useRef<AbortController | null>(null);
  const [signedIn, setSignedIn] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [view, setView] = useState<View>();
  function clearSession(reason = "") {
    pending.current?.abort();
    token.current = "";
    setSignedIn(false); setView(undefined); setMessage(reason); setBusy(false);
  }
  useEffect(() => {
    // Clear the view and credentials before the browser can cache a page for Back.
    const leave = () => flushSync(() => clearSession());
    window.addEventListener("pagehide", leave);
    return () => { window.removeEventListener("pagehide", leave); pending.current?.abort(); };
  }, []);

  async function request(login?: Login) {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    const options = { ...privateRequest, signal: controller.signal };
    setView(undefined); setMessage(""); setBusy(true);
    try {
      if (login) {
        const response = await fetch("/auth/login", { ...options, method: "POST",
          headers: { "Content-Type": "application/json" }, body: JSON.stringify(login) });
        if (controller.signal.aborted) return;
        if (!response.ok) {
          if (response.status === 401 || response.status === 400) { setMessage("Sign-in refused. Check your credentials."); return; }
          throw new Error();
        }
        const session: unknown = await response.json();
        if (!isLoginToken(session) || !session.token) throw new Error();
        if (controller.signal.aborted) return;
        token.current = session.token;
        setSignedIn(true);
      }
      const response = await fetch("/api/v1/me/home-system", { ...options, headers: { Authorization: "Bearer " + token.current } });
      if (controller.signal.aborted) return;
      if (response.status === 401) { clearSession("Session expired or revoked. Sign in again."); return; }
      if (!response.ok) throw new Error();
      const data: unknown = await response.json();
      if (!isHomeView(data)) throw new Error();
      if (!controller.signal.aborted) setView(data);
    } catch {
      if (!controller.signal.aborted) setMessage(token.current ? "Home system unavailable. Retry to load a fresh view." : "Sign-in service unavailable. Try again.");
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  return <Layout title="Home system">{signedIn ? <>
    <div className="session-bar"><span>{view && <>{view.race} · Governor {view.governor}</>}</span><div>
      <button disabled={busy} onClick={() => void request()}>{message ? "Retry" : "Refresh"}</button>
      <button className="secondary" onClick={() => clearSession()}>Sign out</button>
    </div></div>
    {busy && <p role="status">Reading home system…</p>}
    {message && <p role="alert" className="problem">{message}</p>}
    {view && <SystemView view={view} />}
  </> : <SignIn busy={busy} message={message} submit={login => void request(login)} />}</Layout>;
}
createRoot(document.getElementById("root")!).render(<Home />);
