import { useState } from "react";
import type { components } from "../../shared/contract";

type Chart = components["schemas"]["SystemChart"];
type Profile = components["schemas"]["RaceProfile"];

// Fit only explored positions, preserving equal distances on both axes.
// A single system (or several coincident systems) stays at the center.
function positions(stars: Chart["stars"]) {
  const xs = stars.map(star => star.x), ys = stars.map(star => star.y);
  const left = Math.min(...xs), right = Math.max(...xs), bottom = Math.min(...ys), top = Math.max(...ys);
  const scale = Math.min(160 / (right - left || 1), 76 / (top - bottom || 1));
  return stars.map(s => ({
    left: (50 + (s.x - (left + right) / 2) * scale / 2) + "%",
    top: (50 - (s.y - (bottom + top) / 2) * scale) + "%",
  }));
}

export function UniverseMap({ chart, open }: { chart: Chart; open: (id: number) => void }) {
  const [selected, setSelected] = useState(0);
  const { stars } = chart;
  if (!stars.length) return <section className="panel"><h2>No explored systems</h2>
    <p>Systems appear here when your race explores them.</p></section>;
  const star = stars[selected];
  const points = positions(stars);
  return <section className="panel universe-map" aria-labelledby="chart-title">
    <div className="chart-heading"><h2 id="chart-title">Explored systems</h2><span>{stars.length} {stars.length === 1 ? "system" : "systems"}</span></div>
    <div className={stars.length === 1 ? "star-field single-system" : "star-field"} role="group" aria-label="Explored star positions">
      <span className="axis axis-y" aria-hidden="true">+Y ↑</span><span className="axis axis-x" aria-hidden="true">+X →</span>
      {stars.map((s, i) => <button key={i} type="button" className="map-star" style={points[i]}
        tabIndex={-1} aria-label={`Open ${s.name} at ${s.x}, ${s.y}`} data-selected={i === selected}
        onClick={() => open(s.id)} title={`Open ${s.name} system`}><span /></button>)}
      <div className={"map-label" + (parseFloat(points[selected].left) > 50 ? " align-left" : "")} style={points[selected]} aria-hidden="true"><b>{star.name}</b></div>
    </div>
    <div className="chart-controls"><label>Selected system<select value={selected} onChange={e => setSelected(Number(e.target.value))}>
      {stars.map((s, i) => <option key={i} value={i}>{s.name} ({s.x}, {s.y})</option>)}
    </select></label>
      <button onClick={() => open(star.id)}>Open {star.name} system</button>
      <dl className="coordinates" aria-label="System coordinates"><div><dt>X</dt><dd>{star.x}</dd></div><div><dt>Y</dt><dd>{star.y}</dd></div></dl>
    </div>
  </section>;
}

export function SolarSystem({ system, select }: { system: components["schemas"]["SystemMap"]; select: (orbit: number) => void }) {
  return <section className="panel solar-system"><div className="chart-heading"><h2>{system.name}</h2><span>{system.planets.length} orbits</span></div>
    {system.planets.length ? <ol className="orbits">{system.planets.map(({ orbit, known }) =>
      <li key={orbit}><span className="orbit-number">Orbit {orbit}</span>
        {known ? <><div><button className="planet-link" aria-label={`Survey ${known.name}, orbit ${orbit}`} onClick={() => select(orbit)}>{known.name}</button>
          <small>{known.type}</small></div><span>X {known.x.toFixed(1)} · Y {known.y.toFixed(1)}</span></> : <span>Unexplored</span>}
      </li>)}</ol> : <p>No planets orbit this star.</p>}
  </section>;
}

// A mirrored, two-tone insignia derived solely from the public-facing player
// number. It stays recognizable when a race's name or statistics change.
function RaceEmblem({ profile }: { profile: Profile }) {
  let seed = profile.player;
  const cells = [];
  for (let row = 0; row < 5; row++) {
    for (let col = 0; col < 3; col++) {
      seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
      if (seed & 0x80000000) {
        for (const x of col === 2 ? [2] : [col, 4 - col]) {
          cells.push(<rect key={row * 5 + x} x={22 + x * 11} y={21 + row * 11} width="10" height="10" rx="2" />);
        }
      }
    }
  }
  return <svg viewBox="0 0 98 104" className="race-emblem" role="img" aria-label={profile.name + " race emblem"}>
    <path d="M49 3 94 23V61Q94 82 49 101Q4 82 4 61V23Z" fill="#15201f" stroke="currentColor" strokeWidth="2"/>
    <path d="M49 10 88 27V60Q88 77 49 94Q10 77 10 60V27Z" fill="none" stroke="currentColor" opacity=".4"/>
    <g fill={`hsl(${profile.player * 137.5 % 360} 65% 75%)`}>{cells}</g>
  </svg>;
}

export function RaceProfile({ profile }: { profile: Profile }) {
  return <section className="panel profile-panel" aria-labelledby="profile-name">
    <div className="profile-identity"><RaceEmblem profile={profile} /><div><small>Race {profile.player}</small>
      <h2 id="profile-name">{profile.name}</h2></div></div>
    <div className="profile-stats">
      <section><h3>Standing</h3><dl>
        <div><dt>Technology level</dt><dd>{profile.tech}</dd></div>
        <div><dt>Morale</dt><dd>{profile.morale}</dd></div>
        <div><dt>Controlled planets</dt><dd>{profile.controlled_planets}</dd></div>
      </dl></section>
      <section><h3>Species attributes</h3><dl>
        <div><dt>Fighting ability</dt><dd>{profile.fighters}</dd></div>
        <div><dt>Metabolism</dt><dd>{profile.metabolism}</dd></div>
        <div><dt>Individual mass</dt><dd>{profile.mass}</dd></div>
      </dl></section>
    </div>
  </section>;
}
