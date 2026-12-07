import { useEffect, useRef, useState, type FormEvent, type RefObject } from "react";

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

export function CommandConsole({ ticket, endSession, maxBytes, unavailable }: { unavailable: ConsoleUnavailable; ticket: RefObject<string>; maxBytes: number; endSession: (reason: string) => void }) {
  const socket = useRef<WebSocket | null>(null);
  const [phase, setPhase] = useState<Phase>(ticket.current ? "connecting" : unavailable);
  const [command, setCommand] = useState("");
  const [output, setOutput] = useState({ text: "", clipped: false });
  const transcript = useRef<HTMLPreElement>(null);
  const follow = useRef(true);
  const submitted = useRef(false);
  const [announcement, setAnnouncement] = useState({ id: 0, text: "" });
  const [notices, setNotices] = useState<{ id: number; text: string }[]>([]);
  useEffect(() => {
    if (!ticket.current) return;
    const url = new URL("/api/v1/me/console", location.href);
    url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(url);
    ws.binaryType = "arraybuffer";
    socket.current = ws;
    ws.onopen = () => {
      if (ticket.current) ws.send(ticket.current);
      ticket.current = "";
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
      } else {
        ws.close(4000, "Unexpected console frame");
      }
    };
    ws.onclose = event => {
      ticket.current = "";
      socket.current = null;
      if (event.code === 1008 || event.code === 1001) {
        endSession(submitted.current ? "Command session ended. The last command may have run. Sign in again." :
          "Command session ended or was refused. Sign in again.");
      } else {
        setCommand("");
        setPhase(submitted.current ? "uncertain" : "disconnected");
      }
    };
    return () => {
      ws.onopen = ws.onmessage = ws.onclose = null;
      socket.current = null;
      ticket.current = "";
      ws.close();
    };
  }, [ticket, endSession]);
  useEffect(() => {
    if (follow.current && transcript.current) transcript.current.scrollTop = transcript.current.scrollHeight;
  }, [output]);
  const tooLong = new TextEncoder().encode(command).length > maxBytes;
  function send(event: FormEvent) {
    event.preventDefault();
    const ws = socket.current;
    if (tooLong || !command.trim() || phase !== "ready" || submitted.current || ws?.readyState !== WebSocket.OPEN) return;
    ws.send(command);
    submitted.current = true;
    setPhase("pending");
    setCommand("");
  }
  return <section className="panel command-console" aria-labelledby="console-title">
    <h2 id="console-title">Command console</h2>
    <p role="status">{stateText[phase]}</p>
    {output.text && <h3 id="console-replies">Server replies</h3>}
    {output.clipped && <small>Showing the most recent output.</small>}
    {output.text && <pre ref={transcript} tabIndex={0} aria-labelledby="console-replies" role="log" aria-live="off"
      onScroll={e => { const el = e.currentTarget; follow.current = el.scrollHeight - el.clientHeight - el.scrollTop < 4; }}>{output.text}</pre>}
    <div className="console-announcer" role="status" aria-label="Latest server reply" aria-live="polite" aria-relevant="additions" aria-atomic="false">
      {announcement.text && <span key={announcement.id}>{announcement.text}</span>}
    </div>
    {notices.length > 0 && <h3>Game notices</h3>}
    <ul className="console-notices" aria-label="Game notices" aria-live="polite" aria-relevant="additions" aria-atomic="false">
      {notices.map(notice => <li key={notice.id}>{notice.text}</li>)}
    </ul>
    {tooLong && <p role="alert">Command exceeds the {maxBytes}-byte server limit.</p>}
    <form onSubmit={send}>
      <label>GB command<input value={command} autoComplete="off" maxLength={maxBytes || undefined} spellCheck={false} autoCapitalize="none"
        disabled={phase !== "ready" && phase !== "pending"} onChange={e => setCommand(e.target.value)} /></label>
      <button disabled={phase !== "ready" || tooLong || !command.trim()}>Send</button>
    </form>
  </section>;
}
