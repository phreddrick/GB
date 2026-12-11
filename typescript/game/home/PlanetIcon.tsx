import type { ReactNode } from "react";
import type { components } from "../../shared/contract";

type Kind = components["schemas"]["OrbitPlanetType"];

const icons = {
  "Class M": { color: "#9dd6a7", glyph: <><circle cx="12" cy="12" r="9"/><path fill="currentColor" d="m6 6 5-2 1 4-3 2-3-1Zm6 6 4-2 4 3-4 3-2 4-2-3Z"/></> },
  Asteroid: { color: "#e8ba91", glyph: <><path d="m3 13 3-7 7-3 6 3 2 8-5 6-8 1Z"/><path d="m6 6 4 4-2 4m6-7 3 2m-3 6 3-2"/></> },
  Airless: { color: "#d6c9be", glyph: <><circle cx="12" cy="12" r="9"/><circle cx="9" cy="9" r="2.5"/><circle cx="15" cy="15" r="2"/><path d="m7 15 1 1"/></> },
  Iceball: { color: "#bdeeff", glyph: <><path d="M12 2v20M3.4 7l17.2 10M3.4 17 20.6 7M9 4l3 3 3-3M9 20l3-3 3 3M4 10l4-1-1-4m10 14-1-4 4-1M4 14l4 1-1 4m10-14-1 4 4 1"/></> },
  Jovian: { color: "#f1c482", glyph: <><circle cx="12" cy="12" r="8"/><ellipse cx="12" cy="12" rx="11" ry="3" transform="rotate(-24 12 12)"/><path d="M7 7q4 2 8-1"/></> },
  Waterball: { color: "#89cbff", glyph: <><path d="M12 2C10 6 5 11 5 15a7 7 0 0 0 14 0c0-4-5-9-7-13Z"/><path d="M6 15q3-3 6 0t6 0"/></> },
  Forest: { color: "#8cddb4", glyph: <><path fill="currentColor" d="m12 2 6 8h-3l5 7H4l5-7H6Z"/><path d="M12 17v5"/></> },
  Desert: { color: "#f3d18d", glyph: <><circle fill="currentColor" cx="17" cy="6" r="2.5"/><path d="M2 18q5-1 8-8 3 6 12 8M3 21h18M10 10q1 5-1 7"/></> },
  unknown: { color: "#d5dedb", glyph: <><path d="m12 2 10 10-10 10L2 12Z"/><path d="M9.5 9a2.5 2.5 0 1 1 4.1 2c-1.2.8-1.6 1.1-1.6 2.8M12 17h.01"/></> },
} satisfies Record<Kind, {color: string; glyph: ReactNode}>;

export function orbitType(orbit: components["schemas"]["SystemOrbit"]): Kind {
  const kind = orbit.type ?? orbit.known?.type;
  return kind && Object.hasOwn(icons, kind) ? kind as Kind : "unknown";
}

export function typeLabel(kind: Kind) {
  return kind === "unknown" ? "Unknown" : kind;
}

export function PlanetIcon({ kind }: { kind: Kind }) {
  const {glyph, color} = icons[kind];
  return <svg className="planet-icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false"
    style={{color}} fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round">{glyph}</svg>;
}
