import { useEffect, useRef, useState } from "react";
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

export function MapOrders({ context, ready, status, send }: {
  context: MapOrdersContext; ready: boolean; status: string;
  send: (command: string, description: string) => boolean;
}) {
  const { selection: { ship, origin, location }, targets, targetId, setTarget, picking, setPicking, busy, atSource } = context;
  const [review, setReview] = useState<Review>();
  const picker = useRef<HTMLSelectElement>(null);
  const reviewTrigger = useRef<HTMLButtonElement>(null);
  const target = targets.find(t => t.id === targetId);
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
      <label>Map destination<select ref={picker} id="ship-map-destination" value={target?.id ?? ""} onChange={event => {
        setTarget(event.target.value); setReview(undefined);
      }}><option value="">Choose a destination</option>
        {targets.map(t => <option key={t.id} value={t.id}>{t.label}</option>)}
      </select></label>
      {targets.length > 0 && <button type="button" aria-pressed={picking} onClick={() => {
        setReview(undefined); setPicking(!picking);
        if (!picking) document.querySelector<HTMLButtonElement>(".map-star, .solar-planet[data-explored=true]")?.focus();
      }}>{picking ? "Cancel map pick" : "Pick destination on map"}</button>}
      {picking && <p role="status">Select an explored marker to choose it as the destination.</p>}
      <p className="note">Choose a star in Universe or open its system to choose an explored planet.</p>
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
