import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { Layout } from "../shared/Layout";

type Status = { mode: string; next_update: string; next_segment: string };
type Readiness = { mode: string; ok: boolean; game_ready: boolean };

async function read(path: string) {
  const response = await fetch(path, { cache: "no-store" });
  if (!response.ok && !(path === "/readyz" && response.status === 503)) {
    throw new Error(path + " returned HTTP " + response.status);
  }
  return response.json();
}

async function status(): Promise<Status> {
  const data = await read("/status");
  if (typeof data?.mode !== "string" || ![data.next_update, data.next_segment]
    .every(t => typeof t === "string" && Number.isFinite(Date.parse(t)))) throw new Error("Invalid /status response");
  return data;
}

async function readiness(): Promise<Readiness> {
  const data = await read("/readyz");
  if (typeof data?.mode !== "string" || typeof data.ok !== "boolean" || typeof data.game_ready !== "boolean") {
    throw new Error("Invalid /readyz response");
  }
  return data;
}

function nextTurn(s: Status) {
  if (!["SERVING", "TURN_IN_PROGRESS"].includes(s.mode)) return "No active schedule";
  const times = [{ kind: "Update", time: s.next_update }, { kind: "Movement segment", time: s.next_segment }]
    .filter(t => !t.time.startsWith("0001-01-01"))
    .sort((a, b) => Date.parse(a.time) - Date.parse(b.time));
  const first = times[0];
  if (!first) return "No scheduled turn";
  return <>{first.kind} · <time dateTime={first.time}>{new Date(first.time).toLocaleString(undefined, {
    dateStyle: "medium", timeStyle: "long",
  })}</time></>;
}

function Game() {
  const [snapshot, setSnapshot] = useState<{ status?: Status; ready?: Readiness; errors: string[] }>();
  const [request, refresh] = useState(0);
  useEffect(() => {
    let active = true;
    void Promise.allSettled([status(), readiness()]).then(([s, r]) => {
      if (active) setSnapshot({
        status: s.status === "fulfilled" ? s.value : undefined,
        ready: r.status === "fulfilled" ? r.value : undefined,
        errors: [s, r].flatMap(x => x.status === "rejected" ? [String(x.reason)] : []),
      });
    });
    return () => { active = false; };
  }, [request]);

  const { status: s, ready } = snapshot ?? {};
  return <Layout title="Game status"><section className="panel" aria-label="Local game server" aria-live="polite">
    {snapshot?.errors.length ? <p className="problem" role="alert">Could not read the local game server. {snapshot.errors.join(". ")}</p> : null}
    {snapshot ? <dl>
      <div><dt>Engine mode</dt><dd>{s?.mode ?? ready?.mode ?? "Unknown"}</dd></div>
      <div><dt>Process readiness</dt><dd>{ready ? ready.ok ? "Ready" : "Not ready" : "Unknown"}</dd></div>
      <div><dt>Gameplay readiness</dt><dd>{ready ? ready.game_ready ? "Ready" : "Not ready" : "Unknown"}</dd></div>
      <div><dt>Next scheduled turn</dt><dd>{s ? nextTurn(s) : "Unknown"}</dd></div>
    </dl> : <p>Connecting…</p>}
    <p><button disabled={!snapshot} onClick={() => { setSnapshot(undefined); refresh(request + 1); }}>Refresh status</button></p>
  </section></Layout>;
}

createRoot(document.getElementById("root")!).render(<Game />);
