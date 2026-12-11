import type { components } from "../../shared/contract";

export function shipLabel(ship: components["schemas"]["MapShip"]) {
  return `#${ship.number} ${ship.name ? ship.name + " · " : ""}${ship.type}`;
}
