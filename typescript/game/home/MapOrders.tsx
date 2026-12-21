import { useEffect, useRef, useState, type RefObject } from "react";
import { isSystemChart, isSystemMap } from "../../shared/validators.js";
import type { components } from "../../shared/contract";
import { shipLabel } from "./ship-label";

type Ship = components["schemas"]["MapShip"];
type Mode = components["schemas"]["MapProbeNavigation"]["mode"];
type Review = "destination" | "start" | Mode;

const actions = {
  scout: "Scout nearest star",
  survey: "Survey this system",
  off: "Stop automation",
} as const;

const modes = {
  off: "Off",
  scout: "Scout nearest unexplored star",
  survey: "Survey this system",
} as const;

export type SelectedShip = { ship: Ship; origin: string; location: string };
export type FleetSelection = {
  selected?: SelectedShip;
  pickTarget?: (id: string) => void;
  onSelect: (selection: SelectedShip) => void;
};
export type MapOrdersContext = {
  selection: SelectedShip;
  targets: { id: string; label: string }[];
  clear: () => void;
  targetId: string;
  setTarget: (id: string) => void;
  picking: boolean;
  setPicking: (picking: boolean) => void;
  busy: boolean;
  atSource: boolean;
};

function ShipDetails({ details }: { details: components["schemas"]["ShipDetails"] }) {
  const facts = [
    ["Crew", details.crew + " / " + details.max_crew],
    ["Fuel", details.fuel.toFixed(1) + " / " + details.max_fuel],
    ["Resources", details.resources + " / " + details.max_resources],
    ["Damage", details.damage + "%"],
    ["Destruct", details.destruct + " / " + details.max_destruct],
    ["Troops", details.troops],
    ["Hangar", details.hangar + " / " + details.max_hangar],
    ["Speed", details.speed + " / " + details.max_speed],
    ["Mass", details.mass.toFixed(2)],
    ["Crystals", details.crystals + (details.mounted_crystal ? " (+1 mounted)" : "")],
  ];
  return <dl className="ship-details" aria-label="Ship details">
    {facts.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
  </dl>;
}

export function MapOrders({ context, token, endSession, ready, status, send }: {
  token: RefObject<string>; endSession: (message: string) => void;
  context: MapOrdersContext; ready: boolean; status: string;
  send: (command: string, description: string) => boolean;
}) {
  const { selection: { ship, origin, location }, targets, targetId, setTarget, picking, setPicking, busy, atSource } = context;
  const [review, setReview] = useState<Review>();
  const picker = useRef<HTMLSelectElement>(null);
  const reviewTrigger = useRef<HTMLButtonElement>(null);
  const [browse, setBrowse] = useState(false);
  const [systems, setSystems] = useState<components["schemas"]["SystemChart"]["stars"]>();
  const [systemId, setSystemId] = useState("");
  const [system, setSystem] = useState<components["schemas"]["SystemMap"]>();
  const [readError, setReadError] = useState(false);
  const [retry, setRetry] = useState(0);
  const star = systems?.find(star => String(star.id) === systemId);
  const remote = star && [{id: systemId, label: star.name + " · Star " + star.id},
    ...(system && String(system.id) === systemId ? system.planets.flatMap(planet => planet.known ?
      [{id: systemId + "/" + planet.orbit, label: star.name + " / " + planet.known.name + " · Orbit " + planet.orbit}] : []) : [])];
  const offered = remote ?? targets;
  const target = offered.find(t => t.id === targetId);
  const haveSystems = systems !== undefined;
  useEffect(() => {
    if (!browse || (!systemId && haveSystems)) return;
    const controller = new AbortController();
    async function read() {
      setReadError(false);
      try {
        const result = await fetch("/api/v1/me/systems" + (systemId ? "/" + systemId : ""), {
          signal: controller.signal, cache: "no-store", credentials: "omit", redirect: "error",
          referrerPolicy: "no-referrer", headers: { Authorization: "Bearer " + token.current },
        });
        if (controller.signal.aborted) return;
        if (result.status === 401) { endSession("Session expired or revoked. Sign in again."); return; }
        if (!result.ok) throw new Error();
        const data: unknown = await result.json();
        if (controller.signal.aborted) return;
        if (systemId) {
          if (!isSystemMap(data) || String(data.id) !== systemId) throw new Error();
          setSystem(data);
        } else {
          if (!isSystemChart(data) || new Set(data.stars.map(star => star.id)).size !== data.stars.length) throw new Error();
          setSystems(data.stars);
        }
      } catch {
        if (!controller.signal.aborted) setReadError(true);
      }
    }
    void read();
    return () => controller.abort();
  }, [browse, haveSystems, systemId, retry, token, endSession]);
  const navigation = ship.navigation;
  const probe = navigation?.probe;
  const mayReview = ready && !!navigation && !picking && !busy;
  const mayUse = {
    destination: mayReview && !!target,
    start: mayReview && !!target && navigation?.speed === 0 && (!probe || probe.mode === "off"),
    scout: mayReview && atSource && probe?.can_scout === true,
    survey: mayReview && atSource && probe?.can_survey === true,
    off: mayReview && atSource && !!probe && probe.mode !== "off",
  };
  const label = shipLabel(ship);
  const mode = review === "scout" || review === "survey" || review === "off" ? review : undefined;
  const action = mode ? actions[mode] : review === "start" ? "Start at speed 1" : "Set destination";
  useEffect(() => { if (mode) reviewTrigger.current?.focus(); }, [mode]);
  function finishReview() {
    setReview(undefined);
    if (mode) document.getElementById("map-orders-title")?.focus();
    else picker.current?.focus();
  }
  return <section className="panel map-orders" aria-labelledby="map-orders-title">
    <h2 id="map-orders-title" tabIndex={-1}>Ship navigation</h2>
    <p><strong>{label}</strong> · {location}{navigation && (!ship.details || !atSource) && <> · Last seen speed {navigation.speed}</>}</p>
    {atSource && ship.details && <ShipDetails details={ship.details} />}
    <button type="button" className="secondary" onClick={context.clear}>Deselect ship</button>
    {!navigation ? <p>{origin.startsWith("surface:") && location === "In orbit" ? "Open the system map to issue navigation orders." : "This ship is unavailable for map orders."}</p> : <>
      <button type="button" disabled={picking || !!review} aria-expanded={browse} onClick={() => {
        setBrowse(!browse);
        if (browse && systemId) { setSystemId(""); setSystem(undefined); setTarget(""); setReadError(false); }
      }}>{browse ? "Use current map destinations" : "Browse explored systems"}</button>
      {browse && <label>Destination system<select value={systemId} disabled={!systems || !!review} onChange={event => {
        setSystemId(event.target.value); setSystem(undefined); setTarget(""); setReview(undefined); setReadError(false);
      }}>
        <option value="">Current map</option>
        {systems?.map(star => <option key={star.id} value={star.id}>{star.name} · Star {star.id}</option>)}
      </select></label>}
      {browse && readError && <p role="alert">Could not load destinations. <button type="button" onClick={() => setRetry(n => n + 1)}>Retry</button></p>}
      {browse && !readError && (!systems || (systemId && String(system?.id) !== systemId)) && <p role="status">Loading destinations…</p>}
      <label>Map destination<select ref={picker} id="ship-map-destination" value={target?.id ?? ""} onChange={event => {
        setTarget(event.target.value); setReview(undefined);
      }}><option value="">Choose a destination</option>
        {offered.map(t => <option key={t.id} value={t.id}>{t.label}</option>)}
      </select></label>
      {targets.length > 0 && <button type="button" aria-pressed={picking} onClick={() => {
        setReview(undefined); setPicking(!picking);
        if (!picking && systemId) { setSystemId(""); setSystem(undefined); setTarget(""); setReadError(false); }
        if (!picking) document.querySelector<HTMLButtonElement>(".map-star, .solar-planet[data-explored=true]")?.focus();
      }}>{picking ? "Cancel map pick" : "Pick destination on map"}</button>}
      {picking && <p role="status">Select an explored marker to choose it as the destination.</p>}
      <p className="note">Pick a marker on the current map or browse explored systems.</p>
      {probe && (atSource ? <div role="group" aria-label="Probe automation">
        <p>Last seen automation: {modes[probe.mode]}{probe.mode !== "off" && navigation.speed === 0 && " (paused at speed 0)"}</p>
        {probe.fuel_state === "returning" && <p>Returning for fuel{probe.refuel_at ? " to " + probe.refuel_at : ""}.</p>}
        {probe.fuel_state === "waiting" && <p>Waiting for manual refueling{probe.refuel_at ? " at " + probe.refuel_at : ""}. Check owned fuel stock and stellar AP. Loading fuel costs 1 stellar AP. If loading is deferred after landing, retry after the next persisted turn. Launch manually and reissue the exploration order.</p>}
        {probe.fuel_state === "stranded" && <p>Paused. No reachable refueling stop has been confirmed. The probe checks again on later turns.</p>}
        {!probe.can_survey && origin === "space" && <p className="note">Survey requires a probe already in the system.</p>}
        {(Object.keys(actions) as Mode[]).map(next => <button type="button" key={next}
          disabled={!mayUse[next] || !!review} onClick={() => setReview(next)}>{actions[next]}</button>)}
      </div> : <p className="note">Return to the selected probe’s map to check or change its automation.</p>)}
      {!ready && <p role="status">{status}</p>}
      {review && (mode || target) ? <>
        <p><strong>Review order</strong> · {action} for {label}{!mode && <> {review === "start" ? "toward" : "→"} {target?.label}</>}.</p>
        <p>{mode === "off" ? "Clears the automatic destination. Current speed is preserved." :
          mode ? "Starts a stopped probe at speed 1. A moving probe keeps its speed. This order does not launch the probe." :
          review === "start" ? "The ship must be stopped and already ordered to this destination." :
          "Current speed is preserved. A stopped ship needs a separate start order."}</p>
        {!mode && review === "destination" && probe?.mode !== undefined && probe.mode !== "off" &&
          <p>This manual destination turns off probe automation.</p>}
        <button type="button" disabled={!mayUse[review]} ref={reviewTrigger}
          onClick={event => {
            if (event.detail > 1 || !mayUse[review]) return;
            const order = mode ? "explore " + mode : review + " " + target?.id;
            const description = mode ? action + " · " + label : action + " · " + label + " → " + target?.label;
            if (send("order #" + ship.number + " map " + origin + " " + order + " " + navigation.key,
                description)) finishReview();
          }}>{mode === "off" ? "Confirm stop automation" : "Confirm " + review}</button>
        <button type="button" className="secondary" onClick={finishReview}>Cancel review</button>
      </> : <>
        <button type="button" disabled={!mayUse.destination} onClick={() => setReview("destination")}>Review destination</button>
        {navigation.speed === 0 && (!probe || probe.mode === "off") &&
          <button type="button" disabled={!mayUse.start} onClick={() => setReview("start")}>Review start at speed 1</button>}
      </>}
    </>}
  </section>;
}
