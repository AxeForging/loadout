import type { Ask, ReviewNotice } from "../api";
import { RunFiles } from "./RunFiles";

const does = {
  runs: { tag: "! runs", tone: "text-danger" },
  allows: { tag: "! allows", tone: "text-danger" },
  removes: { tag: "! removes", tone: "text-danger" },
  unknown: { tag: "? unknown", tone: "text-danger" },
  sets: { tag: "~ sets", tone: "text-ink-dim" },
};

/** The notices that apply to the person's current choice. */
export function applying(notices: ReviewNotice[], replacing: boolean) {
  return notices.filter((n) => replacing || !n.onlyIfReplaced);
}

/** Those that start something, loosen permissions or take protection away. */
export const alarming = (notices: ReviewNotice[]) => notices.filter((n) => n.does !== "sets");

function NoticeLines({ notices }: { notices: ReviewNotice[] }) {
  return (
    <ul className="mt-2 space-y-1.5 font-mono text-xs leading-relaxed">
      {notices.map((n, i) => (
        <li key={i} className="grid grid-cols-[5.5rem_1fr] gap-x-3">
          <span className={`whitespace-nowrap ${does[n.does].tone}`}>{does[n.does].tag}</span>
          <span className="min-w-0">
            <span className="break-all text-ink">{n.what}</span>{" "}
            <span className="break-words text-ink-dim">
              — {n.kind} {n.artifact}
              {(n.agents ?? []).length > 0 ? `, in ${n.agents!.join(", ")}` : ""}
            </span>
            <RunFiles files={n.files} />
          </span>
        </li>
      ))}
    </ul>
  );
}

// What needs a yes of its own: one box per item, none ticked for you, with
// everything it runs or loosens right under it.
export function Asks({ asks, allowed, onChange }: { asks: Ask[]; allowed: string[]; onChange: (ids: string[]) => void }) {
  if (asks.length === 0) return null;
  return (
    <section aria-label="Needs its own yes" className="rounded-lg border border-danger p-3">
      <h3 className="text-sm font-medium text-danger">These run something, loosen permissions or take protection away — tick the ones you want</h3>
      <p className="mt-1 text-xs leading-relaxed text-ink-dim">
        What you don't tick is left out. Your yes counts for exactly what is shown, on this machine.
      </p>
      <ul className="mt-2 divide-y divide-line">
        {asks.map((a) => (
          <li key={a.artifact} className="py-2.5">
            <label className="flex cursor-pointer items-start gap-3 text-sm text-ink">
              <input
                type="checkbox"
                checked={allowed.includes(a.artifact)}
                onChange={(e) =>
                  onChange(e.target.checked ? [...allowed, a.artifact] : allowed.filter((id) => id !== a.artifact))
                }
                className="mt-0.5 h-4 w-4 flex-none"
              />
              <span className="min-w-0 break-words">
                Install {a.kind} <span className="font-medium">{a.artifact}</span> in {a.agents.join(", ")}
                {a.again ? <>{" "}<span className="text-warn">— changed since your last yes</span></> : null}
              </span>
            </label>
            <div className="pl-7">
              <NoticeLines notices={a.review} />
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}

// What a change lets run or allows, in full: it is the reason to say no, so
// it is never folded away or cut off.
export function WhatRuns({ notices, done = false }: { notices: ReviewNotice[]; done?: boolean }) {
  if (notices.length === 0) return null;
  const alarm = alarming(notices).length > 0;
  return (
    <section
      aria-label="What this can run or allow"
      className={`rounded-lg border p-3 ${alarm ? "border-danger" : "border-line"}`}
    >
      <h3 className={`text-sm font-medium ${alarm ? "text-danger" : "text-ink-dim"}`}>
        {!alarm
          ? "Settings this changes"
          : done
            ? "What this can run or allow once it is in your agents"
            : "What this can run or allow — check it before you agree"}
      </h3>
      <NoticeLines notices={notices} />
    </section>
  );
}
