import { useEffect, useRef, useState, type RefObject } from "react";
import type { components } from "../../shared/contract";
import { isBrowserHelp } from "../../shared/validators.js";

type Topic = components["schemas"]["CommandTopic"];
type ShipType = components["schemas"]["ShipTypeHelp"];
const shipTypesTopic = "ship-types";

function shipLabel(ship: ShipType) {
  return ship.letter + " — " + ship.name;
}

function ShipTypes({ catalog }: { catalog: ShipType[] }) {
  const [letter, setLetter] = useState("");
  const [showDetails, setShowDetails] = useState(false);
  const list = useRef<HTMLSelectElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const focusAfterNavigation = useRef(false);
  const ship = catalog.find(item => item.letter === letter);

  useEffect(() => {
    if (!focusAfterNavigation.current) return;
    focusAfterNavigation.current = false;
    (showDetails ? heading.current : list.current)?.focus();
  }, [showDetails]);

  function navigate(details: boolean) {
    focusAfterNavigation.current = true;
    setShowDetails(details);
  }

  if (showDetails && ship) return <section aria-labelledby="ship-type-detail">
    <h3 id="ship-type-detail" tabIndex={-1} ref={heading}>{shipLabel(ship)}</h3>
    <p>{ship.details}</p>
    <button type="button" onClick={() => navigate(false)}>Back to ship types</button>
  </section>;

  return <section aria-labelledby="ship-type-catalog">
    <h3 id="ship-type-catalog">Ship types</h3>
    <p>This is the general catalog. Building a type depends on your race, technology, construction site and supplies.</p>
    <label><span id="ship-type-choice-label">Ship type</span>
      <select ref={list} aria-labelledby="ship-type-choice-label" size={8} value={letter} onChange={e => setLetter(e.target.value)}>
      <option value="" disabled>Choose a ship type</option>
      {catalog.map(item => <option key={item.letter} value={item.letter}>{shipLabel(item)}</option>)}
    </select></label>
    <button type="button" disabled={!ship} onClick={() => navigate(true)}>View details</button>
  </section>;
}

export function CommandHelp({ token, endSession }: { token: RefObject<string>; endSession: (message: string) => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [open, setOpen] = useState(false);
  const [commands, setCommands] = useState<string[]>([]);
  const [command, setCommand] = useState("");
  const [shipView, setShipView] = useState(false);
  const [shipTypes, setShipTypes] = useState<ShipType[]>([]);
  const selected = shipView ? shipTypesTopic : command;
  const [topic, setTopic] = useState<Topic>();
  const [error, setError] = useState(false);
  const [loading, setLoading] = useState(false);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    async function read() {
      setLoading(true); setError(false); setTopic(undefined); setShipTypes([]);
      try {
        const url = "/api/v1/me/help" + (selected ? "/" + encodeURIComponent(selected) : "");
        const resp = await fetch(url, { signal: controller.signal, cache: "no-store", credentials: "omit", redirect: "error",
          referrerPolicy: "no-referrer", headers: { Authorization: "Bearer " + token.current } });
        if (controller.signal.aborted) return;
        if (resp.status === 401) { endSession("Session expired or revoked. Sign in again."); return; }
        if (!resp.ok) throw new Error();
        const data: unknown = await resp.json();
        if (controller.signal.aborted) return;
        if (!isBrowserHelp(data)) throw new Error();
        if (selected === shipTypesTopic) {
          if (data.topic !== null || !data.ship_types ||
              new Set(data.ship_types.map(ship => ship.letter)).size !== data.ship_types.length) throw new Error();
          setShipTypes(data.ship_types);
          return;
        }
        if (data.ship_types || (data.topic?.name ?? "") !== selected ||
            (selected && !data.commands.includes(selected))) throw new Error();
        setCommands(data.commands); setTopic(data.topic ?? undefined);
      } catch { if (!controller.signal.aborted) setError(true); }
      finally { if (!controller.signal.aborted) setLoading(false); }
    }
    void read();
    return () => controller.abort();
  }, [open, selected, attempt, token, endSession]);

  return <><button type="button" className="secondary" aria-haspopup="dialog" onClick={() => {
    setCommand(""); setShipView(false); setShipTypes([]); setLoading(true); setCommands([]);
    setTopic(undefined); setError(false); setOpen(true); dialog.current?.showModal();
  }}>Help</button>
    <dialog className="command-help" ref={dialog} aria-labelledby="command-help-title" onClose={() => setOpen(false)}>
      <div className="chart-heading"><h2 id="command-help-title">Command help</h2>
        <button type="button" onClick={() => dialog.current?.close()}>Close</button></div>
      <button type="button" className="secondary" onClick={() => {
        setLoading(true); setError(false); setShipTypes([]); setTopic(undefined); setShipView(!shipView);
      }}>{shipView ? "Back to command help" : "Ship types"}</button>
      {!shipView && !loading && !error && !commands.length && <p>No browser commands are available for this account.</p>}
      {!shipView && commands.length > 0 && <label>Command index<select size={7} value={command} onChange={e => setCommand(e.target.value)}>
        <option value="" disabled>Choose a command</option>
        {commands.map(name => <option key={name} value={name}>{name}</option>)}
      </select></label>}
      {loading && <p role="status">{shipView ? "Loading ship types…" : "Loading command help…"}</p>}
      {error && <p role="alert">{shipView ? "Ship type help unavailable." : "Help unavailable."} <button type="button" onClick={() => setAttempt(n => n + 1)}>Retry</button></p>}
      {shipView && shipTypes.length > 0 && <ShipTypes catalog={shipTypes}/>}
      {!shipView && topic && <section aria-label="Selected command"><h3>{topic.name}</h3><pre>{topic.usage}</pre><p>{topic.details}</p>
        {topic.aliases.length > 0 && <p>Aliases: {topic.aliases.join(", ")}</p>}
        {topic.example && <p>Example: {topic.example}</p>}
        {topic.notes && <><h4>Local notes</h4><pre>{topic.notes}</pre></>}
      </section>}
    </dialog>
  </>;
}
