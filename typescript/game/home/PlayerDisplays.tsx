import { shipLabel } from "./ship-label";
import { useState } from "react";
import type { components } from "../../shared/contract";

type Chart = components["schemas"]["SystemChart"];
type Profile = components["schemas"]["RaceProfile"];

// Both layers share a 2:1 field and the same world-to-screen scale.
function positions(stars: { x: number; y: number }[]) {
  if (!stars.length) return [];
  let left = stars[0].x, right = left, bottom = stars[0].y, top = bottom;
  for (const {x, y} of stars) {
    left = Math.min(left, x); right = Math.max(right, x);
    bottom = Math.min(bottom, y); top = Math.max(top, y);
  }
  const extent = Math.max((right - left) / 160, (top - bottom) / 76) || 1;
  return stars.map(s => ({
    left: (50 + (s.x - (left + right) / 2) / extent / 2) + "%",
    top: (50 - (s.y - (bottom + top) / 2) / extent) + "%",
  }));
}

export function UniverseMap({ chart, open }: { chart: Chart; open: (id: number) => void }) {
  const [selected, setSelected] = useState(0);
  const { stars, unexplored = [], interstellar = [] } = chart;
  const star = stars[selected];
  const points = positions([...stars, ...unexplored, ...interstellar]);
  return <section className="panel universe-map" aria-labelledby="chart-title">
    <h2 id="chart-title">{stars.length ? "Star chart" : "No explored systems"}</h2>
    <p className="chart-legend">
      <span><i className="explored-key" aria-hidden="true" />{stars.length} explored</span>
      {chart.unexplored && <span><i className="unexplored-dot" aria-hidden="true" />{unexplored.length} unexplored</span>}
      {interstellar.length > 0 && <span><i className="space-ship" aria-hidden="true" />{interstellar.length} interstellar</span>}
    </p>
    {points.length > 0 && <div className="star-field" role="group" aria-label="Star positions">
      <span className="axis axis-y" aria-hidden="true">+Y ↑</span><span className="axis axis-x" aria-hidden="true">+X →</span>
      {points.slice(stars.length, stars.length + unexplored.length).map((point, i) =>
        <span key={i} className="unexplored-dot" aria-hidden="true" style={point} />)}
      {interstellar.map((ship, i) => <span key={ship.number} className="space-marker" aria-hidden="true" style={points[stars.length + unexplored.length + i]}><i className="space-ship" /><small>#{ship.number}</small></span>)}
      {stars.map((s, i) => <button key={s.id} type="button" className="map-star" style={points[i]}
        aria-label={`Open ${s.name} at ${s.x}, ${s.y}`} data-selected={i === selected}
        onFocus={() => setSelected(i)} onClick={() => open(s.id)} title={`Open ${s.name} system`}><span /></button>)}
      {star && <div className={"map-label" + (parseFloat(points[selected].left) > 50 ? " align-left" : "")} style={points[selected]} aria-hidden="true"><b>{star.name}</b></div>}
    </div>}
    {star ? <div className="chart-controls"><label>Selected system<select value={selected} onChange={e => setSelected(Number(e.target.value))}>
      {stars.map((s, i) => <option key={s.id} value={i}>{s.name} ({s.x}, {s.y})</option>)}
    </select></label>
      <button onClick={() => open(star.id)}>Open {star.name} system</button>
      <dl className="coordinates" aria-label="System coordinates"><div><dt>X</dt><dd>{star.x}</dd></div><div><dt>Y</dt><dd>{star.y}</dd></div></dl>
    </div> : <p>Explore a star to open its system.</p>}
    {interstellar.length > 0 && <><h3>Interstellar ships</h3><ul className="fleet" aria-label="Interstellar ships">
      {interstellar.map(sh => <li key={sh.number}><strong>{shipLabel(sh)}</strong><span>X {sh.x} · Y {sh.y}</span></li>)}
    </ul></>}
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
