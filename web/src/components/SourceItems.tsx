import { useState } from "react";
import type { LeftOut, Setting, SourceCheck, SourceItem } from "../api";
import { Needs } from "./Needs";
import { RunFiles } from "./RunFiles";
import { SettingPicker } from "./SettingPicker";

const states: Record<SourceItem["state"], { text: string; tone: string }> = {
  "update-ready": { text: "update ready", tone: "text-drift" },
  "kept-back": { text: "kept back: you said no to the version in the repo", tone: "text-ink-dim" },
  removed: { text: "removed from the repo, your copy stays", tone: "text-ink-dim" },
  "not-at-pin": { text: "not in the version you hold, your copy stays", tone: "text-ink-dim" },
  unreadable: { text: "the version in the repo can't be used, yours stays", tone: "text-danger" },
  "up-to-date": { text: "up to date", tone: "text-sync" },
};

const offers: Partial<Record<LeftOut["reason"], string>> = {
  new: "new in the repo",
  "kept-back": "kept back: you said no to this version",
  "not-taken": "in the repo, you don't have it",
};

/** Left-out things a person can take right here; the others are only named. */
export const canTake = (l: LeftOut) => offers[l.reason] !== undefined;

// Buttons under the text on a phone, in one column at the right edge otherwise.
const rowLayout = "flex flex-col items-start gap-1.5 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-4";
const buttonsLayout = "flex shrink-0 flex-wrap gap-2 empty:hidden sm:justify-end";

const kindWord: Partial<Record<LeftOut["kind"], string>> = {
  command: "command",
  instruction: "instruction",
  settings: "settings",
  hook: "hook",
  mcp: "MCP server",
};
const Kind = ({ kind }: { kind: LeftOut["kind"] }) =>
  kindWord[kind] ? <span className="text-ink-faint">{kindWord[kind]} </span> : null;

export type ItemActions = {
  busy: boolean;
  onTake: (item: string) => void;
  onKeepBack: (item: string) => void;
  onUndo: (item: string) => void;
  /** Takes these settings of a settings item, instead of an earlier choice. */
  onSettings: (item: string, settings: string[]) => void;
};

/** Every item of one repo you have or could take, with what you can do about it. */
export function SourceItems({ check, busy, onTake, onKeepBack, onUndo, onSettings }: { check: SourceCheck } & ItemActions) {
  const button = (label: string, item: string, act: (item: string) => void) => (
    <button
      type="button"
      disabled={busy}
      onClick={() => act(item)}
      aria-label={`${label}: ${item}`}
      className="btn-ghost !px-2 !py-0.5 text-xs"
    >
      {label}
    </button>
  );
  const [choosing, setChoosing] = useState("");
  // Two kinds may share a name in the repo; then the kind says which is meant.
  const typed = (l: LeftOut) =>
    [...check.leftOut, ...check.items].filter((o) => o.name === l.name).length > 1 ? `${l.kind}/${l.name}` : l.name;
  const choose = (item: string) => (
    <button
      type="button"
      aria-expanded={choosing === item}
      aria-label={`Choose settings: ${item}`}
      onClick={() => setChoosing(choosing === item ? "" : item)}
      className="btn-ghost !px-2 !py-0.5 text-xs"
    >
      Choose settings
    </button>
  );
  const picker = (item: string, settings: Setting[]) =>
    choosing === item ? (
      <div className="basis-full sm:pt-1">
        <SettingPicker
          label={`Settings in ${item}`}
          settings={settings}
          busy={busy}
          action={(n) => `Take ${n} into my store`}
          onPick={(keys) => {
            onSettings(item, keys);
            setChoosing("");
          }}
        />
      </div>
    ) : null;
  const untaken = (it: SourceItem) => it.settings.filter((s) => !s.taken && !s.refused).map((s) => s.name);
  const row = (it: SourceItem) => (
    <li key={it.id} className={rowLayout}>
      <span className="min-w-0 break-words sm:flex-1">
        <Kind kind={it.kind} />
        <span className="text-ink">{it.id}</span>
        {it.name !== it.id ? <span className="text-ink-faint"> ({it.name} in the repo)</span> : null} —{" "}
        <span className={states[it.state].tone}>{states[it.state].text}</span>
        {it.edited ? <span className="text-drift">; you edited it, yours is kept</span> : null}
        {it.message ? <span className="text-ink-dim"> · {it.message}</span> : null}
        {it.problem ? (
          <span className="text-danger">
            {" "}
            · {it.state === "unreadable" ? "" : "agents may not load it: "}
            {it.problem}
          </span>
        ) : null}
        {untaken(it).length > 0 ? (
          <span className="text-ink-dim"> · also has {untaken(it).join(", ")}, which you don't take</span>
        ) : null}
        <Needs needs={it.needs} />
      </span>
      <span className={buttonsLayout}>
      {!check.held && (it.state === "update-ready" || it.state === "kept-back")
        ? button(it.state === "kept-back" ? "Take it after all" : "Take", it.id, onTake)
        : null}
      {!check.held && it.state === "update-ready" ? button("Keep back", it.id, onKeepBack) : null}
      {it.previous ? button("Go back", it.id, onUndo) : null}
      {!check.held && it.settings.length > 0 ? choose(it.id) : null}
      </span>
      {picker(it.id, it.settings)}
    </li>
  );

  const quiet = check.items.filter((it) => it.state === "up-to-date" && !it.edited && !it.problem && untaken(it).length === 0 && it.needs.every((n) => n.set));
  const telling = check.items.filter((it) => !quiet.includes(it));
  const open = check.leftOut.filter(canTake);
  if (check.items.length + open.length === 0) return null;
  return (
    <div className="space-y-2 font-mono text-xs text-ink-dim">
      {telling.length + open.length > 0 ? (
        <ul aria-label={`Items of ${check.name}`} className="space-y-1.5">
          {telling.map(row)}
          {open.map((l) => (
            <li key={`left-${l.kind}-${l.name}`} className={rowLayout}>
              <span className="min-w-0 break-words sm:flex-1">
                <Kind kind={l.kind} />
                <span className="text-ink">{l.name}</span> — {offers[l.reason]}
                {l.review.map((n) => (
                  <span key={n.what} className="block break-all text-danger">
                    ! {n.what}
                    <RunFiles files={n.files} />
                  </span>
                ))}
                <Needs needs={l.needs} />
              </span>
              <span className={buttonsLayout}>
              {check.held ? null : l.kind === "settings" ? choose(typed(l)) : button("Take", typed(l), onTake)}
              {!check.held && l.reason === "new" ? button("Keep back", typed(l), onKeepBack) : null}
              </span>
              {picker(typed(l), l.settings)}
            </li>
          ))}
        </ul>
      ) : null}
      {quiet.length > 0 ? (
        <details>
          <summary className="cursor-pointer text-ink-faint hover:text-ink">
            {quiet.length} {quiet.length === 1 ? "item" : "items"} up to date
          </summary>
          <ul aria-label={`Up to date from ${check.name}`} className="mt-1.5 space-y-1.5">
            {quiet.map(row)}
          </ul>
        </details>
      ) : null}
    </div>
  );
}
