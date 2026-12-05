import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { isOptions, isCostResponse } from "../shared/validators.js";
import { Layout } from "../shared/Layout";
import { initialDraft, saveDraft, toSpec, type Options, type Cost, type Fields } from "./draft";

function Preview({ cost, options }: { cost: Cost; options: Options }) {
  const b = cost.breakdown;
  return <>
    <p className={cost.valid ? "good" : "problem"}>{cost.valid ? "Valid design" : "Design needs changes"}</p>
    {b && <dl>
      <div><dt>Budget</dt><dd>{options.budget}</dd></div>
      <div><dt>Total cost</dt><dd>{b.total}</dd></div>
      <div><dt>Remaining</dt><dd>{b.remaining}</dd></div>
    </dl>}
    {b && <details><summary>Cost breakdown</summary><dl>
      <div><dt>Homeworld</dt><dd>{b.homeworld}</dd></div>
      {options.attributes.map(a => <div key={a.key}><dt>{a.name}</dt><dd>{b.attributes[a.id]}</dd></div>)}
      {options.sectors.map(s => <div key={s.id}><dt>{s.name}</dt><dd>{b.sectors[s.id]}</dd></div>)}
      <div><dt>Sector surcharge</dt><dd>{b.sector_surcharge}</dd></div>
    </dl></details>}
    {cost.errors.length > 0 && <ul className="problem">{cost.errors.map(e =>
      <li key={e.field + e.code}><strong>{e.field}</strong> — {e.message}</li>)}</ul>}
  </>;
}

function Editor({ options }: { options: Options }) {
  const [draft, setDraft] = useState(() => initialDraft(options));
  const [saved, setSaved] = useState(true);
  const [result, setResult] = useState<{ draft: Fields; value: Cost | string }>();
  const [attempt, retry] = useState(0);
  useEffect(() => {
    const spec = toSpec(draft, options);
    if (!spec) {
      setResult({ draft, value: draft.race_type === "" || draft.homeworld === ""
        ? "Choose a race type and homeworld to preview this design." : "Complete each numeric field to preview this design." });
      return;
    }
    const abort = new AbortController();
    const timer = window.setTimeout(async () => {
      try {
        const response = await fetch("/api/enroll/cost", { method: "POST", signal: abort.signal,
          headers: { "Content-Type": "application/json" }, body: JSON.stringify(spec) });
        if (!response.ok) throw new Error("HTTP " + response.status);
        const value: unknown = await response.json();
        if (!isCostResponse(value) || value.valid !== (value.errors.length === 0) || (value.valid && !value.breakdown)) {
          throw new Error("Invalid cost response");
        }
        if (!abort.signal.aborted) setResult({ draft, value });
      } catch {
        if (!abort.signal.aborted) setResult({ draft, value: "Cost preview unavailable. Retry to recalculate." });
      }
    }, 180);
    return () => { clearTimeout(timer); abort.abort(); };
  }, [draft, options, attempt]);

  function edit(key: string, input: string) {
    const next = { ...draft, [key]: input };
    setDraft(next);
    try { saveDraft(next); setSaved(true); } catch { setSaved(false); }
  }
  const current = result?.draft === draft ? result.value : undefined;
  return <div className="columns">
    <section aria-label="Species design">
      <fieldset><legend>Species</legend><div className="fields">
        <label>Name<input value={draft.name} onChange={e => edit("name", e.target.value)} /></label>
        <label><span id="race-type-label">Race type</span><select aria-labelledby="race-type-label" value={draft.race_type} onChange={e => edit("race_type", e.target.value)}>
          {draft.race_type === "" && <option value="" disabled>Choose race type</option>}
          {options.race_types.map((name, id) => <option value={id} key={id}>{name}</option>)}</select></label>
        <label><span id="homeworld-label">Homeworld</span><select aria-labelledby="homeworld-label" value={draft.homeworld} onChange={e => edit("homeworld", e.target.value)}>
          {draft.homeworld === "" && <option value="" disabled>Choose homeworld</option>}
          {options.homeworlds.map(h => <option value={h.id} key={h.id}>{h.name}</option>)}</select></label>
      </div></fieldset>
      <fieldset><legend>Attributes</legend><div className="fields">
        {options.attributes.map(a => <label key={a.key}>{a.name}
          <input type="number" step={a.kind === "decimal" ? "any" : 1} min={a.minimum} max={a.maximum}
            value={draft[a.key]} onChange={e => edit(a.key, e.target.value)} />
          <small>{a.minimum} – {a.maximum}</small></label>)}
      </div></fieldset>
      <fieldset><legend>Sector compatibility (%)</legend><div className="fields">
        {options.sectors.map(s => <label key={s.id}>{s.name}
          <input type="number" min="0" max="100" value={draft["sector" + s.id]}
            onChange={e => edit("sector" + s.id, e.target.value)} /></label>)}
      </div></fieldset>
    </section>
    <aside className="panel"><h2>Cost preview</h2>
      <div aria-live="polite">{typeof current === "string" ? <p className="problem">{current}</p>
        : current ? <Preview cost={current} options={options} /> : <p>Calculating…</p>}</div>
      {typeof current === "string" && toSpec(draft, options) && <button onClick={() => retry(attempt + 1)}>Retry preview</button>}
      <p className="note">{saved ? "Edits are saved in this browser." : "Browser storage unavailable. Keep this tab open to retain edits."}</p>
    </aside>
  </div>;
}

function Racegen() {
  const [options, setOptions] = useState<Options>();
  const [failed, setFailed] = useState(false);
  const [attempt, retry] = useState(0);
  useEffect(() => {
    async function load() {
      const response = await fetch("/api/enroll/options");
      if (!response.ok) throw new Error("HTTP " + response.status);
      const data: unknown = await response.json();
      if (!isOptions(data) || ![data.attributes, data.sectors, data.homeworlds].every(
        rows => rows.every((row, i) => row.id === i)
      ) || new Set(data.attributes.map(a => a.key)).size !== data.attributes.length) {
        throw new Error("Invalid species options");
      }
      setOptions(data);
    }
    void load().catch(() => setFailed(true));
  }, [attempt]);
  return <Layout title="Species editor">{options ? <Editor options={options} /> : failed ?
    <p role="alert">Species options unavailable. <button onClick={() => { setFailed(false); retry(attempt + 1); }}>Retry</button></p>
    : <p>Loading species options…</p>}</Layout>;
}

createRoot(document.getElementById("root")!).render(<Racegen />);
