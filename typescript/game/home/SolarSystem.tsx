import { useState } from "react";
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
    return { orbit, known, kind: orbitType(planet), radius, angle, hasBearing, anchor, marker: anchor };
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

export function SolarSystem({ system, select }: { system: System; select: (orbit: number) => void }) {
  const { planets } = system;
  const [orbit, setOrbit] = useState(planets.find(p => p.known)?.orbit ?? 1);
  const selected = planets.find(p => p.orbit === orbit);
  const known = selected?.known;
  const kind = selected ? orbitType(selected) : "unknown";
  const points = orbitLayout(planets);

  return <section className="panel solar-system" aria-labelledby="solar-title">
    <div className="chart-heading"><h2 id="solar-title">{system.name}</h2>
      <span>{planets.length} {planets.length === 1 ? "orbit" : "orbits"}</span></div>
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
            const label = p.known ? `Survey ${p.known.name}, ${typeLabel(p.kind)}, orbit ${p.orbit} (explored)`
              : `Inspect orbit ${p.orbit}, ${typeLabel(p.kind)}, unexplored`;
            return <button type="button" key={p.orbit} className="solar-planet"
              style={{ left: (50 + p.marker.x / 2.4) + "%", top: (50 + p.marker.y / 2.4) + "%" }}
              data-explored={!!p.known} data-selected={p.orbit === orbit} aria-controls={p.known ? undefined : "orbit-detail"}
              aria-label={label} title={label} onFocus={() => setOrbit(p.orbit)}
              onClick={() => p.known ? select(p.orbit) : setOrbit(p.orbit)}>
              {!!p.known?.orbiting?.length && <small className="orbit-fleet-badge" aria-hidden="true">▴{p.known.orbiting.length}</small>}
              <PlanetIcon kind={p.kind}/><span className="planet-number">{p.orbit}</span>
            </button>;
          })}
        </div>
        <figcaption id="solar-caption">Orbits not to scale. Select an explored planet to open Survey. Dashed markers show unexplored orbits at schematic positions.</figcaption>
      </figure>
      <div id="orbit-detail" className="orbit-detail">
        {selected ? <div aria-live="polite" aria-atomic="true">
          <p className="orbit-number">Orbit {orbit}</p>
          <h3>{known?.name ?? "Unexplored"}</h3>
          <p className="orbit-type"><PlanetIcon kind={kind}/>{typeLabel(kind)}</p>
          {known && <dl className="coordinates" aria-label="Planet position relative to star">
            <div><dt>X</dt><dd>{known.x.toFixed(1)}</dd></div><div><dt>Y</dt><dd>{known.y.toFixed(1)}</dd></div>
          </dl>}
        </div>
          : <p>No planets orbit this star.</p>}
      </div>
    </div>
    {planets.some(p => p.known?.orbiting?.length) && <><h3>Ships in orbit</h3><ul className="fleet" aria-label="Ships in orbit">
      {planets.flatMap(p => p.known?.orbiting?.map(sh => <li key={sh.number}>
        <strong>{shipLabel(sh)}</strong><span>{p.known?.name} · Orbit {p.orbit}</span>
      </li>) ?? [])}
    </ul></>}
  </section>;
}
