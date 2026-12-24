import { ProviderLogin } from "./ProviderLogin";
import { RequestReview } from "./RequestReview";
import { AccountRacegen } from "./AccountRacegen";
import { AccountRequest } from "./AccountRequest";
import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { Layout } from "../../shared/Layout";
import type { components } from "../../shared/contract";
import { isBrowserAccountOptions, isBrowserAccountSession, isBrowserAccountSelf, isHomeView, isSystemChart, isSystemMap, isRaceProfile, isLoginToken, isLocalSignInOptions } from "../../shared/validators.js";
import { PlanetSurvey, surfaceFleetOrigin, surveyForOrbit } from "./PlanetSurvey";
import { CommandConsole, type ConsoleUnavailable, type MapVisit } from "./CommandConsole";
import type { BuildSite } from "./SectorBuild";
import { UniverseMap } from "./UniverseMap";
import { RaceProfile } from "./PlayerDisplays";
import { PlanetIcon, typeLabel } from "./PlanetIcon";
import type { SelectedShip } from "./MapOrders";
import { planetTargets } from "./orbit-targets";
import { SolarSystem } from "./SolarSystem";
import "./style.css";

type Login = components["schemas"]["Login"] | components["schemas"]["BrowserAccountLogin"] | {oidc:true};
type View = components["schemas"]["HomeView"];
type Destination = "home" | "universe" | "profile" | MapVisit;
function titleFor(page: Destination) {
  if (typeof page === "object") return page.page === "survey" ? "Planet survey" : "Solar system";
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
  const [requestGame, setRequestGame] = useState<string>();
  const [oidc,setOIDC]=useState(false);
  const [supported, setSupported] = useState(false);
  const [account, setAccount] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    async function discover() {
      try {
        const response = await fetch("/api/local/account-options", {...privateRequest, signal: controller.signal});
        const data: unknown = response.ok && await response.json();
        if (!controller.signal.aborted && isBrowserAccountOptions(data)) {
          setSupported(data.account_login);
          if (data.request_accounts) {
            setRequestGame(data.request_game ?? "");
            if (location.protocol === "https:") {
              const provider = await fetch("/auth/oidc/options", {...privateRequest, signal: controller.signal});
              if (provider.ok && (await provider.json())?.supported === true && !controller.signal.aborted) setOIDC(true);
            }
          }
        }
      } catch { /* Older backends still offer race sign-in. */ }
    }
    void discover();
    return () => controller.abort();
  }, []);
  const [legacy, setLegacy] = useState(false);
  function signIn(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const fields = new FormData(form);
    const identity = { race: String(fields.get("race")), governor: Number(fields.get("governor")) };
    const racePassword = String(fields.get("race_password"));
    const login: Login = account ? {username:String(fields.get("username")), password:String(fields.get("account_password"))} : legacy ? { ...identity, password: racePassword } :
      { ...identity, race_password: racePassword, governor_password: String(fields.get("governor_password")) };
    form.querySelectorAll<HTMLInputElement>('input[type="password"]').forEach(input => { input.value = ""; });
    submit(login);
  }
  return <section className="panel home-login"><h2>Player sign-in</h2>
    {supported && <label>Sign-in method<select value={account ? "account" : "race"} onChange={e => setAccount(e.target.value === "account")}>
      <option value="race">Race and governor</option><option value="account">Browser account</option>
    </select></label>}
    <form key={account ? "account" : "race"} onSubmit={signIn}>
      {account ? <>
        <label>Username<input name="username" autoComplete="username" required /></label>
        <label>Account password<input name="account_password" type="password" autoComplete="current-password" required /></label>
      </> : <>
      <div className="fields">
        <RaceName />
        <label>Governor number<input name="governor" type="number" min="0" max="5" defaultValue="0" required /></label>
      </div>
      <label>Race password<input name="race_password" type="password" autoComplete="off" required /></label>
      {!legacy && <label>Governor password<input name="governor_password" type="password" autoComplete="off" required /></label>}
      <label className="legacy"><input type="checkbox" checked={legacy} onChange={e => setLegacy(e.target.checked)} />Legacy single-password account</label></>}
      {message && <p role="alert" className="problem">{message}</p>}
      <button disabled={busy}>{busy ? "Signing in…" : "Sign in"}</button>
    </form>
    {oidc && <ProviderLogin/>}
    {requestGame!==undefined && <AccountRequest game={requestGame} oidc={oidc}/>}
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
          <li key={p.orbit}><span className="orbit-number">Orbit {p.orbit}</span><div><button className="planet-link home-planet-link" aria-label={`Survey ${p.name}, orbit ${p.orbit}`} onClick={() => select(p.orbit)}><PlanetIcon kind={p.type ?? "unknown"}/>{p.name}</button>
            <small>{typeLabel(p.type ?? "unknown")}</small>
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
  const accountToken = useRef("");
  const [reviewRequests,setReviewRequests]=useState(false);
  const [accountID, setAccountID] = useState("");
  const [signedIn, setSignedIn] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [view, setView] = useState<View>();
  const [destination, setDestination] = useState<Destination>("home");
  const [system, setSystem] = useState<components["schemas"]["SystemMap"]>();
  const [chart, setChart] = useState<components["schemas"]["SystemChart"]>();
  const [profile, setProfile] = useState<components["schemas"]["RaceProfile"]>();
  const [survey, setSurvey] = useState<components["schemas"]["SurfaceMap"]>();
  const [selection, setSelection] = useState<SelectedShip>();
  const [buildSite, setBuildSite] = useState<BuildSite>();
  const [targetId, setTargetId] = useState("");
  const [picking, setPicking] = useState(false);
  function resetTarget() { setPicking(false); setTargetId(""); }
  const clearSession = useCallback((reason = "") => {
    window.clearTimeout(expiryTimer.current);
    accountToken.current="";setAccountID("");setReviewRequests(false);
    ticket.current = "";
    pending.current?.abort();
    token.current = "";
    setBuildSite(undefined); resetTarget(); setSelection(undefined); setSignedIn(false); setView(undefined); setSurvey(undefined); setDestination("home"); setChart(undefined); setSystem(undefined); setProfile(undefined); setMessage(reason); setBusy(false);
  }, []);
  useEffect(() => {
    if(location.hash==="#oidc"){history.replaceState(null,"",location.pathname);void request("home",{oidc:true});}
    // Clear the view and credentials before the browser can cache a page for Back.
    const leave = () => flushSync(() => clearSession());
    window.addEventListener("pagehide", leave);
    return () => { window.removeEventListener("pagehide", leave); pending.current?.abort(); };
  }, []);

  async function request(selected: Destination = "home", login?: Login, inPlace = false) {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    const options = { ...privateRequest, signal: controller.signal };
    function clearView() {
      setChart(undefined); setSystem(undefined); setProfile(undefined); setSurvey(undefined); setView(undefined);
    }
    if (!inPlace) {
      setBuildSite(undefined); clearView(); resetTarget();
      if (selected !== destination) setSelection(previous => previous?.origin.startsWith("surface:") ? undefined : previous);
    }
    setDestination(selected); setMessage(""); setBusy(true);
    try {
      if (login) {
        const external="oidc" in login;
        const isAccount = external || "username" in login;
        const response = await fetch(external ? "/auth/oidc/finish" : isAccount ? "/auth/account" : "/auth/login", { ...options, credentials:external?"same-origin":"omit", method: "POST",
          headers: { "Content-Type": "application/json", "X-GB-Console": "1" }, body: JSON.stringify(login) });
        if (controller.signal.aborted) return;
        if (!response.ok) {
          if (response.status === 401 || response.status === 400) { setMessage("Sign-in refused. Check your credentials."); return; }
          throw new Error();
        }
        let session: unknown = await response.json();
        if (controller.signal.aborted) return;
        if(external && typeof session==='object' && session && 'receipt' in session && typeof session.receipt==='string'){setMessage('Request received. Give this private receipt to your operator: '+session.receipt);return;}
        if (isAccount) {
          if (!isBrowserAccountSession(session)) throw new Error();
          if (!session.game) {
            const self = await fetch("/api/local/account", {...options, headers:{Authorization:"Bearer " + session.account_token}});
            const data: unknown = self.ok && await self.json();
            if (controller.signal.aborted) return;
            if (!isBrowserAccountSelf(data)) throw new Error();
            accountToken.current=session.account_token;setAccountID(data.account_id);setReviewRequests(data.review_requests===true);
            expiryTimer.current = window.setTimeout(() => clearSession("Session expired. Sign in again."),
              Math.max(0, session.expires_at * 1000 - Date.now()));
            return;
          }
          session = session.game;
        }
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
      const systems = "/api/v1/me/systems";
      let path: string;
      if (typeof selected === "string") path = { home, universe: systems, profile: "/api/v1/me/race-profile" }[selected];
      else if (selected.page === "system") path = systems + "/" + selected.system;
      else path = (selected.system === undefined ? home : systems + "/" + selected.system) + "/planets/" + selected.orbit + "/surface";
      const headers = new Headers({ Authorization: "Bearer " + token.current });
      if (selected === "universe" || typeof selected === "object") {
        headers.set("X-GB-Map-Ships", "1");
        headers.set("X-GB-Ship-Details", "1");
      }
      if (selected === "universe" || (typeof selected === "object" && selected.page === "system")) {
        headers.set("X-GB-Map-Orders", "1");
        headers.set("X-GB-Probe-Orders", "1");
        headers.set("X-GB-Probe-Fuel", "1");
      }
      if (typeof selected === "object" && selected.page === "survey") headers.set("X-GB-Sector-Civilians", "1");
      if (typeof selected === "object" && selected.page === "system") {
        headers.set("X-GB-System-Hazards", "1");
        headers.set("X-GB-Star-Orbit-Ships", "1");
        headers.set("X-GB-Orbit-Names", "1");
      }
      if (selected === "universe") {
        headers.set("X-GB-Ship-Routes", "1");
        headers.set("X-GB-Unexplored-Positions", "1");
        headers.set("X-GB-Unexplored-Names", "1");
        headers.set("X-GB-Star-Settlements", "1");
      }
      if (selected === "home" || (typeof selected === "object" && selected.page === "system")) headers.set("X-GB-Orbit-Types", "1");
      const response = await fetch(path, { ...options, headers });
      if (controller.signal.aborted) return;
      if (response.status === 401) { clearSession("Session expired or revoked. Sign in again."); return; }
      if (typeof selected === "object" && response.status === 404) { clearView(); setMessage(selected.page === "survey" ? "This planet is no longer visible." : "This system is no longer visible."); return; }
      if (!response.ok) throw new Error();
      const data: unknown = await response.json();
      if (controller.signal.aborted) return;
      if (selected === "universe") {
        if (!isSystemChart(data) || data.stars.length + (data.unexplored?.length ?? 0) > 256 || new Set(data.stars.map(s => s.id)).size !== data.stars.length) throw new Error();
        setSelection(prev => {
          if (prev?.origin !== "space") return prev;
          const ship = data.interstellar?.find(s => s.number === prev.ship.number);
          return ship && ship.navigation?.key === prev.ship.navigation?.key ? { ...prev, ship } : undefined;
        });
        setChart(data);
      } else if (selected === "profile") {
        if (!isRaceProfile(data)) throw new Error();
        setProfile(data);
      } else if (typeof selected === "object" && selected.page === "system") {
        if (!isSystemMap(data) || data.id !== selected.system || !data.planets.every((p, i) =>
          p.orbit === i + 1 && (!p.known || p.type === undefined || p.type === p.known.type))) throw new Error();
        setSelection(prev => {
          if (prev?.origin.split("/")[0] !== String(data.id)) return prev;
          const ships = prev.origin === String(data.id) ? data.star_orbit :
            data.planets.find(p => prev.origin === data.id + "/" + p.orbit)?.known?.orbiting;
          const ship = ships?.find(s => s.number === prev.ship.number);
          return ship && ship.navigation?.key === prev.ship.navigation?.key ? { ...prev, ship } : undefined;
        });
        setSystem(data);
      } else if (typeof selected === "object") {
        if (!surveyForOrbit(data, selected.orbit, selected.system)) throw new Error();
        setSelection(previous => {
          if (!previous || previous.origin !== surfaceFleetOrigin(data)) return previous;
          const ship = data.ships.find(ship => ship.number === previous.ship.number);
          if (ship) return { ship, origin: previous.origin, location: "Landed · Sector " + ship.x + ", " + ship.y };
          const orbiting = data.orbiting?.find(ship => ship.number === previous.ship.number);
          return orbiting ? { ship: orbiting, origin: previous.origin, location: "In orbit" } : undefined;
        });
        setSurvey(data);
      } else {
        if (!isHomeView(data)) throw new Error();
        setView(data);
      }
    } catch {
      if (!controller.signal.aborted) {
        clearView();
        if (typeof selected === "object" && selected.page === "survey") setMessage("Survey unavailable. Retry to load a fresh view.");
        else setMessage(token.current ? titleFor(selected) + " unavailable. Retry to load a fresh view." : "Sign-in service unavailable. Try again.");
      }
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  function setTarget(id: string) { setTargetId(id); setPicking(false); }
  const fleet = { selected: selection, onSelect: (ship: SelectedShip) => {
    flushSync(() => { resetTarget(); setSelection(ship); });
    document.getElementById("map-orders-title")?.focus();
  },
    pickTarget: picking && selection ? (id: string) => {
      setTarget(id);
      document.getElementById("ship-map-destination")?.focus();
    } : undefined };

  const targets = chart ? chart.stars.map(s => ({ id: String(s.id), label: s.name + " · Star " + s.id })) :
    system ? planetTargets(system) : undefined;
  const selectedOnSurface = !!survey && selection?.origin === surfaceFleetOrigin(survey);
  return <Layout hideSpeciesEditor={reviewRequests} title={titleFor(destination)} onHome={signedIn ? () => void request() : undefined}>{signedIn ? <>
    <div className="session-bar"><nav className="player-views" aria-label="Signed-in views">{(["home", "universe", "profile"] as const).map(page =>
      <button key={page} aria-current={destination === page ? "page" : undefined} onClick={() => void request(page)}>{titleFor(page)}</button>
    )}</nav>
    <span>{typeof destination === "object" && <button className="planet-link" onClick={() => void request(
      destination.page === "system" ? "universe" : destination.system === undefined ? "home" : { page: "system", system: destination.system }
    )}>{destination.page === "system" ? "Back to universe" : destination.system === undefined ? "Back to home system" : "Back to solar system"}</button>}{view && <>{view.race} · Governor {view.governor}</>}</span><div>
      <button disabled={busy} onClick={() => void request(destination, undefined, destination === "universe")}>{message ? "Retry" : "Refresh"}</button>
      <button className="secondary" onClick={() => clearSession()}>Sign out</button>
    </div></div>
    {busy && <p role="status">{`Reading ${titleFor(destination).toLowerCase()}…`}</p>}
    {message && <p role="alert" className="problem">{message}</p>}
    {view && <SystemView view={view} select={orbit => void request({ page: "survey", orbit })} />}
    {system && <SolarSystem system={system} fleet={fleet} select={orbit => void request({ page: "survey", system: system.id, orbit })} />}
    {survey && <PlanetSurvey survey={survey} fleet={fleet} onBuild={(x, y) => setBuildSite({
      system: survey.system, orbit: survey.orbit, path: "/" + survey.star + "/" + survey.planet, x, y,
    })} />}
    {chart && <UniverseMap chart={chart} fleet={fleet} open={id => void request({ page: "system", system: id })} />}
    {profile && <RaceProfile profile={profile} />}
    <CommandConsole buildSite={buildSite} closeBuild={() => setBuildSite(undefined)} visit={typeof destination === "object" ? destination : undefined} readingMap={busy}
      displayed={survey ? {address: "#planet:" + survey.system + "/" + survey.orbit, path: "/" + survey.star + "/" + survey.planet} :
        system ? {address: "#star:" + system.id, path: "/" + system.name} : undefined}
      mapPage={chart ? "universe" : String(system?.id)}
      orders={selection && (targets || selectedOnSurface) ? {
        selection, targets: targets ?? [], targetId, setTarget, picking, setPicking, busy,
        atSource: selectedOnSurface || (chart ? selection.origin === "space" : !!system && selection.origin.split("/")[0] === String(system.id)),
        clear: () => { resetTarget(); setSelection(undefined); } } : undefined}
      token={token} ticket={ticket} unavailable={consoleUnavailable} maxBytes={maxBytes} endSession={clearSession}
      onCommandComplete={() => {
        if (destination === "universe" || typeof destination === "object") void request(destination, undefined, true);
      }} />
  </> : accountID ? <section className="panel">
    <h2>Browser account</h2><p>Signed in as {accountID}.</p>
    <p>Game access is unavailable for this sign-in.</p>
    {reviewRequests ? <RequestReview token={accountToken.current}/> : <><AccountRacegen token={accountToken.current}/><a href="/racegen/">Open standalone Racegen</a></>}
    <button type="button" onClick={() => clearSession()}>Sign out</button>
  </section> : <SignIn busy={busy} message={message} submit={login => void request("home", login)} />}</Layout>;
}
createRoot(document.getElementById("root")!).render(<Home />);
