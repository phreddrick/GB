import type { components } from "../../shared/contract";
import grammar from "../../../go/internal/game/completion-grammar.json";

export type Projection = components["schemas"]["BrowserCompletion"];
export type Choice = components["schemas"]["CompletionChoice"];
export type Edit = { start: number; end: number; before: string[]; prefix: string };

export function commandEdit(line: string, caret: number): Edit {
  const start = line.slice(0, caret).search(/[^\p{White_Space}]*$/u);
  const end = caret + (line.slice(caret).match(/^[^\p{White_Space}]*/u)?.[0].length ?? 0);
  return { start, end, before: line.slice(0, start).split(/\p{White_Space}+/u).filter(Boolean), prefix: line.slice(start, caret) };
}

export function insertCompletion(line: string, edit: Edit, value: string): { line: string; caret: number } {
  const ending = line.slice(edit.end);
  const after = line.slice(0, edit.start) + value + (ending ? "" : " ");
  return { line: after + ending, caret: after.length };
}

const literal = (value: string): Choice => ({ value, label: "" });
const words = (values: string): Choice[] => values.split(" ").map(literal);

const enums: Record<string, string> = {
  $stance: "war allied alliance neutral peace",
  $commodity: "r f d x",
  $cargo: "f d r x c m",
  $direction: "1 2 3 4 6 7 8 9",
  $switch: "on off",
  $toggle: "gag autoload color geography inverse double_digits visible compatibility",
  $reading: "telegram telegrams news",
  $battery: "primary secondary",
  $caliber: "light medium heavy",
  $characteristic: "armor crew cargo hanger fuel destruct speed",
};

const manual: Record<string, [string, RegExp]> = {
  $amount: ["Enter a quantity.", /^[+-]?\d+(?:\.\d+)?$/],
  $count: ["Enter a ship count.", /^\d+$/],
  $factoryCount: ["Enter a ship count for the configured design.", /^\d+$/],
  $lot: ["Enter a lot number from bid.", /^[1-9]\d*$/],
  $strength: ["Enter a strength.", /^\d+$/],
  $speed: ["Enter a speed.", /^\d+$/],
  $sector: ["Enter sector coordinates as x,y.", /^\d+,\d+$/],
  $directions: ["Enter keypad directions using 1–4 or 6–9.", /^[1-46-9]+$/],
  $moveOrders: ["Enter keypad directions with optional final c (cycle) or s (stop).", /^[1-9]+[cs]?$/],
  $heading: ["Enter a heading in degrees.", /^\d+$/],
  $percent: ["Enter a percentage from 0 to 100.", /^\d{1,3}$/],
  $governor: ["Enter a governor number before the message, or type the message.", /^\d+$/],
  $message: ["Type the message.", /./u],
  $name: ["Type the new name.", /./u],
  $route: ["Enter a merchant route number.", /^[1-9]\d*$/],
  $target: ["Enter a known ship number as #N.", /^#?[1-9]\d*$/],
  $ratio: ["Enter a zoom value or numerator/denominator.", /^\d+(?:[./]\d+)?$/],
  $confirm: ["Type confirm explicitly to dissolve this race.", /^confirm$/i],
};

function verbs(view: Projection) {
  return Object.entries(view.commands).flatMap(([name, aliases]) =>
    [literal(name), ...aliases.map(value => ({ value, label: "Alias for " + name }))]);
}

function resolveVerb(view: Projection, value: string) {
  const word = value.toLowerCase();
  return Object.entries(view.commands).find(([name, aliases]) => name === word || aliases.includes(word))?.[0] ??
    (Object.hasOwn(view.prefixes, word) ? view.prefixes[word] : undefined);
}

type Domain = { choices: Choice[]; hint?: string; accepts?: RegExp; exact?: boolean; bounded?: boolean };
const number = /^#?[1-9]\d*$/;
const shipSelector = /^(?:#?[1-9]\d*|[^\p{White_Space}]+)$/u;

function domain(token: string, view: Projection, args: string[], command: string): Domain {
  const [key, role] = token.split(":");
  if (Object.hasOwn(enums, key)) return { choices: words(enums[key]), exact: ["$cargo", "$commodity"].includes(key) };
  if (Object.hasOwn(manual, key)) {
    const [hint, accepts] = manual[key];
    return { choices: [], hint, accepts };
  }
  const destinations = view.places;
  const ownShips = view.ships;
  const source = args[0];
  const otherShips = ownShips.filter(ship => ship.value !== (source?.startsWith("#") ? source : "#" + source));
  switch (key) {
    case "$cargoMask": return { choices: words("f d x r"), hint: "Enter any combination of f, d, x and r.", accepts: /^[fdxr]+$/, exact: true };
    case "$command": return { choices: view.topics };
    case "$type": return { choices: view.types, exact: true };
    case "$buildType": return { choices: view.factory && command === "build" ? [] : view.build_types, exact: true };
    case "$buildSite": return domain(view.scope === "planet" ? "$sector" : "$count", view, args, command);
    case "$place": return { bounded: true, choices: [...destinations, ...ownShips], hint: "Enter a known path or #ship." };
    case "$scopePlace": return { bounded: true, choices: destinations, hint: "Enter a known star or planet path." };
    case "$planet": return { bounded: true, choices: destinations.filter(choice => choice.value.split("/").length === 3 ||
      (!choice.value.includes("/") && choice.value !== ".")), hint: "Enter a known planet path." };
    case "$star": return { bounded: true, choices: view.stars, hint: "Enter a known star name.", accepts: /^\S+$/u };
    case "$playerNumber": return { bounded: true, choices: view.races, hint: "Enter a player number from who.", accepts: /^[1-9]\d*$/ };
    case "$otherRace":
    case "$race": return { bounded: true, choices: view.races.filter(race => key !== "$otherRace" || race.value !== String(view.player)).flatMap(race => race.value === race.label ? [race] :
      [race, { value: race.label, label: "Player " + race.value }]), hint: "Enter a player number or single-word race name.", accepts: /^\S+$/u };
    case "$ship": {
      const ships = role ? ownShips.filter(ship => ship.roles.includes(role)) : ownShips;
      const types = role ? [] : view.types.filter(choice => ships.some(ship => ship.type === choice.value));
      return { bounded: true, choices: [...ships, ...types], hint: "Enter #ship or a case-sensitive type selector.", accepts: shipSelector, exact: true };
    }
    case "$shipNumber": return { bounded: true, choices: ownShips, hint: "Enter a controlled ship as #N.", accepts: /^#[1-9]\d*$/ };
    case "$dockTarget": return { bounded: true, choices: otherShips, hint: "Enter a known ship number as #N.", accepts: number };
    case "$carrier": return { bounded: true, choices: otherShips.filter(ship => ship.roles.includes("carrier")), hint: "Enter a carrier as #N.", accepts: number };
    case "$protect": return { bounded: true, choices: [literal("0"), ...otherShips], hint: "Enter #ship, or 0 to stop protecting.", accepts: number };
    case "$transport": return { bounded: true, choices: otherShips.filter(ship => ship.roles.includes("transport")).map(ship => ({ ...ship, value: ship.value.slice(1) })),
      hint: "Enter a transporter number without #.", accepts: /^\d+$/ };
    case "$order": {
      const exactShip = source?.startsWith("#") || /^\d+$/.test(source ?? "");
      const selectable = ownShips.filter(ship => exactShip ? ship.value === (source.startsWith("#") ? source : "#" + source) :
        source && (source.includes("*") || source.includes(ship.type)));
      const supported = selectable[0]?.roles.filter(role => role.startsWith("order:") &&
        selectable.every(ship => ship.roles.includes(role))) ?? [];
      return { bounded: true, choices: supported.map(role => literal(role.slice("order:".length))), hint: "Use a full order name for the selected ship." };
    }
    default: return { choices: [literal(token)] };
  }
}

function fits(value: string, part: Domain) {
  if (part.accepts?.test(value)) return true;
  return part.choices.some(choice => part.exact ? value === choice.value : value.toLowerCase() === choice.value.toLowerCase());
}

export function complete(view: Projection, edit: Edit): { choices: Choice[]; hint: string; partial: boolean } {
  const [verb, ...args] = edit.before;
  const command = verb ? resolveVerb(view, verb) : undefined;
  const forms = command && Object.hasOwn(grammar, command) ? grammar[command as keyof typeof grammar] : [];
  const results: Domain[] = verb ? [] : [{ choices: verbs(view) }];
  for (const form of forms) {
    if (command === "build" && (form === "$factoryCount" ? !view.factory : form.startsWith("$buildType") && view.factory)) continue;
    if (command === "order" && args.length >= 2 && !fits(args[1], domain("$order", view, args, command))) continue;
    if (command === "bid" && view.guest && form.startsWith("$lot")) continue;
    const slots = form.split(" ");
    const repeated = slots.at(-1)?.endsWith("*") && slots.at(-1) !== "*";
    if (!repeated && args.length >= slots.length) continue;
    const slotAt = (index: number) => repeated && index >= slots.length - 1 ? slots[slots.length - 1].slice(0, -1) : slots[index];
    if (!args.every((arg, index) => fits(arg, domain(slotAt(index), view, args, command!)))) continue;
    if (command === "build" && view.scope !== "planet" && args.length === 2 && args[0] !== "?") continue;
    let slot = slotAt(args.length);
    if (command === "order" && args.length === 1) slot = "$order";
    if (slot === "$buildType" && !view.build_types.length) continue;
    results.push(domain(slot, view, args, command!));
  }
  const choices = new Map<string, Choice>();
  const hints = new Set<string>();
  for (const result of results) {
    if (result.hint) hints.add(result.hint);
    for (const choice of result.choices) {
      const matches = result.exact ? choice.value.startsWith(edit.prefix) : choice.value.toLowerCase().startsWith(edit.prefix.toLowerCase());
      if (matches) choices.set(choice.value, choice);
    }
  }
  return { choices: [...choices.values()].sort((a, b) => a.value.localeCompare(b.value)), hint: [...hints].join(" "), partial: view.truncated && results.some(result => result.bounded) };
}
