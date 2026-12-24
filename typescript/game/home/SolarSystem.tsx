import type { FleetSelection } from "./MapOrders";
import { Fragment, useState } from "react";
import { orbitName } from "./orbit-targets";
import { shipLabel } from "./ship-label";
import { PlanetIcon, orbitType, typeLabel } from "./PlanetIcon";
import type { components } from "../../shared/contract";

type System = components["schemas"]["SystemMap"];
type Point = { x: number; y: number };

// All layout distances use the same square viewBox as the rings and star.
function onRing(radius: number, angle: number): Point {
  return { x: radius * Math.cos(angle), y: radius * Math.sin(angle) };
}

function orbitLayout(planets: System["planets"]) {
  const points = planets.map(planet => {
    const { orbit, known } = planet;
    const radius = 24 + 82 * orbit / (planets.length + 0.5);
    const hasBearing = !!known && (known.x !== 0 || known.y !== 0);
    // No bearing is available for an unknown planet or a zero-length vector.
    const angle = hasBearing ? Math.atan2(-known.y, known.x) : orbit * 2.39996;
    const anchor = onRing(radius, angle);
    return { orbit, known, name: orbitName(planet), kind: orbitType(planet), radius, angle, hasBearing, anchor, marker: anchor };
  });

  // Give measured bearings priority. For conjunctions, displace the numbered
  // control along its own ring and keep a dot at the actual bearing.
  const placed: Point[] = [];
  for (const p of [...points].sort((a, b) => Number(b.hasBearing) - Number(a.hasBearing))) {
    for (let step = 1; step <= 60; step++) {
      if (placed.every(q => Math.hypot(p.marker.x - q.x, p.marker.y - q.y) >= 28)) break;
      const offset = Math.ceil(step / 2) * Math.PI / 30;
      p.marker = onRing(p.radius, p.angle + (step % 2 ? offset : -offset));
    }
    placed.push(p.marker);
  }
  return points;
}

function SystemHazards({ system }: { system: System }) {
  const stage = system.nova_stage;
  const nova = stage !== undefined && stage > 0;
  const planets = system.planets.filter(p => p.known?.toxic_sector_risk || p.known?.civilian_support_risk);
  return <div aria-live="polite" aria-atomic="true">
    {nova || planets.length ? <section className="system-hazards" aria-labelledby="hazard-title">
      <h3 id="hazard-title">Active hazards</h3>
      {nova && <>
        <p><strong>Nova in progress · Stage {stage}</strong></p>
        <p>Ships in this system can take damage.{stage !== 15 && " Hold off on unloading civilians while the nova is active."}</p>
        <p>{stage === 13 ? "The next full update advances to stage 14, which clears civilians, troops and control from occupied sectors."
          : stage === 14 ? "The stage 14 update already cleared civilians, troops and control from occupied sectors. The next full update advances to stage 15 and can halve the civilian population in each occupied sector."
          : stage === 15 ? "The next full update ends the nova before planets are processed."
          : "Full updates during the nova can halve each occupied sector’s civilian population. Stage 14 clears civilians, troops and sector control."}</p>
      </>}
      {planets.length > 0 && <ul>{planets.map(({ orbit, known }) => <li key={orbit}>
        <strong>{known?.name || "Orbit " + orbit}</strong>
        {known?.toxic_sector_risk && <p>Toxicity is above the damage threshold. A full update can wipe out civilians and troops in a randomly chosen sector.</p>}
        {known?.civilian_support_risk && <p>Some of your civilians exceed their sector’s current population support. Starvation can reduce their numbers on a full update.</p>}
      </li>)}</ul>}
    </section> : null}
    {!nova && <p className="nova-status">{stage === 0 ? "No active nova reported." : "Hazard data unavailable. Current nova status is unknown."}</p>}
  </div>;
}

export function SolarSystem({ system, select, fleet }: { system: System; fleet: FleetSelection; select: (orbit: number) => void }) {
  const { planets } = system;
  const [orbit, setOrbit] = useState(planets.find(p => p.known)?.orbit ?? 1);
  const selected = planets.find(p => p.orbit === orbit);
  const known = selected?.known;
  const kind = selected ? orbitType(selected) : "unknown";
  const points = orbitLayout(planets);
  function choose(ship: NonNullable<NonNullable<System["planets"][number]["known"]>["orbiting"]>[number], orbit: number) {
    setOrbit(orbit);
    fleet.onSelect({ ship, origin: system.id + "/" + orbit, location: system.name + " · Orbit " + orbit });
  }

  return <section className="panel solar-system" aria-labelledby="solar-title">
    <div className="chart-heading"><h2 id="solar-title">{system.name}</h2>
      <span>{planets.length} {planets.length === 1 ? "orbit" : "orbits"}</span></div>
    <SystemHazards system={system} />
    <div className="solar-layout">
      <figure className="solar-figure">
        <div className="solar-plot" role="group" aria-label="Planet orbits" aria-describedby="solar-caption">
          <svg className="solar-rings" viewBox="-120 -120 240 240" role="img" aria-label={`Central star ${system.name}`}>
            <path className="solar-axes" d="M-111 0H111 M0 -111V111"/>
            {points.map(p => <circle key={p.orbit} className="solar-ring" r={p.radius} data-selected={p.orbit === orbit}/>)}
            {points.filter(p => p.hasBearing && p.anchor !== p.marker).map(p =>
              <g className="solar-bearing" key={p.orbit}>
                <line x1={p.anchor.x} y1={p.anchor.y} x2={p.marker.x} y2={p.marker.y}/>
                <circle cx={p.anchor.x} cy={p.anchor.y} r="1.8"/>
              </g>)}
            <g className="solar-star">
              <path d="M0 -10 L2 -3 L8 -7 L4 -1 L11 0 L3 2 L6 7 L1 4 L0 11 L-2 3 L-7 6 L-4 1 L-11 0 L-3 -2 L-6 -7 L-1 -4Z"/>
              <circle r="3.4"/>
            </g>
          </svg>
          {points.map(p => {
            const pick = p.name !== undefined ? fleet.pickTarget : undefined;
            const label = pick ? `Choose ${p.name} as destination, orbit ${p.orbit} (${p.known ? "explored" : "unexplored"})` : p.known ? `Survey ${p.name}, ${typeLabel(p.kind)}, orbit ${p.orbit} (explored)`
              : `Inspect ${p.name === undefined ? "" : p.name + ", "}orbit ${p.orbit}, ${typeLabel(p.kind)}, unexplored`;
            const ships = p.known?.orbiting ?? [];
            return <Fragment key={p.orbit}><button type="button" className="solar-planet"
              style={{ left: (50 + p.marker.x / 2.4) + "%", top: (50 + p.marker.y / 2.4) + "%" }}
              data-destination={p.name !== undefined} data-explored={!!p.known} data-selected={p.orbit === orbit} aria-controls={p.known ? undefined : "orbit-detail"}
              aria-label={label} title={label} onFocus={() => setOrbit(p.orbit)}
              onClick={() => {
                if (pick) pick(system.id + "/" + p.orbit);
                else if (p.known) select(p.orbit);
                else setOrbit(p.orbit);
              }}>
              <PlanetIcon kind={p.kind}/><span className="planet-number">{p.orbit}</span>
            </button>
            {ships.length > 0 && <button type="button" className="orbit-fleet-badge"
              style={{ left: (50 + p.marker.x / 2.4) + "%", top: (50 + p.marker.y / 2.4) + "%" }}
              aria-label={ships.length === 1 ? "Select " + shipLabel(ships[0]) : "Choose among " + ships.length + " ships in orbit " + p.orbit}
              aria-pressed={ships.some(sh => sh.number === fleet.selected?.ship.number)}
              onClick={() => {
                if (ships.length === 1) choose(ships[0], p.orbit);
                else document.getElementById("orbital-ship-" + ships[0].number)?.focus();
              }}>▴{ships.length}</button>}
            </Fragment>;
          })}
        </div>
        <figcaption id="solar-caption">Orbits not to scale. {fleet.pickTarget ? "Pick a destination planet for ship #" + fleet.selected?.ship.number + "." : "Select an explored planet to open Survey."} Dashed markers show unexplored orbits at schematic positions.</figcaption>
      </figure>
      <div id="orbit-detail" className="orbit-detail">
        {selected ? <div aria-live="polite" aria-atomic="true">
          <p className="orbit-number">Orbit {orbit}{!known && selected.name !== undefined && " · Unexplored"}</p>
          <h3>{orbitName(selected) ?? "Unexplored"}</h3>
          <p className="orbit-type"><PlanetIcon kind={kind}/>{typeLabel(kind)}</p>
          {known && <dl className="coordinates" aria-label="Planet position relative to star">
            <div><dt>X</dt><dd>{known.x.toFixed(1)}</dd></div><div><dt>Y</dt><dd>{known.y.toFixed(1)}</dd></div>
          </dl>}
        </div>
          : <p>No planets orbit this star.</p>}
      </div>
    </div>
    {!!system.star_orbit?.length && <><h3>Ships in star orbit</h3><ul className="fleet" aria-label="Ships in star orbit">
      {system.star_orbit.map(ship => <li key={ship.number}><button type="button"
        aria-pressed={fleet.selected?.ship.number === ship.number}
        onClick={() => fleet.onSelect({ship, origin: String(system.id), location: system.name + " · Star orbit"})}>
        {shipLabel(ship)}
      </button></li>)}
    </ul></>}
    {planets.some(p => p.known?.orbiting?.length) && <><h3>Ships in orbit</h3><ul className="fleet" aria-label="Ships in orbit">
      {planets.flatMap(p => p.known?.orbiting?.map(sh => <li key={sh.number}>
        <button id={"orbital-ship-" + sh.number} type="button" aria-pressed={fleet.selected?.ship.number === sh.number} onClick={() => choose(sh, p.orbit)}>{shipLabel(sh)}</button><span>{p.known?.name} · Orbit {p.orbit}</span>
      </li>) ?? [])}
    </ul></>}
  </section>;
}
