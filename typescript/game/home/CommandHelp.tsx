import { useEffect, useRef, useState, type RefObject } from "react";
import type { components } from "../../shared/contract";
import { isBrowserHelp } from "../../shared/validators.js";

type Topic = components["schemas"]["CommandTopic"];

export function CommandHelp({ token, endSession }: { token: RefObject<string>; endSession: (message: string) => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [open, setOpen] = useState(false);
  const [commands, setCommands] = useState<string[]>([]);
  const [selected, setSelected] = useState("");
  const [topic, setTopic] = useState<Topic>();
  const [error, setError] = useState(false);
  const [loading, setLoading] = useState(false);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    async function read() {
      setLoading(true); setError(false); setTopic(undefined);
      try {
        const url = "/api/v1/me/help" + (selected ? "/" + encodeURIComponent(selected) : "");
        const resp = await fetch(url, { signal: controller.signal, cache: "no-store", credentials: "omit", redirect: "error",
          referrerPolicy: "no-referrer", headers: { Authorization: "Bearer " + token.current } });
        if (controller.signal.aborted) return;
        if (resp.status === 401) { endSession("Session expired or revoked. Sign in again."); return; }
        if (!resp.ok) throw new Error();
        const data: unknown = await resp.json();
        if (controller.signal.aborted) return;
        if (!isBrowserHelp(data) || (data.topic?.name ?? "") !== selected ||
            (selected && !data.commands.includes(selected))) throw new Error();
        setCommands(data.commands); setTopic(data.topic ?? undefined);
      } catch { if (!controller.signal.aborted) setError(true); }
      finally { if (!controller.signal.aborted) setLoading(false); }
    }
    void read();
    return () => controller.abort();
  }, [open, selected, attempt, token, endSession]);

  return <><button type="button" className="secondary" aria-haspopup="dialog" onClick={() => {
    setSelected(""); setLoading(true); setCommands([]); setTopic(undefined); setError(false); setOpen(true); dialog.current?.showModal();
  }}>Help</button>
    <dialog className="command-help" ref={dialog} aria-labelledby="command-help-title" onClose={() => setOpen(false)}>
      <div className="chart-heading"><h2 id="command-help-title">Command help</h2>
        <button type="button" onClick={() => dialog.current?.close()}>Close</button></div>
      {!loading && !error && !commands.length && <p>No browser commands are available for this account.</p>}
      {commands.length > 0 && <label>Command index<select size={7} value={selected} onChange={e => setSelected(e.target.value)}>
        <option value="" disabled>Choose a command</option>
        {commands.map(name => <option key={name} value={name}>{name}</option>)}
      </select></label>}
      {loading && <p role="status">Loading command help…</p>}
      {error && <p role="alert">Help unavailable. <button onClick={() => setAttempt(n => n + 1)}>Retry</button></p>}
      {topic && <section aria-label="Selected command"><h3>{topic.name}</h3><pre>{topic.usage}</pre><p>{topic.details}</p>
        {topic.aliases.length > 0 && <p>Aliases: {topic.aliases.join(", ")}</p>}
        {topic.example && <p>Example: {topic.example}</p>}
        {topic.notes && <><h4>Local notes</h4><pre>{topic.notes}</pre></>}
      </section>}
    </dialog>
  </>;
}
