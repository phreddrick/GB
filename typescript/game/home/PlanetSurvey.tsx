import type { components } from "../../shared/contract";
import { isPlanetSurvey } from "../../shared/validators.js";

type Survey = components["schemas"]["PlanetSurvey"];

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
  const surface = Array.from({ length: height }, () => Array<string>(width).fill("·"));
  for (const { x, y } of sectors) surface[y][x] = "◆";

  return <>
    <header className="survey-header"><p>{survey.star} · Orbit {survey.orbit}</p><h2>Planet {survey.planet}</h2></header>
    <div className="system-columns">
      <section className="panel survey-surface">
        <h2>Known surface</h2>
        <p>{width} × {height} sectors · {sectors.length} controlled</p>
        <div className="surface-scroll" aria-hidden="true">
          <pre>{surface.map(row => row.join(" ")).join("\n")}</pre>
        </div>
        <p className="surface-key"><span>◆ Controlled</span> · Unknown</p>
        {sectors.length ? <table><caption>Controlled sectors</caption>
          <thead><tr><th>X</th><th>Y</th><th>Surface</th></tr></thead>
          <tbody>{sectors.map(s => <tr key={s.y * width + s.x}><td>{s.x}</td><td>{s.y}</td><td>{s.terrain}</td></tr>)}</tbody>
        </table> : <p>No controlled sectors on this planet.</p>}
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
