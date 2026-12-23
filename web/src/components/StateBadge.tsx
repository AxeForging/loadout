// Sync-state encoding: every state gets a color AND a distinct marker glyph,
// so state is never communicated by color alone (checklist, not traffic lights).
//
// The words are the UI's vocabulary — one plain label per state, used
// everywhere (overview, matrix, store, dock). The CLI's own id stays the key
// and shows in the tooltip, so `loadout status` output still maps 1:1.
// `next` is the three-word answer to "so what do I do?", shown beside the
// label wherever there is no room for `meaning`.
type StateSpec = { color: string; mark: string; dim: string; label: string; meaning: string; next?: string };

export const stateSpec: Record<string, StateSpec> = {
  "in-sync": {
    color: "text-sync",
    mark: "■",
    dim: "bg-sync",
    label: "up to date",
    meaning: "Installed, and identical to your store.",
  },
  unrecorded: {
    color: "text-sync",
    mark: "▣",
    dim: "bg-sync",
    label: "already there",
    meaning: "Identical to your store, but loadout has no record of putting it there. The next review or sync makes one.",
  },
  missing: {
    color: "text-warn",
    mark: "□",
    dim: "bg-warn",
    label: "not installed",
    meaning: "In your store, not in this agent yet. Applying installs it.",
    next: "review to install",
  },
  "drifted-local": {
    color: "text-warn",
    mark: "◧",
    dim: "bg-warn",
    label: "edited here",
    meaning: "You changed the installed copy by hand. Applying keeps your version — it is not overwritten.",
    next: "your edit is kept",
  },
  "drifted-store": {
    color: "text-drift",
    mark: "◨",
    dim: "bg-drift",
    label: "update ready",
    meaning: "Your store has a newer version. Applying updates the installed copy.",
    next: "review to update",
  },
  conflict: {
    color: "text-danger",
    mark: "✕",
    dim: "bg-danger",
    label: "conflict",
    meaning:
      "Changed here and in your store — or a file of your own was already in that place. Kept exactly as it is until you decide.",
    next: "yours is kept — you decide",
  },
  "n/a": {
    color: "text-ink-faint",
    mark: "·",
    dim: "bg-ink-faint",
    label: "not supported",
    meaning: "This agent has no place for this kind of item.",
  },
};

// Most urgent first — the order people should look at things.
export const stateOrder = ["conflict", "drifted-local", "drifted-store", "missing", "unrecorded", "in-sync"];

// States where something differs between the store and an agent.
export const needsAttention = (state: string) => !["in-sync", "unrecorded", "n/a"].includes(state);

export function stateOf(state: string): StateSpec {
  return stateSpec[state] ?? { color: "text-ink-dim", mark: "■", dim: "bg-ink-dim", label: state, meaning: "" };
}

export function StateBadge({ state }: { state: string }) {
  const s = stateOf(state);
  return (
    <span
      className={`inline-flex items-center gap-1.5 whitespace-nowrap font-mono text-xs ${s.color}`}
      title={s.meaning ? `${s.meaning} (CLI: ${state})` : state}
    >
      <span aria-hidden className="text-[10px] leading-none">
        {s.mark}
      </span>
      {s.label}
    </span>
  );
}

// Artifact kinds get small stamped glyphs, like markings on gear.
const kindPaths: Record<string, string> = {
  skill: "M6 1 L7.4 4.6 L11 6 L7.4 7.4 L6 11 L4.6 7.4 L1 6 L4.6 4.6 Z", // spark
  instruction: "M1 2.5 H11 M1 6 H8.5 M1 9.5 H10", // ruled lines
  command: "M2 2.5 L6 6 L2 9.5 M7 9.5 H11", // prompt chevron
  hook: "M8.5 1 V6 A3 3 0 0 1 2.5 6 V4.5", // J-hook
  settings: "M1 4 H11 M1 8 H11 M4 2.5 V5.5 M8 6.5 V9.5", // slider rails
  mcp: "M6 1.5 V4 M6 8 V10.5 M1.5 6 H4 M8 6 H10.5 M6 4 A2 2 0 1 1 6 8 A2 2 0 1 1 6 4", // socket node
};

export function KindGlyph({ kind, className = "" }: { kind: string; className?: string }) {
  const d = kindPaths[kind];
  if (!d)
    return (
      <svg viewBox="0 0 12 12" className={`h-3 w-3 ${className}`} aria-hidden>
        <rect x="2" y="2" width="8" height="8" fill="none" stroke="currentColor" />
      </svg>
    );
  return (
    <svg viewBox="0 0 12 12" className={`h-3 w-3 ${className}`} aria-hidden>
      <path
        d={d}
        fill={kind === "skill" ? "currentColor" : "none"}
        stroke="currentColor"
        strokeWidth="1.2"
        strokeLinecap="square"
      />
    </svg>
  );
}

export function KindTag({ kind }: { kind: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 rounded-lg border border-line px-1.5 py-0.5 font-mono text-xs text-ink-dim">
      <KindGlyph kind={kind} className="text-ink-faint" />
      {kind}
    </span>
  );
}
