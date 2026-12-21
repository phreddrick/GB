import { useRef, useState, type KeyboardEvent } from "react";
import type { components } from "../../shared/contract";
import { shipLabel } from "./ship-label";
import type { FleetSelection } from "./MapOrders";
import { isSurfaceMap } from "../../shared/validators.js";

type Survey = components["schemas"]["SurfaceMap"];
type Terrain = components["schemas"]["SurfaceCell"]["terrain"];

const tileKey = {
  sea: ["≈", "Sea"], land: ["■", "Land"], mountain: ["▲", "Mountain"],
  gas: ["○", "Gas"], ice: ["✳", "Ice"], forest: ["♣", "Forest"],
  desert: ["∴", "Desert"], plated: ["▦", "Plated"], wasted: ["×", "Wasted"],
  unknown: ["?", "Unknown terrain"],
} satisfies Record<Terrain, [string, string]>;

export function surveyForOrbit(data: unknown, orbit: number, system?: number): data is Survey {
  if (!isSurfaceMap(data) || data.orbit !== orbit || (system !== undefined && data.system !== system)) return false;
  const { width, height, sectors, ships, orbiting = [] } = data;
  if (sectors.length !== width * height) return false;
  const inBounds = (p: { x: number; y: number }) => p.x < width && p.y < height;
  return sectors.every(inBounds) && new Set(sectors.map(p => p.y * width + p.x)).size === sectors.length &&
    ships.every(inBounds) && new Set([...ships, ...orbiting].map(s => s.number)).size === ships.length + orbiting.length;
}

function Tile({ kind, controlled = false, count = 0, index, selected }: { kind: Terrain; controlled?: boolean; count?: number; index?: number; selected?: boolean }) {
  return <span aria-hidden="true" data-cell={index} data-selected={selected || undefined} className={`surface-tile tile-${kind}${controlled ? " tile-controlled" : ""}`}>
    {tileKey[kind][0]}{count > 0 && <small className="ship-count">{count}</small>}
  </span>;
}

export function surfaceFleetOrigin(survey: Survey) {
  return "surface:" + survey.system + "/" + survey.orbit;
}

export function PlanetSurvey({ survey, fleet, onBuild }: { survey: Survey; fleet: FleetSelection; onBuild: (x: number, y: number) => void }) {
  const { width, height, sectors, holdings, ships } = survey;
  const [filter, setFilter] = useState(sectors.some(c => c.controlled) ? "controlled" : "all");
  const [selected, setSelected] = useState<number>();
  const map = useRef<HTMLDivElement>(null);
  const cells = [...sectors].sort((a, b) => a.y - b.y || a.x - b.x);
  const landed = new Map<number, Survey["ships"]>();
  for (const ship of ships) {
    const key = ship.y * width + ship.x;
    const group = landed.get(key);
    if (group) group.push(ship); else landed.set(key, [ship]);
  }
  const controlled = cells.filter(cell => cell.controlled).length;
  const legend = [...new Set(cells.map(c => c.terrain))].sort();
  const rows = Array.from({ length: height }, (_, y) => cells.slice(y * width, (y + 1) * width));
  const visible = cells.filter(c => filter === "all" || (filter === "controlled" ? c.controlled : landed.has(c.y * width + c.x)));

  const cell = selected === undefined ? undefined : cells[selected];
  function selectShip(ship: components["schemas"]["MapShip"], location: string) {
    const origin = surfaceFleetOrigin(survey);
    return <><button type="button" aria-pressed={fleet.selected?.origin === origin && fleet.selected.ship.number === ship.number}
      aria-label={"Select " + shipLabel(ship)} onClick={() => fleet.onSelect({ ship, origin, location })}>{shipLabel(ship)}</button>
      <span>{location}</span></>;
  }
  const shipNames = (key: number) => (landed.get(key) ?? []).map(shipLabel).join("; ");
  function move(event: KeyboardEvent<HTMLDivElement>) {
    const index = selected ?? 0;
    const x = index % width, y = Math.floor(index / width);
    const next = { ArrowRight: y * width + Math.min(width - 1, x + 1), ArrowLeft: y * width + Math.max(0, x - 1),
      ArrowDown: Math.min(height - 1, y + 1) * width + x, ArrowUp: Math.max(0, y - 1) * width + x }[event.key];
    if (next === undefined) return;
    event.preventDefault(); setSelected(next);
    map.current?.querySelector(`[data-cell="${next}"]`)?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }
  return <>
    <header className="survey-header"><p>{survey.star} · Orbit {survey.orbit}</p><h2>Planet {survey.planet}</h2></header>
    <div>
      <section className="panel survey-surface">
        <div className="survey-heading">
          <h2>Known surface</h2>
          <p>{width} × {height} sectors · {controlled} controlled · {ships.length} landed {ships.length === 1 ? "ship" : "ships"}</p>
        </div>
        <div className="surface-scroll" role="region" aria-label="Surface map" aria-describedby="surface-guide" tabIndex={0} ref={map}
          onKeyDown={move} onFocus={() => setSelected(previous => previous ?? 0)}
          onClick={e => {
            const tile = (e.target as Element).closest<HTMLElement>("[data-cell]");
            if (tile) setSelected(Number(tile.dataset.cell));
          }}>
          <div className="surface-chart" aria-hidden="true">
            <div className="surface-row"><span/>{rows[0].map(c => <span key={c.x}>{c.x}</span>)}</div>
            {rows.map((row, y) => <div className="surface-row" key={y}><span>{y}</span>
              {row.map(c => <Tile key={c.x} kind={c.terrain} controlled={c.controlled} index={y * width + c.x} selected={selected === y * width + c.x} count={landed.get(y * width + c.x)?.length} />)}
            </div>)}
          </div>
        </div>
        <p id="surface-guide" className="surface-guide">X runs across, Y runs down. Outlined sectors are yours. Number badges count your landed ships. Click a sector or use the arrow keys on the map to inspect it.</p>
        <div className="sector-inspector" aria-live="polite" aria-atomic="true">{cell && selected !== undefined &&
          <p><strong>Sector {cell.x}, {cell.y} · {tileKey[cell.terrain][1]}</strong><br/>
            {cell.controlled ? "Controlled by you" : "Outside your control"} · {shipNames(selected) || "No visible landed ships"}
            {cell.civilian_population !== undefined && <><br/><span>Civilians: {cell.civilian_population.toLocaleString()}</span></>}</p>}</div>
        {cell?.controlled && <button type="button" onClick={() => onBuild(cell.x, cell.y)}>Build ship</button>}
        <ul className="surface-key" aria-label="Surface legend">{legend.map(kind =>
          <li key={kind}><Tile kind={kind}/>{tileKey[kind][1]}</li>)}
          <li><Tile kind="land" controlled/>Your control</li><li><Tile kind="land" count={1}/>Landed ships</li>
        </ul>
        {!controlled && <p>No controlled sectors on this planet.</p>}
        <details>
          <summary>{controlled ? "Show controlled sector list" : "Inspect surface sectors"}</summary>
          <label>Show sectors<select value={filter} onChange={e => setFilter(e.target.value)}>
            <option value="all">All sectors</option><option value="controlled">Controlled sectors</option>
            <option value="ships">With landed ships</option>
          </select></label>
          {visible.length ? <table><caption>Surface sectors</caption>
            <thead><tr>{["X", "Y", "Terrain", "Your control", "Landed ships"].map(h => <th scope="col" key={h}>{h}</th>)}</tr></thead>
            <tbody>{visible.map(c => <tr key={c.y * width + c.x}><td>{c.x}</td><td>{c.y}</td><td>{tileKey[c.terrain][1]}</td>
              <td>{c.controlled ? "Yes" : "No"}</td><td>{shipNames(c.y * width + c.x) || "—"}</td></tr>)}</tbody>
          </table> : <p>No matching sectors.</p>}
        </details>
      </section>
      <section className="panel"><h2>Planetary ships</h2>
        {ships.length || survey.orbiting?.length ? <ul className="fleet" aria-label="Planetary ships">
          {ships.map(sh => <li key={sh.number}>{selectShip(sh, "Landed · Sector " + sh.x + ", " + sh.y)}</li>)}
          {survey.orbiting?.map(sh => <li key={sh.number}>{selectShip(sh, "In orbit")}</li>)}
        </ul> : <p>{survey.orbiting ? "No visible ships at this planet." : "No visible landed ships."}</p>}
      </section>
      <section className="panel"><h2>Planetary holdings</h2>
        <dl className="survey-holdings">
          <div><dt>Population</dt><dd>{holdings.population.toLocaleString()}</dd></div>
          <div><dt>Troops</dt><dd>{holdings.troops.toLocaleString()}</dd></div>
          <div><dt>Resources</dt><dd>{holdings.resources.toLocaleString()}</dd></div>
        </dl>
      </section>
    </div>
  </>;
}
