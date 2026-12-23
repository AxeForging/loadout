import type { ReviewNotice } from "../api";

const does = {
  runs: { tag: "! runs", tone: "text-danger" },
  allows: { tag: "! allows", tone: "text-danger" },
  removes: { tag: "! removes", tone: "text-danger" },
  sets: { tag: "~ sets", tone: "text-ink-dim" },
};

/** The notices that apply to the person's current choice. */
export function applying(notices: ReviewNotice[], replacing: boolean) {
  return notices.filter((n) => replacing || !n.onlyIfReplaced);
}

/** Those that start something, loosen permissions or take protection away. */
export const alarming = (notices: ReviewNotice[]) => notices.filter((n) => n.does !== "sets");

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
      <ul className="mt-2 space-y-1.5 font-mono text-xs leading-relaxed">
        {notices.map((n, i) => (
          <li key={i} className="grid grid-cols-[5.5rem_1fr] gap-x-3">
            <span className={`whitespace-nowrap ${does[n.does].tone}`}>{does[n.does].tag}</span>
            <span className="min-w-0">
              <span className="break-all text-ink">{n.what}</span>{" "}
              {n.read ? <span className="break-all text-ink">— read it first: {n.read} </span> : null}
              <span className="break-words text-ink-dim">
                — {n.kind} {n.artifact}
                {(n.agents ?? []).length > 0 ? `, in ${n.agents!.join(", ")}` : ""}
              </span>
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
