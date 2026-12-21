import { useEffect, useRef, useState, type RefObject } from "react";
import type { components } from "../../shared/contract";
import { isBrowserHelp } from "../../shared/validators.js";

type Hull = components["schemas"]["ShipTypeHelp"];
export type BuildSite = { system: number; orbit: number; path: string; x: number; y: number };

export function SectorBuild({ site, token, endSession, close, ready, send }: {
  site: BuildSite;
  token: RefObject<string>;
  endSession: (message: string) => void;
  close: () => void;
  ready: boolean;
  send: (command: string, description: string) => boolean;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [catalog, setCatalog] = useState<Hull[]>();
  const [error, setError] = useState(false);
  const [letter, setLetter] = useState("");
  const hull = catalog?.find(hull => hull.letter === letter);
  useEffect(() => {
    const modal = dialog.current;
    modal?.showModal();
    return () => { modal?.close(); };
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    async function load() {
      try {
        const response = await fetch("/api/v1/me/help/planet-build-types", {
          signal: controller.signal, cache: "no-store", credentials: "omit", redirect: "error",
          referrerPolicy: "no-referrer", headers: { Authorization: "Bearer " + token.current },
        });
        if (controller.signal.aborted) return;
        if (response.status === 401) { endSession("Session expired or revoked. Sign in again."); return; }
        if (!response.ok) throw new Error();
        const data: unknown = await response.json();
        if (controller.signal.aborted) return;
        if (!isBrowserHelp(data) || !data.ship_types?.length || data.topic !== null ||
            new Set(data.ship_types.map(hull => hull.letter)).size !== data.ship_types.length) throw new Error();
        setCatalog(data.ship_types);
      } catch {
        if (!controller.signal.aborted) setError(true);
      }
    }
    void load();
    return () => controller.abort();
  }, [token, endSession]);

  return <dialog ref={dialog} aria-labelledby="sector-build-title" className="command-help" onClose={close}>
    <h2 id="sector-build-title">Build ship</h2>
    <p>{site.path} · Sector {site.x}, {site.y}</p>
    {error ? <p role="alert">Ship types unavailable.</p> : !catalog ? <p role="status">Loading ship types…</p> :
      <label>Hull type<select value={letter} onChange={event => setLetter(event.target.value)}>
        <option value="" disabled>Choose a hull</option>
        {catalog.map(hull => <option key={hull.letter} value={hull.letter}>{hull.letter} — {hull.name}</option>)}
      </select></label>}
    {!ready && <p role="status">The console must be ready and scoped to this planet.</p>}
    <button type="button" disabled={!ready || !hull} onClick={event => {
      if (event.detail > 1 || !ready || !hull) return;
      const address = site.system + "/" + site.orbit;
      if (send("build " + hull.letter + " " + site.x + "," + site.y + " #planet:" + address,
          "Build " + hull.name + " · Sector " + site.x + ", " + site.y)) dialog.current?.close();
    }}>Confirm build</button>
    <button type="button" className="secondary" onClick={() => dialog.current?.close()}>Cancel</button>
  </dialog>;
}
