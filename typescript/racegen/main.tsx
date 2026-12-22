import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { isOptions } from "../shared/validators.js";
import { Layout } from "../shared/Layout";
import { Editor } from "./Editor";
import { type Options } from "./draft";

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
