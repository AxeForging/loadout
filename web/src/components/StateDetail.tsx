import { word } from "../word";
import { useQuery } from "@tanstack/react-query";
import { api } from "../api";
import { DiffView, type DiffLegend } from "./DiffView";
import { LoadError } from "./LoadError";
import { StateBadge, stateOf } from "./StateBadge";

// What applying would do with one item on one agent, in a sentence — the
// answer to "what happens if I press this?" before anyone presses anything.
const outcome: Record<string, string> = {
  missing: "Applying installs it. Nothing of yours is replaced.",
  "drifted-store": "Applying replaces the installed copy with your store's version (a snapshot is taken first).",
  "drifted-local": "Applying keeps your version. It is only replaced if you tick “overwrite” in the review.",
  conflict: "Applying keeps the file exactly as it is. It is only replaced if you tick “overwrite” in the review.",
};

const what: Record<string, string> = {
  missing: "This is in your store but not in this agent yet.",
  "drifted-store": "Your store has a newer version than the copy installed here.",
  "drifted-local": "You changed the installed copy by hand; your store still has the old text.",
  conflict:
    "This file differs from your store and loadout will not guess: either you edited it and the store changed too, or it is a file of your own that was here before loadout.",
};

const legends: Record<string, DiffLegend> = {
  missing: { minus: "installed now (nothing)", plus: "what will be installed" },
  "drifted-store": { minus: "installed now", plus: "your store's newer version" },
  "drifted-local": { minus: "your installed copy — kept", plus: "your store's version — not applied" },
  conflict: { minus: "the file on this machine — kept", plus: "your store's version — not applied" },
};

// One item on one agent: the state in plain words, what applying does, the
// exact diff, and (for hand edits) how to keep the edit for good.
export function StateDetail({
  artifact,
  agent,
  state,
  onClose,
}: {
  artifact: string;
  agent: string;
  state: string;
  onClose: () => void;
}) {
  const diff = useQuery({
    queryKey: ["diff", { artifact, agent }],
    queryFn: () => api.diff({ artifact, agent }),
  });
  const s = stateOf(state);
  // A settings file has values of several owners: there is no file to adopt.
  const yours = state === "drifted-local" && !(diff.data ?? []).some((d) => d.shared);

  return (
    <section
      aria-label={`${artifact} on ${agent}`}
      className="rise overflow-hidden rounded-2xl border border-line-strong bg-surface/70"
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-line px-4 py-2.5">
        <h2 className="min-w-0 break-all font-mono text-sm font-medium text-ink">
          {artifact} <span className="text-ink-faint">on</span> {agent}
        </h2>
        <StateBadge state={state} />
        <button type="button" onClick={onClose} className="btn-ghost ml-auto !px-2.5 !py-1 text-xs">
          Close
        </button>
      </div>
      <div className="space-y-3 px-4 py-3">
        <p className="max-w-[75ch] text-sm leading-relaxed text-ink-dim">
          {what[state] ?? s.meaning} <span className="text-ink">{outcome[state] ?? ""}</span>
        </p>
        {diff.isLoading ? (
          <p className="font-mono text-xs text-ink-faint">Comparing…</p>
        ) : diff.isError ? (
          <LoadError what="the comparison" error={diff.error} onRetry={() => void diff.refetch()} />
        ) : (diff.data ?? []).length === 0 ? (
          <p className="text-sm text-ink-dim">
            No line-by-line difference to show — this item is merged into a settings file rather than
            written as a file of its own.
          </p>
        ) : (
          (diff.data ?? []).map((d, i) => (
            <div key={i}>
              <p className="mb-1.5 break-all font-mono text-xs text-ink-faint">{d.relPath}</p>
              <DiffView diff={d.diff} legend={legends[d.shared && !d.held ? "drifted-store" : state]} />
            </div>
          ))
        )}
        {yours ? (
          <p className="max-w-[75ch] text-xs leading-relaxed text-ink-dim">
            Want your version to become the store's, so every agent gets it? In a terminal:{" "}
            <code className="break-all font-mono text-ink">
              loadout adopt {word(artifact)} --agent {word(agent)}
            </code>
          </p>
        ) : null}
      </div>
    </section>
  );
}
