import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { Layout } from "../../shared/Layout";
import type { components } from "../../shared/contract";
import { isHomeView, isUniverseView, isRaceProfile, isLoginToken, isLocalSignInOptions } from "../../shared/validators.js";
import { PlanetSurvey, surveyForOrbit } from "./PlanetSurvey";
import { CommandConsole, type ConsoleUnavailable } from "./CommandConsole";
import { UniverseMap, RaceProfile } from "./PlayerDisplays";
import "./style.css";

type Login = components["schemas"]["Login"];
type View = components["schemas"]["HomeView"];
type Destination = "home" | "universe" | "profile" | number;
function titleFor(page: Destination) {
  if (typeof page === "number") return "Planet survey";
  return { home: "Home system", universe: "Universe", profile: "Race profile" }[page];
}
const privateRequest: RequestInit = { credentials: "omit", cache: "no-store", redirect: "error", referrerPolicy: "no-referrer" };

function RaceName() {
  const [names, setNames] = useState<string[]>([]);
  const [choice, setChoice] = useState<string>();
  const [typed, setTyped] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    async function load() {
      try {
        const response = await fetch("/api/local/sign-in-options", { ...privateRequest, signal: controller.signal });
        if (!response.ok) return;
        const options: unknown = await response.json();
        if (!controller.signal.aborted && isLocalSignInOptions(options)) setNames(options.species);
      } catch { /* Optional local configuration. Typed sign-in stays available. */ }
    }
    void load();
    return () => controller.abort();
  }, []);
  const selected = choice ?? names[0] ?? "";
  return <>
    {names.length > 0 && <label>Race name
      <select name={selected ? "race" : undefined} value={selected} onChange={e => setChoice(e.target.value)}>
        {names.map(name => <option key={name} value={name}>{name}</option>)}
        <option value="">Other race…</option>
      </select>
    </label>}
    {!selected && <label>{names.length ? "Other race name" : "Race name"}
      <input name="race" autoComplete="username" value={typed} required
        onChange={e => { setTyped(e.target.value); setChoice(""); }} />
    </label>}
  </>;
}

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
        <RaceName />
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

function SystemView({ view, select }: { view: View; select: (orbit: number) => void }) {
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
          <li key={p.orbit}><span className="orbit-number">Orbit {p.orbit}</span><div><button className="planet-link" aria-label={`Survey ${p.name}, orbit ${p.orbit}`} onClick={() => select(p.orbit)}>{p.name}</button>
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
  const ticket = useRef("");
  const [consoleUnavailable, setConsoleUnavailable] = useState<ConsoleUnavailable>("unavailable");
  const [maxBytes, setMaxBytes] = useState(0);
  const expiryTimer = useRef<number | undefined>(undefined);
  const pending = useRef<AbortController | null>(null);
  const [signedIn, setSignedIn] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [view, setView] = useState<View>();
  const [destination, setDestination] = useState<Destination>("home");
  const [chart, setChart] = useState<components["schemas"]["UniverseView"]>();
  const [profile, setProfile] = useState<components["schemas"]["RaceProfile"]>();
  const [survey, setSurvey] = useState<components["schemas"]["PlanetSurvey"]>();
  const clearSession = useCallback((reason = "") => {
    window.clearTimeout(expiryTimer.current);
    ticket.current = "";
    pending.current?.abort();
    token.current = "";
    setSignedIn(false); setView(undefined); setSurvey(undefined); setDestination("home"); setChart(undefined); setProfile(undefined); setMessage(reason); setBusy(false);
  }, []);
  useEffect(() => {
    // Clear the view and credentials before the browser can cache a page for Back.
    const leave = () => flushSync(() => clearSession());
    window.addEventListener("pagehide", leave);
    return () => { window.removeEventListener("pagehide", leave); pending.current?.abort(); };
  }, []);

  async function request(selected: Destination = "home", login?: Login) {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    const options = { ...privateRequest, signal: controller.signal };
    setDestination(selected); setChart(undefined); setProfile(undefined); setSurvey(undefined); setView(undefined); setMessage(""); setBusy(true);
    try {
      if (login) {
        const response = await fetch("/auth/login", { ...options, method: "POST",
          headers: { "Content-Type": "application/json", "X-GB-Console": "1" }, body: JSON.stringify(login) });
        if (controller.signal.aborted) return;
        if (!response.ok) {
          if (response.status === 401 || response.status === 400) { setMessage("Sign-in refused. Check your credentials."); return; }
          throw new Error();
        }
        const session: unknown = await response.json();
        if (!isLoginToken(session) || !session.token) throw new Error();
        if (controller.signal.aborted) return;
        token.current = session.token;
        ticket.current = session.command_ticket ?? "";
        const access = response.headers.get("X-GB-Console-Status");
        setConsoleUnavailable(access === "busy" || access === "ineligible" ? access : "unavailable");
        setMaxBytes(session.command_max_bytes ?? 0);
        if (session.expires_at) {
          expiryTimer.current = window.setTimeout(() => clearSession("Session expired. Sign in again."),
            Math.max(0, session.expires_at * 1000 - Date.now()));
        }
        setSignedIn(true);
      }
      const home = "/api/v1/me/home-system";
      const path = typeof selected === "number" ? `${home}/planets/${selected}/survey` :
        { home, universe: "/api/v1/me/universe", profile: "/api/v1/me/race-profile" }[selected];
      const response = await fetch(path, { ...options, headers: { Authorization: "Bearer " + token.current } });
      if (controller.signal.aborted) return;
      if (response.status === 401) { clearSession("Session expired or revoked. Sign in again."); return; }
      if (typeof selected === "number" && response.status === 404) { setMessage("This planet is no longer visible."); return; }
      if (!response.ok) throw new Error();
      const data: unknown = await response.json();
      if (controller.signal.aborted) return;
      if (selected === "universe") {
        if (!isUniverseView(data)) throw new Error();
        setChart(data);
      } else if (selected === "profile") {
        if (!isRaceProfile(data)) throw new Error();
        setProfile(data);
      } else if (typeof selected === "number") {
        if (!surveyForOrbit(data, selected)) throw new Error();
        setSurvey(data);
      } else {
        if (!isHomeView(data)) throw new Error();
        setView(data);
      }
    } catch {
      if (!controller.signal.aborted) {
        if (typeof selected === "number") setMessage("Survey unavailable. Retry to load a fresh view.");
        else setMessage(token.current ? titleFor(selected) + " unavailable. Retry to load a fresh view." : "Sign-in service unavailable. Try again.");
      }
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  return <Layout title={titleFor(destination)} onHome={signedIn ? () => void request() : undefined}>{signedIn ? <>
    <div className="session-bar"><nav className="player-views" aria-label="Signed-in views">{(["home", "universe", "profile"] as const).map(page =>
      <button key={page} aria-current={destination === page ? "page" : undefined} onClick={() => void request(page)}>{titleFor(page)}</button>
    )}</nav>
    <span>{typeof destination === "number" && <button className="planet-link" onClick={() => void request()}>Back to home system</button>}{view && <>{view.race} · Governor {view.governor}</>}</span><div>
      <button disabled={busy} onClick={() => void request(destination)}>{message ? "Retry" : "Refresh"}</button>
      <button className="secondary" onClick={() => clearSession()}>Sign out</button>
    </div></div>
    {busy && <p role="status">{`Reading ${titleFor(destination).toLowerCase()}…`}</p>}
    {message && <p role="alert" className="problem">{message}</p>}
    {view && <SystemView view={view} select={n => void request(n)} />}
    {survey && <PlanetSurvey survey={survey} />}
    {chart && <UniverseMap chart={chart} />}
    {profile && <RaceProfile profile={profile} />}
    <CommandConsole ticket={ticket} unavailable={consoleUnavailable} maxBytes={maxBytes} endSession={clearSession} />
  </> : <SignIn busy={busy} message={message} submit={login => void request("home", login)} />}</Layout>;
}
createRoot(document.getElementById("root")!).render(<Home />);
