import { useEffect, useState } from "react";
import { Editor } from "../../racegen/Editor";
import { initialDraft, type Options, type Spec } from "../../racegen/draft";
import type { components } from "../../shared/contract";
import { isAccountDesign, isAccountRegistration, isOptions } from "../../shared/validators.js";

export function AccountRacegen({ token }: { token: string }) {
  const [registration, setRegistration] = useState<components["schemas"]["AccountRegistration"]>();
  const [options, setOptions] = useState<Options>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  useEffect(() => {
    const abort = new AbortController();
    async function load() {
      const response = await fetch("/api/local/registration", {
        signal: abort.signal, headers: {Authorization: "Bearer " + token}, cache: "no-store",
      });
      if (response.status === 404) return;
      if (!response.ok) throw Error();
      const data: unknown = await response.json();
      if (!isAccountRegistration(data)) throw Error();
      const defs: unknown = await (await fetch("/api/enroll/options", {signal: abort.signal})).json();
      if (!isOptions(defs)) throw Error();
      setOptions(defs);
      setRegistration(data);
    }
    void load().catch(() => { if (!abort.signal.aborted) setMessage("Registration unavailable."); });
    return () => abort.abort();
  }, [token]);

  if (!options || !registration) return <p role="status">{message}</p>;
  const info = registration;
  const current = info.design;
  if (current && current.state !== "draft") return <p role="status">Race design: {current.state}. {current.state === "placed" && "Sign in again to play."}</p>;
  if (!info.open) return <p>Registration is unavailable to this account in this game.</p>;

  const fields = initialDraft(options, false);
  if (current) {
    const spec = current.spec;
    fields.name = spec.name;
    fields.race_type = String(spec.race_type);
    fields.homeworld = String(spec.homeworld);
    for (const [key, value] of Object.entries(spec.attributes)) fields[key] = String(value);
    spec.sector_compat.forEach((value, i) => { fields["sector" + i] = String(value); });
  }
  async function save(spec: Spec, submit: boolean) {
    if (busy) return;
    setBusy(true);
    try {
      const revision = current?.revision ?? 0;
      const response = await fetch("/api/local/registration/edit", {
        method: "POST", headers: {Authorization: "Bearer " + token, "Content-Type": "application/json"},
        body: JSON.stringify({game: info.game, revision, submit, spec}),
      });
      if (!response.ok) throw Error();
      const design: unknown = await response.json();
      if (!isAccountDesign(design) || design.game !== info.game || design.revision !== revision + 1 ||
          (current && design.id !== current.id) || design.state !== (submit ? "submitted" : "draft")) throw Error();
      setRegistration({...info, design});
      setMessage(submit ? "Submitted for operator review." : "Account draft saved.");
    } catch {
      setMessage("Save unconfirmed. Sign in again to check the stored version.");
    } finally {
      setBusy(false);
    }
  }
  return <section><h3>Racegen registration</h3>
    <Editor options={options} linked={{initial: fields, save, busy}}/>
    <p role="status">{message}</p>
  </section>;
}
