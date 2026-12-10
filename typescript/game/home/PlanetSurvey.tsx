import type { components } from "../../shared/contract";
import { isPlanetSurvey } from "../../shared/validators.js";

type Survey = components["schemas"]["PlanetSurvey"];

type Terrain = components["schemas"]["SurveySector"]["terrain"];
type Tile = Terrain | "unlisted";

const tileKey = {
  sea: ["≈", "Sea"], land: ["■", "Land"], mountain: ["▲", "Mountain"],
  gas: ["○", "Gas"], ice: ["✳", "Ice"], forest: ["♣", "Forest"],
  desert: ["∴", "Desert"], plated: ["▦", "Plated"], wasted: ["×", "Wasted"],
  unknown: ["?", "Controlled · terrain unknown"], unlisted: ["–", "Unknown"],
} satisfies Record<Tile, [string, string]>;

function SurfaceTile({ kind }: { kind: Tile }) {
  return <span className={`surface-tile tile-${kind}`} aria-hidden="true">{tileKey[kind][0]}</span>;
}

export function surveyForOrbit(data: unknown, orbit: number): data is Survey {
  if (!isPlanetSurvey(data) || data.orbit !== orbit) return false;
  const cells = new Set<number>();
  for (const { x, y } of data.sectors) {
    const key = y * data.width + x;
    if (x >= data.width || y >= data.height || cells.has(key)) return false;
    cells.add(key);
  }
  return true;
}

export function PlanetSurvey({ survey }: { survey: Survey }) {
  const { width, height, sectors, holdings } = survey;
  const surface = Array.from({ length: height }, () => Array<Tile>(width).fill("unlisted"));
  for (const { x, y, terrain } of sectors) surface[y][x] = terrain;
  const legend: Tile[] = [...new Set(sectors.map(s => s.terrain))].sort();
  legend.push("unlisted");

  return <>
    <header className="survey-header"><p>{survey.star} · Orbit {survey.orbit}</p><h2>Planet {survey.planet}</h2></header>
    <div className="system-columns">
      <section className="panel survey-surface">
        <h2>Known surface</h2>
        <p>{width} × {height} sectors · {sectors.length} controlled</p>
        <p id="surface-guide" className="surface-guide">X runs across, Y runs down. Unlisted coordinates are unknown.</p>
        <div className="surface-scroll" role="region" aria-label="Surface map" aria-describedby="surface-guide" tabIndex={0}>
          <div className="surface-chart" aria-hidden="true">
            <div className="surface-row"><span/>{surface[0].map((_, x) => <span key={x}>{x}</span>)}</div>
            {surface.map((row, y) => <div className="surface-row" key={y}>
              <span>{y}</span>{row.map((kind, x) => <SurfaceTile key={x} kind={kind}/>)}
            </div>)}
          </div>
        </div>
        <ul className="surface-key" aria-label="Surface legend">{legend.map(kind =>
          <li key={kind}><SurfaceTile kind={kind}/>{tileKey[kind][1]}</li>)}</ul>
        {sectors.length ? <details>
          <summary>Show controlled sector list</summary>
          <table>
            <caption>Controlled sectors</caption>
            <thead><tr><th scope="col">X</th><th scope="col">Y</th><th scope="col">Surface</th></tr></thead>
            <tbody>{sectors.map(s => <tr key={s.y * width + s.x}><td>{s.x}</td><td>{s.y}</td><td>{s.terrain}</td></tr>)}</tbody>
          </table>
        </details> : <p>No controlled sectors on this planet.</p>}
      </section>
      <section className="panel"><h2>Planetary holdings</h2>
        <dl className="survey-holdings">
          <dt>Population</dt><dd>{holdings.population.toLocaleString()}</dd>
          <dt>Troops</dt><dd>{holdings.troops.toLocaleString()}</dd>
          <dt>Resources</dt><dd>{holdings.resources.toLocaleString()}</dd>
        </dl>
      </section>
    </div>
  </>;
}
