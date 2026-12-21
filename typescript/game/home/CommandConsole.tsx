import { useEffect, useEffectEvent, useRef, useState, type FormEvent, type KeyboardEvent, type RefObject } from "react";
import type { components } from "../../shared/contract";
import { isScopeStatus } from "../../shared/validators.js";

import { useCommandCompletion } from "./CommandCompletion";
import { MapOrders, type MapOrdersContext } from "./MapOrders";
import { CommandHelp } from "./CommandHelp";
import { SectorBuild, type BuildSite } from "./SectorBuild";

const scopeProtocol = "gb.scope.v1";
const historyLimit = 50;
type Scope = components["schemas"]["ScopeStatus"];

function decodeScope(data: ArrayBuffer): Scope | undefined {
  // The actor bounds both name components. Check size before decoding.
  if (data.byteLength > 2048) return;
  try {
    const json = new TextDecoder("utf-8", { fatal: true }).decode(new Uint8Array(data, 1));
    const value: unknown = JSON.parse(json);
    return isScopeStatus(value) ? value : undefined;
  } catch {
    return undefined;
  }
}

function ScopeReadout({ value }: { value: Scope }) {
  return <dl className="console-scope" aria-label="Command scope and action points" aria-live="off">
    <div><dt>Command scope</dt><dd>{value.scope === "unavailable" ? "Unavailable" :
      <><small>{value.scope}</small> <code>{value.path}</code></>}</dd></div>
    <div><dt>Available AP</dt><dd>{value.available_ap ?? "Unavailable"}
      {value.ap_pool !== "unavailable" && <small> · {value.ap_pool} pool</small>}</dd></div>
    {value.durable_ap !== value.available_ap && <div><dt>Saved AP</dt><dd>{value.durable_ap ?? "Unavailable"}</dd></div>}
  </dl>;
}

export type MapVisit = { page: "system"; system: number } | { page: "survey"; orbit: number; system?: number };
type ScopeTarget = { address: string; path: string };
export type ConsoleUnavailable = "unavailable" | "busy" | "ineligible";
type Phase = ConsoleUnavailable | "uncertain" | "connecting" | "ready" | "pending" | "disconnected";
const stateText: Record<Phase, string> = {
  unavailable: "Command access is unavailable for this sign-in.",
  ineligible: "This account is not eligible for the command console.",
  busy: "The console is busy. Home is available. Wait 30 seconds, then sign out and sign in again to retry.",
  connecting: "Connecting to the game…",
  ready: "Ready for a command.",
  pending: "Waiting for the server…",
  disconnected: "Disconnected. Sign in again to reconnect.",
  uncertain: "Disconnected. The last command may have run. Sign in again to reconnect. Nothing was resent.",
};

type ConsoleProps = {
  token: RefObject<string>;
  ticket: RefObject<string>;
  maxBytes: number;
  unavailable: ConsoleUnavailable;
  endSession: (reason: string) => void;
  onCommandComplete: () => void;
  orders?: MapOrdersContext;
  buildSite?: BuildSite;
  closeBuild: () => void;
  mapPage?: string;
  visit?: MapVisit;
  displayed?: ScopeTarget;
  readingMap: boolean;
};

export function CommandConsole({ token, ticket, endSession, maxBytes, unavailable, onCommandComplete,
  orders, buildSite, closeBuild, mapPage, visit, displayed, readingMap }: ConsoleProps) {
  const notifyComplete = useEffectEvent(onCommandComplete);
  const socket = useRef<WebSocket | null>(null);
  const [phase, setPhase] = useState<Phase>(ticket.current ? "connecting" : unavailable);
  const [scope, setScope] = useState<Scope>();
  const [basicSocket, setBasicSocket] = useState(false);
  const [command, setCommand] = useState("");
  const commandHistory = useRef<string[]>([]);
  const historyCursor = useRef<{ index: number; draft: string } | undefined>(undefined);
  const [output, setOutput] = useState({ text: "", clipped: false });
  const transcript = useRef<HTMLPreElement>(null);
  const follow = useRef(true);
  const pendingMapOrder = useRef("");
  const [mapReply, setMapReply] = useState<{ order: string; text: string }>();
  const submitted = useRef(false);
  const pendingScope = useRef<{ visit: MapVisit; path: string; confirmed: boolean } | undefined>(undefined);
  const [attempted, setAttempted] = useState<{ visit: MapVisit; address: string }>();
  const [scopeError, setScopeError] = useState<MapVisit>();
  // Refreshes reuse the visit. A home-relative Survey can resolve to a different system.
  const needsScope = !!visit && (readingMap || !!displayed) &&
    (attempted?.visit !== visit || (!!displayed && attempted.address !== displayed.address));
  const ready = phase === "ready" && !needsScope;
  const [announcement, setAnnouncement] = useState({ id: 0, text: "" });
  const [notices, setNotices] = useState<{ id: number; text: string }[]>([]);
  function editCommand(value: string) {
    historyCursor.current = undefined;
    setCommand(value);
  }
  const completion = useCommandCompletion(token, ready, maxBytes, editCommand, scope?.path, endSession);
  const invalidateCompletion = useRef(completion.clear);
  useEffect(() => {
    if (!ticket.current) return;
    const url = new URL("/api/v1/me/console", location.href);
    url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
    function connect(offerScope: boolean) {
      const ws = new WebSocket(url, offerScope ? [scopeProtocol] : []);
      ws.binaryType = "arraybuffer";
      socket.current = ws;
      ws.onopen = () => {
        const unused = ticket.current;
        ticket.current = "";
        if (unused) ws.send(unused);
        setBasicSocket(ws.protocol !== scopeProtocol);
      };
      let freshReply = "";
      let noticeID = 0;
      ws.onmessage = ({ data }) => {
        if (typeof data === "string") {
          freshReply = (freshReply + data).slice(-2049);
          setOutput(previous => {
            const text = previous.text + data;
            return { text: text.slice(-65536), clipped: previous.clipped || text.length > 65536 };
          });
        } else if (data instanceof ArrayBuffer && !data.byteLength) {
          if (pendingMapOrder.current) {
            setMapReply({ order: pendingMapOrder.current, text: freshReply || "The server returned no text." });
            pendingMapOrder.current = "";
          }
          if (pendingScope.current) {
            // Successful cs is silent. Refusals remain in the normal server transcript.
            if (freshReply || !pendingScope.current.confirmed) setScopeError(pendingScope.current.visit);
            pendingScope.current = undefined;
          } else if (submitted.current) notifyComplete();
          submitted.current = false;
          if (freshReply) {
            const text = freshReply.length > 2048 ? "End of reply: " + freshReply.slice(-2048) : freshReply;
            setAnnouncement(previous => ({ id: previous.id + 1, text }));
            freshReply = "";
          }
          setPhase("ready");
        } else if (data instanceof ArrayBuffer && new Uint8Array(data)[0] === 1) {
          const text = new TextDecoder().decode(new Uint8Array(data, 1));
          const notice = { id: ++noticeID, text: text.length > 8192 ? "… " + text.slice(-8192) : text };
          setNotices(previous => [...previous.slice(-7), notice]);
        } else if (ws.protocol === scopeProtocol && data instanceof ArrayBuffer && new Uint8Array(data)[0] === 2) {
          const snapshot = decodeScope(data);
          invalidateCompletion.current();
          setScope(snapshot);
          if (pendingScope.current && snapshot?.boundary === "command") {
            const expected = pendingScope.current.visit.page === "survey" ? "planet" : "star";
            pendingScope.current.confirmed = snapshot.scope === expected && snapshot.path === pendingScope.current.path;
          }
          if (!snapshot) ws.close(4000, "Invalid scope frame");
        } else {
          ws.close(4000, "Unexpected console frame");
        }
      };
      ws.onclose = event => {
        // Browsers can reject an upgrade if a legacy server selects no offered
        // protocol. Only retry the handshake while the ticket is still unsent.
        if (offerScope && event.code === 1006 && ticket.current) {
          connect(false);
          return;
        }
        if (pendingMapOrder.current) {
          setMapReply({ order: pendingMapOrder.current, text: "Disconnected before the reply. This order may have run. Nothing was resent." });
          pendingMapOrder.current = "";
        }
        if (pendingScope.current) {
          setScopeError(pendingScope.current.visit);
          pendingScope.current = undefined;
          submitted.current = false;
        }
        invalidateCompletion.current();
        setScope(undefined);
        setBasicSocket(false);
        ticket.current = "";
        socket.current = null;
        if (event.code === 1008 || event.code === 1001) {
          endSession(submitted.current ? "Command session ended. The last command may have run. Sign in again." :
            "Command session ended or was refused. Sign in again.");
        } else {
          historyCursor.current = undefined;
          setCommand("");
          setPhase(submitted.current ? "uncertain" : "disconnected");
        }
      };
    }
    connect(true);
    return () => {
      const ws = socket.current;
      if (ws) ws.onopen = ws.onmessage = ws.onclose = null;
      socket.current = null;
      ticket.current = "";
      ws?.close();
    };
  }, [ticket, endSession]);
  useEffect(() => {
    if (follow.current && transcript.current) transcript.current.scrollTop = transcript.current.scrollHeight;
  }, [output]);
  const tooLong = new TextEncoder().encode(command).length > maxBytes;
  function onCommandKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    // Some IMEs still report key code 229 on the composition commit.
    if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return;
    completion.inputProps.onKeyDown(event);
    if (event.defaultPrevented || event.shiftKey || event.altKey || event.metaKey) return;

    const previousShortcut = event.ctrlKey && event.key.toLowerCase() === "p";
    const previous = previousShortcut || (!event.ctrlKey && event.key === "ArrowUp");
    if (!previous && (event.ctrlKey || event.key !== "ArrowDown")) return;

    const entries = commandHistory.current;
    const cursor = historyCursor.current;
    const canRecall = entries.length > 0 && (previous || cursor !== undefined);
    if (canRecall || previousShortcut) event.preventDefault();
    if (!canRecall) return;

    completion.clear();
    const position = cursor?.index ?? entries.length;
    const index = previous ? Math.max(0, position - 1) : position + 1;
    const draft = cursor?.draft ?? event.currentTarget.value;
    historyCursor.current = index === entries.length ? undefined : { index, draft };
    setCommand(index === entries.length ? draft : entries[index]);
  }
  function transmit(line: string, mapOrder = "") {
    const ws = socket.current;
    if (!line.trim() || new TextEncoder().encode(line).length > maxBytes || phase !== "ready" ||
        submitted.current || ws?.readyState !== WebSocket.OPEN) return false;
    completion.clear();
    ws.send(line);
    submitted.current = true;
    pendingMapOrder.current = mapOrder;
    if (mapOrder) setMapReply({ order: mapOrder, text: "Waiting for the server…" });
    setPhase("pending");
    return true;
  }
  const enterMap = useEffectEvent((entry: MapVisit) => {
    if (visit !== entry || !displayed || phase !== "ready" || submitted.current) return;
    setAttempted({visit: entry, address: displayed.address});
    setScopeError(undefined);
    if (transmit("cs " + displayed.address)) {
      // A basic socket has only the ordinary cs reply. Negotiated sockets
      // also send an authoritative command snapshot before the completion.
      pendingScope.current = { visit: entry, path: displayed.path, confirmed: socket.current?.protocol !== scopeProtocol };
    } else setScopeError(entry);
  });
  useEffect(() => {
    if (visit && needsScope && displayed && phase === "ready") enterMap(visit);
  }, [visit, needsScope, displayed?.address, displayed?.path, phase]);

  function submitCommand(line: string, mapOrder = "") {
    if (!ready || !transmit(line, mapOrder)) return false;
    setScopeError(undefined);
    return true;
  }
  const place = visit?.page === "survey" ? "planet" : "system";
  const status = (needsScope && phase === "ready") || (visit && pendingScope.current?.visit === visit && phase === "pending")
    ? "Setting command scope to the displayed " + place + "…" : stateText[phase];
  function send(event: FormEvent) {
    event.preventDefault();
    if (submitCommand(command)) {
      commandHistory.current.push(command);
      if (commandHistory.current.length > historyLimit) commandHistory.current.shift();
      editCommand("");
    }
  }
  return <>
    {buildSite && <SectorBuild site={buildSite} token={token} endSession={endSession} close={closeBuild}
      ready={ready && scope?.scope === "planet" && scope.path === buildSite.path} send={submitCommand} />}
    {orders && <MapOrders key={mapPage + ":" + orders.selection.origin + ":" + orders.selection.ship.number +
      ":" + (orders.selection.ship.navigation?.key ?? "")}
      context={orders} token={token} endSession={endSession} ready={ready} status={status} send={submitCommand} />}
    {mapReply && <section className="panel map-order-reply" aria-label="Map order response">
      <h3>{mapReply.order}</h3><pre role="status">{mapReply.text}</pre></section>}
    <section className="panel command-console" aria-labelledby="console-title">
    <div className="chart-heading"><h2 id="console-title">Command console</h2><CommandHelp token={token} endSession={endSession} /></div>
    <p role="status">{status}</p>
    {visit && scopeError === visit && <p role="alert" className="problem">Could not confirm command scope for {displayed?.path.slice(1) || "this " + place}. Check your scope before sending a command.</p>}
    {scope && <ScopeReadout value={scope} />}
    {basicSocket && <p className="note">Scope and AP are unavailable on this connection.</p>}
    {notices.length > 0 && <h3>Game notices</h3>}
    <ul className="console-notices" aria-label="Game notices" aria-live="polite" aria-relevant="additions" aria-atomic="false">
      {notices.map(notice => <li key={notice.id}>{notice.text}</li>)}
    </ul>
    {output.text && <h3 id="console-replies">Server replies</h3>}
    {output.clipped && <small>Showing the most recent output.</small>}
    {output.text && <pre ref={transcript} tabIndex={0} aria-labelledby="console-replies" role="log" aria-live="off"
      onScroll={e => { const el = e.currentTarget; follow.current = el.scrollHeight - el.clientHeight - el.scrollTop < 4; }}>{output.text}</pre>}
    <div className="console-announcer" role="status" aria-label="Latest server reply" aria-live="polite" aria-relevant="additions" aria-atomic="false">
      {announcement.text && <span key={announcement.id}>{announcement.text}</span>}
    </div>
    {tooLong && <p role="alert">Command exceeds the {maxBytes}-byte server limit.</p>}
    <form onSubmit={send} onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget)) completion.clear(); }}>
      <label>GB command<input {...completion.inputProps} value={command} autoComplete="off" maxLength={maxBytes || undefined} spellCheck={false} autoCapitalize="none"
        disabled={phase !== "ready" && phase !== "pending"} onKeyDown={onCommandKeyDown}
        onChange={e => { completion.clear(); editCommand(e.target.value); }} /></label>
      <button disabled={!ready || tooLong || !command.trim()}>Send</button>
      {completion.controls}
    </form>
  </section></>;
}
