import { useEffect, useId, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { isBrowserCompletion } from "../../shared/validators.js";
import { commandEdit, complete, insertCompletion, type Choice, type Edit } from "./command-completion";

type Menu = { line: string; edit: Edit; choices: Choice[] };
const visibleChoices = 20;

export function useCommandCompletion(token: RefObject<string>, enabled: boolean, maxBytes: number,
  setCommand: (line: string) => void, scope: string | undefined, endSession: (message: string) => void) {
  const input = useRef<HTMLInputElement>(null);
  const listID = useId();
  const request = useRef<{ controller: AbortController; caret: number } | null>(null);
  const [menu, setMenu] = useState<Menu>();
  const [active, setActive] = useState(-1);
  const [status, setStatus] = useState("");
  const [busy, setBusy] = useState(false);

  function clear() {
    request.current?.controller.abort();
    request.current = null;
    setBusy(false);
    setMenu(undefined);
    setActive(-1);
    setStatus("");
  }

  useEffect(() => () => request.current?.controller.abort(), []);

  function choose(result: Menu, choice: Choice) {
    const field = input.current;
    if (field?.value !== result.line) return;
    clear();
    const next = insertCompletion(result.line, result.edit, choice.value);
    if (maxBytes && new TextEncoder().encode(next.line).length > maxBytes) {
      setStatus("Completion exceeds the command limit.");
      return;
    }
    setCommand(next.line);
    field.focus();
    requestAnimationFrame(() => {
      if (field.value === next.line) field.setSelectionRange(next.caret, next.caret);
    });
  }

  async function open() {
    const field = input.current;
    if (!enabled || !field || !token.current || request.current) return;
    const line = field.value;
    const caret = field.selectionStart ?? line.length;
    if (field.selectionEnd !== caret) return;
    const edit = commandEdit(line, caret);
    const controller = new AbortController();
    const credential = token.current;
    const pending = { controller, caret };
    request.current = pending;
    setBusy(true);
    setMenu(undefined);
    setActive(-1);
    setStatus("Loading completions…");
    const stillCurrent = () => request.current === pending && token.current === credential &&
      input.current === field && field.value === line && field.selectionStart === caret && field.selectionEnd === caret;
    const deadline = window.setTimeout(() => controller.abort(), 1500);
    try {
      const response = await fetch("/api/v1/me/completion", {
        signal: controller.signal, cache: "no-store", credentials: "omit", redirect: "error", referrerPolicy: "no-referrer",
        headers: { Authorization: "Bearer " + credential },
      });
      if (!stillCurrent()) return;
      if (response.status === 401) {
        endSession("Session expired or revoked. Sign in again.");
        return;
      }
      if (!response.ok) throw new Error();
      const projection: unknown = await response.json();
      if (!stillCurrent()) return;
      if (!isBrowserCompletion(projection)) throw new Error();
      if (scope !== undefined && projection.path !== scope) {
        setStatus("Command scope changed. Try again after the console updates.");
        return;
      }
      const { choices, hint, partial } = complete(projection, edit);
      const result = { line, edit, choices: choices.slice(0, visibleChoices) };
      if (choices.length === 1 && !partial) {
        choose(result, choices[0]);
        return;
      }
      setMenu(choices.length ? result : undefined);
      const more = choices.length > visibleChoices;
      const count = choices.length ? `${result.choices.length} suggestions.${more ? " Type a narrower prefix or enter a value." : ""}` : "";
      setStatus([count, hint || (!choices.length ? "No suggestions." : ""), partial ? "Some entities were omitted. You can enter a known value." : ""].filter(Boolean).join(" "));
    } catch {
      if (stillCurrent()) setStatus("Completion unavailable.");
    } finally {
      window.clearTimeout(deadline);
      if (request.current === pending) {
        request.current = null;
        setBusy(false);
      }
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || !enabled) return;
    if (event.key === "Escape" && (menu || busy || status)) {
      event.preventDefault();
      clear();
    } else if (event.key === "Tab" && !event.shiftKey && !event.ctrlKey && !event.altKey && !event.metaKey && !menu && !busy && !status) {
      event.preventDefault();
      void open();
    } else if (event.ctrlKey && !event.altKey && !event.metaKey && event.code === "Space") {
      event.preventDefault();
      void open();
    } else if (menu && !event.shiftKey && !event.ctrlKey && !event.altKey && !event.metaKey &&
      (event.key === "ArrowDown" || event.key === "ArrowUp")) {
      event.preventDefault();
      const step = event.key === "ArrowDown" ? 1 : -1;
      const next = active < 0 ? (step > 0 ? 0 : menu.choices.length - 1) : (active + step + menu.choices.length) % menu.choices.length;
      setActive(next);
      document.getElementById(listID + "-" + next)?.scrollIntoView({ block: "nearest" });
    } else if (event.key === "Enter" && (busy || menu)) {
      event.preventDefault();
      if (menu && active >= 0) choose(menu, menu.choices[active]);
    }
  }

  return {
    clear,
    inputProps: {
      ref: input, role: "combobox", "aria-autocomplete": "list" as const, "aria-expanded": !!menu,
      "aria-controls": menu ? listID : undefined, "aria-describedby": listID + "-keys",
      "aria-activedescendant": menu && active >= 0 ? listID + "-" + active : undefined,
      onKeyDown, onSelect: () => {
        const caret = request.current?.caret ?? (menu && menu.edit.start + menu.edit.prefix.length);
        if (caret !== undefined && (input.current?.selectionStart !== caret || input.current.selectionEnd !== caret)) clear();
      },
    },
    controls: <>
      <button type="button" className="secondary" disabled={!enabled || busy} onClick={() => {
        input.current?.focus();
        void open();
      }}>Complete</button>
      <div className="console-completion-results"><small id={listID + "-keys"}>Tab or Ctrl+Space for suggestions. Shift+Tab moves to the previous control. Use Up/Down outside the suggestions, or Ctrl+P, for command history.</small>
      {menu && <ul className="console-completions" role="listbox" aria-label="Command completions" id={listID}>
        {menu.choices.map((choice, index) => <li key={choice.value} id={listID + "-" + index} role="option" aria-selected={index === active}
          onPointerDown={event => event.preventDefault()} onClick={() => choose(menu, choice)}>
          <code>{choice.value}</code>{choice.label && <small>{choice.label}</small>}
        </li>)}
      </ul>}
      <p className="console-completion-status" role="status">{status}</p></div>
    </>,
  };
}
