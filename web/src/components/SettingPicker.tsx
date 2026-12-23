import { useState } from "react";
import type { Setting } from "../api";

const keyOf = (s: Setting) => `${s.agent}/${s.name}`;

// Settings to tick, one by one. Nothing is ticked for you, and what can't be
// shared stays in the list with the reason.
export function SettingPicker({
  label,
  settings,
  busy,
  action,
  onPick,
  children,
}: {
  label: string;
  settings: Setting[];
  busy: boolean;
  /** The button's words for this many ticked. */
  action: (n: number) => string;
  onPick: (keys: string[]) => void;
  children?: React.ReactNode;
}) {
  const [picked, setPicked] = useState(() => settings.filter((s) => s.taken && !s.refused).map(keyOf));
  const first = settings.filter((s) => s.taken && !s.refused).map(keyOf);
  const same = picked.length === first.length && picked.every((k) => first.includes(k));
  const agents = [...new Set(settings.map((s) => s.agent))];
  return (
    <section aria-label={label} className="rounded-lg border border-line p-3">
      <div className="space-y-3">
        {agents.map((agent) => (
          <fieldset key={agent} disabled={busy}>
            <legend className="font-mono text-xs uppercase tracking-[0.14em] text-ink-faint">{agent}</legend>
            <ul className="mt-1">
              {settings
                .filter((s) => s.agent === agent)
                .map((s) => (
                  <li key={keyOf(s)}>
                    <label
                      className={`flex min-h-11 items-start gap-3 rounded-lg px-2 py-2.5 font-mono text-xs leading-relaxed sm:min-h-8 sm:py-1.5 ${
                        s.refused ? "text-ink-faint" : "cursor-pointer text-ink-dim transition-colors hover:bg-surface"
                      }`}
                    >
                      <input
                        type="checkbox"
                        disabled={s.refused !== ""}
                        checked={picked.includes(keyOf(s))}
                        onChange={(e) =>
                          setPicked(e.target.checked ? [...picked, keyOf(s)] : picked.filter((k) => k !== keyOf(s)))
                        }
                        className="mt-0.5 h-4 w-4 flex-none"
                      />
                      <span className="min-w-0 break-words [overflow-wrap:anywhere]">
                        <span className={s.refused ? "" : "text-ink"}>{s.name}</span>
                        {s.refused ? (
                          <>
                            {" — "}
                            <span className="font-sans">can't be shared: {s.refused}</span>
                          </>
                        ) : (
                          <>
                            {": "}
                            {s.value}
                            {s.runs ? " — " : ""}
                            {s.runs ? <span className="font-sans text-danger">runs or allows something</span> : null}
                          </>
                        )}
                      </span>
                    </label>
                  </li>
                ))}
            </ul>
          </fieldset>
        ))}
      </div>
      <div className="mt-3 flex flex-wrap items-end gap-3">
        {children}
        <button
          type="button"
          disabled={busy || picked.length === 0 || same}
          onClick={() => onPick(picked)}
          className="btn-ember !py-1.5 text-xs"
        >
          {action(picked.length)}
        </button>
      </div>
    </section>
  );
}
