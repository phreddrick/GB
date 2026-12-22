import type { components } from "../../shared/contract";

type Orbit = components["schemas"]["SystemOrbit"];

export function orbitName(p: Orbit) {
  const name = p.known?.name ?? p.name;
  return name === "" ? "Unnamed planet" : name;
}

export function planetTargets(system: components["schemas"]["SystemMap"]) {
  return system.planets.flatMap(p => {
    const name = orbitName(p);
    if (name === undefined) return [];
    return [{id: system.id + "/" + p.orbit,
      label: system.name + " / " + name + " · Orbit " + p.orbit + (p.known ? "" : " · Unexplored")}];
  });
}
