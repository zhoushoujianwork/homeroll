import { useLayoutEffect, useRef, useState } from "react";
import { loadLastCommand, paletteResults, rememberCommand } from "./paletteCommands";
import { formatShortcutForPlatform, type ShortcutCommand } from "./shortcuts";
import "./commandPalette.css";

interface Props {
  english: boolean;
  showAI: boolean;
  onRun: (command: ShortcutCommand) => void;
  onClose: () => void;
}

export function CommandPalette({ english, showAI, onRun, onClose }: Props) {
  const [last] = useState(loadLastCommand);
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const dialog = useRef<HTMLDialogElement>(null);
  const selected = useRef<HTMLLIElement>(null);
  const results = paletteResults(query, last, showAI);
  const title = english ? "Command palette" : "命令面板";

  useLayoutEffect(() => {
    const el = dialog.current!;
    el.showModal();
    el.querySelector("input")?.focus();
    return () => el.close();
  }, []);

  useLayoutEffect(() => {
    selected.current?.scrollIntoView({ block: "nearest" });
  }, [index, query]);

  function dismiss() {
    dialog.current?.close();
    onClose();
  }

  function execute(i: number) {
    const item = results[i];
    if (!item) return;
    dismiss();
    onRun(item.command);
    rememberCommand(item.id);
  }

  return (
    <dialog
      className="command-palette"
      ref={dialog}
      aria-label={title}
      onCancel={dismiss}
      onClick={event => { if (event.target === event.currentTarget) dismiss(); }}
      onKeyDown={event => {
        if (event.nativeEvent.isComposing || event.keyCode === 229) {
          event.stopPropagation();
          return;
        }
        const mod = event.metaKey || event.ctrlKey;
        if (event.key === "Escape" || (mod && event.key.toLowerCase() === "w")) {
          dismiss();
        } else if (mod || event.altKey || event.shiftKey) {
          return;
        } else if (event.key === "Enter" && event.target instanceof HTMLInputElement) {
          execute(index);
        } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
          const count = results.length;
          if (count) setIndex((index + (event.key === "ArrowDown" ? 1 : -1) + count) % count);
        } else {
          return;
        }
        event.preventDefault();
        event.stopPropagation();
      }}
    >
      <header>
        <span aria-hidden="true">›</span>
        <input
          role="combobox"
          aria-label={title}
          aria-controls="palette-results"
          aria-expanded="true"
          aria-activedescendant={results[index] && "palette-" + results[index].id}
          placeholder={english ? "Search commands…" : "搜索命令…"}
          value={query}
          onChange={e => { setQuery(e.target.value); setIndex(0); }}
        />
        <button type="button" aria-label={english ? "Close" : "关闭"} onClick={dismiss}>Esc</button>
      </header>
      <ul id="palette-results" role="listbox" aria-label={title}>
        {results.map((item, i) => (
          <li
            key={item.id}
            id={"palette-" + item.id}
            role="option"
            aria-selected={index === i}
            ref={index === i ? selected : null}
            onClick={() => execute(i)}
          >
            {english ? item.en : item.zh}
            {!query.trim() && last === item.id && <small>{english ? "Last used" : "上次使用"}</small>}
            <kbd>{formatShortcutForPlatform(item.keys)}</kbd>
          </li>
        ))}
      </ul>
      {!results.length && <p role="status">{english ? "No matching commands" : "没有匹配的命令"}</p>}
    </dialog>
  );
}
