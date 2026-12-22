import type { components } from "../shared/contract";

export type Options = components["schemas"]["Options"];
export type Spec = components["schemas"]["Spec"];
export type Cost = components["schemas"]["CostResponse"];

// Retain input text so even an unfinished number survives a reload.
export type Fields = Record<string, string>;
const storageKey = "gb.racegen.draft.v1";

export function initialDraft(options: Options, local = true): Fields {
  const fields: Fields = { name: "Wayfarers", race_type: "0", homeworld: "0" };
  for (const trait of options.attributes) fields[trait.key] = String(trait.default);
  for (const sector of options.sectors) {
    fields["sector" + sector.id] = ["Land", "Plated"].includes(sector.name) ? "100" : "0";
  }
  if (!local) return fields;
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey) ?? "null");
    for (const key of Object.keys(fields)) {
      if (typeof saved?.[key] === "string") fields[key] = saved[key];
    }
  } catch { /* Missing storage or a damaged draft leaves the starting design usable. */ }
  if (!options.race_types.some((_, i) => String(i) === fields.race_type)) fields.race_type = "";
  if (!options.homeworlds.some(h => String(h.id) === fields.homeworld)) fields.homeworld = "";
  return fields;
}

export function saveDraft(fields: Fields) {
  localStorage.setItem(storageKey, JSON.stringify(fields));
}

// The API performs all rule checks. Only send complete JSON numbers.
export function toSpec(draft: Fields, options: Options): Spec | undefined {
  function number(key: string) {
    return draft[key].trim() === "" ? NaN : Number(draft[key]);
  }
  const raceType = number("race_type");
  const home = options.homeworlds.find(h => h.id === number("homeworld"));
  const attributes = Object.fromEntries(options.attributes.map(a => [a.key, number(a.key)])) as Spec["attributes"];
  const sectors = options.sectors.map(s => number("sector" + s.id));
  if (!home || (raceType !== 0 && raceType !== 1) || ![...Object.values(attributes), ...sectors].every(Number.isFinite)) {
    return undefined;
  }
  return { name: draft.name, race_type: raceType, homeworld: home.id, attributes, sector_compat: sectors };
}
