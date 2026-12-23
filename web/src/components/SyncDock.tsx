import { word } from "../word";
import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Change, type Diff, type SyncPlan, type Todo } from "../api";
import { BrokenItems } from "./BrokenItems";
import { SettingChoices, SettingLines } from "./SettingChoices";
import { Asks, WhatRuns, alarming, applying } from "./WhatRuns";
import { NotForEveryone } from "./NotForEveryone";
import { DiffView, type DiffLegend } from "./DiffView";

const plural = (n: number, one: string, many = one + "s") => `${n} ${n === 1 ? one : many}`;

// A kept file is either a hand edit of something loadout installed
// ("overwrite-local") or a file that was there before loadout and is simply
// in the way.
const isOwnEdit = (c: Change) => c.op === "overwrite-local";
const isKept = (c: Change) => c.op === "overwrite-local" || c.op === "conflict";

const writeLegend: DiffLegend = { minus: "installed now", plus: "what will be written" };
const keptLegend: DiffLegend = { minus: "your file — kept", plus: "your store's version — not applied" };
const overwriteLegend: DiffLegend = { minus: "your file — WILL BE REPLACED", plus: "what will be written" };

// The expanded body of a review row: the exact diff behind it.
function RowDiff({ loading, diffs, legend }: { loading: boolean; diffs: Diff[]; legend: DiffLegend }) {
  if (loading) {
    return <p className="px-1 py-2 font-mono text-xs text-ink-dim">Comparing…</p>;
  }
  if (diffs.length === 0) {
    return (
      <p className="px-1 py-2 text-xs text-ink-dim">
        No line-by-line difference to show — this one is merged into a settings file, or the file is
        already identical.
      </p>
    );
  }
  return (
    <div className="mb-2 mt-1 space-y-2 px-1">
      {diffs.map((d, i) => (
        <div key={i}>
          <p className="mb-1 break-all font-mono text-xs text-ink-dim">{d.relPath}</p>
          <DiffView diff={d.diff} legend={legend} />
        </div>
      ))}
    </div>
  );
}

// One reviewable row: one item and one thing happening to it, on however
// many agents. Twenty-two "update X on agent Y" lines become six items, each
// naming its agents — the same change is checked once, not once per agent.
type Group = { key: string; artifact: string; tag: string; tone: string; legend: DiffLegend; entries: Change[] };

function groupBy(
  list: Change[],
  section: string,
  spec: (c: Change) => { tag: string; tone: string; legend: DiffLegend },
): Group[] {
  const groups = new Map<string, Group>();
  for (const c of list) {
    const { tag, tone, legend } = spec(c);
    const key = `${section}|${c.artifact}|${tag}`;
    const g = groups.get(key) ?? { key, artifact: c.artifact, tag, tone, legend, entries: [] };
    g.entries.push(c);
    groups.set(key, g);
  }
  return [...groups.values()];
}

// Which row is open, and which of its agents is being compared.
type OpenRow = { key: string; artifact: string; agent: string };

const READY = ["missing", "drifted-store"];

// The gated-sync ritual, docked at the bottom of every page: a persistent
// pending indicator → explicit review (plan + token) → explicit write.
// Before anything is written the person sees what changes, where, and —
// first, never below the fold — what happens to files they edited.
export function SyncDock() {
  const queryClient = useQueryClient();
  const [plan, setPlan] = useState<SyncPlan | null>(null);
  const [done, setDone] = useState<{ written: number; kept: number; replaced: number; held: Change[]; waiting: string[]; todos: Todo[] } | null>(null);
  const [overwrite, setOverwrite] = useState(false);
  // The items that run something and got their own yes, for this plan only.
  const [allowed, setAllowed] = useState<string[]>([]);
  // Whose value counts for a setting, as "setting=item". Each answer makes a
  // new plan, so what is shown is always what would be written.
  const [uses, setUses] = useState<string[]>([]);
  const [openRow, setOpenRow] = useState<OpenRow | null>(null);

  const overview = useQuery({ queryKey: ["overview"], queryFn: api.overview });
  // Only used to say how many ITEMS the pending files belong to, so the bar's
  // number matches what the lists show. The bar works without it.
  const status = useQuery({ queryKey: ["status"], queryFn: api.status });

  const planMutation = useMutation({
    mutationFn: (use: string[]) => api.syncPlan(use),
    onSuccess: (p, use) => {
      setPlan(p);
      setDone(null);
      setUses(use);
      if (use.length === 0) {
        setOverwrite(false);
        setAllowed([]);
      }
      setOpenRow(null);
    },
  });
  const applyMutation = useMutation({
    mutationFn: ({ token, overwriteConflicts }: { token: string; overwriteConflicts: boolean }) =>
      api.syncApply(token, overwriteConflicts, allowed),
    onSuccess: (res, vars) => {
      // `held`: files that changed on disk while the review was open. The
      // server left them alone, so they count as neither written nor replaced.
      const held = res.held ?? [];
      const wasHeld = (c: Change) => held.some((h) => h.agent === c.agent && h.relPath === c.relPath);
      const mine = plan?.conflicts ?? [];
      setDone({
        written: res.applied,
        kept: vars.overwriteConflicts ? 0 : mine.length,
        replaced: vars.overwriteConflicts ? mine.filter((c) => !wasHeld(c)).length : 0,
        held,
        waiting: (res.waiting ?? []).map((a) => a.artifact),
        todos: res.todos ?? [],
      });
      setPlan(null);
      setOpenRow(null);
      void queryClient.invalidateQueries();
    },
  });

  // The expanded row's diff — same endpoint the matrix uses, so the review
  // shows exactly what would be written, not a summary of it.
  const rowDiff = useQuery({
    queryKey: ["dock-diff", openRow?.agent, openRow?.artifact, uses],
    queryFn: () => api.diff({ artifact: openRow!.artifact, agent: openRow!.agent, ...(uses.length > 0 ? { use: uses } : {}) }),
    enabled: openRow !== null,
  });

  // Escape always means "back out": it closes the review and writes nothing.
  const reviewing = plan !== null;
  useEffect(() => {
    if (!reviewing) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setPlan(null);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [reviewing]);

  const pending = overview.data?.pending ?? 0;
  const pendingKept = overview.data?.conflicts ?? 0;
  const undecided = overview.data?.undecided ?? 0;
  if (pending === 0 && pendingKept === 0 && undecided === 0 && !plan && done === null && !planMutation.isError) return null;

  const kept = plan?.conflicts ?? [];
  const adoptable = kept.find((c) => isOwnEdit(c) && !c.changedKeys?.length);
  const changes = plan?.changes ?? [];
  const asks = (plan?.asks ?? []).filter((a) => overwrite || !a.onlyIfReplaced);
  // Left out as long as its box isn't ticked.
  const waits = (c: Change) =>
    !allowed.includes(c.artifact) && asks.some((a) => a.artifact === c.artifact && a.agents.includes(c.agent));
  const writing = changes.filter((c) => !waits(c));
  const replacing = overwrite ? kept.filter((c) => !waits(c)) : [];
  const writeCount = writing.length + replacing.length;
  // A pick can leave nothing to write: the value is there already.
  const answered = (plan?.settings ?? []).some((c) => c.chosen && uses.includes(`${c.setting}=${c.chosen}`));

  // What an item with a box runs is said at its box.
  const notices = applying(plan?.review ?? [], overwrite).filter(
    (n) => n.does === "sets" || !asks.some((a) => a.artifact === n.artifact),
  );
  const alarms = alarming(notices).length;

  const itemsReady = new Set(
    (status.data?.rows ?? []).filter((r) => READY.includes(r.state)).map((r) => r.artifact),
  ).size;

  const keptGroups = groupBy(kept, "kept", (c) =>
    overwrite && !waits(c)
      ? { tag: "! replace", tone: "text-danger", legend: overwriteLegend }
      : { tag: isOwnEdit(c) ? "= your edit" : "= your file", tone: "text-sync", legend: keptLegend },
  );
  const changeGroups = groupBy(writing, "write", (c) => ({
    tag: c.op === "create" ? "+ install" : c.op === "delete" ? "− remove" : "~ update",
    tone: c.op === "create" ? "text-sync" : c.op === "delete" ? "text-danger" : "text-warn",
    legend: writeLegend,
  }));

  const waitingGroups = groupBy(changes.filter(waits), "waits", () => ({
    tag: "· left out",
    tone: "text-ink-dim",
    legend: writeLegend,
  }));

  const row = (g: Group) => {
    const agents = [...new Set(g.entries.map((c) => c.agent))];
    const paths = [...new Set(g.entries.map((c) => c.relPath))];
    const isOpen = openRow?.key === g.key;
    const open = (agent: string) => setOpenRow({ key: g.key, artifact: g.artifact, agent });
    return (
      <li key={g.key} className="rounded-lg border border-transparent data-[open=true]:border-line" data-open={isOpen}>
        <button
          type="button"
          onClick={() => (isOpen ? setOpenRow(null) : open(agents[0]))}
          aria-expanded={isOpen}
          className="grid min-h-11 w-full grid-cols-[5rem_1fr_auto] items-center gap-x-3 rounded-lg px-2 py-1.5 text-left font-mono text-xs transition-colors hover:bg-surface sm:min-h-9"
        >
          <span className={`whitespace-nowrap ${g.tone}`}>{g.tag}</span>
          <span className="min-w-0">
            <span className="block break-words text-[13px] text-ink">{g.artifact}</span>
            <span className="block break-words text-ink-dim">
              {paths.length === 1 ? `${paths[0]} · ` : `${g.entries.length} files · `}
              {agents.length === 1 ? `in ${agents[0]}` : `in ${agents.length} agents: ${agents.join(", ")}`}
            </span>
            {g.entries
              .filter((c) => (c.changedKeys ?? []).length > 0 && !c.settings)
              .map((c) => (
                <span
                  key={`${c.op}|${c.agent}|${c.relPath}`}
                  className={`block break-words ${isKept(c) && !overwrite ? "text-sync" : "text-warn"}`}
                >
                  {!isKept(c) ? "changes settings you have now" : overwrite ? "replaces yours" : "yours is kept"}
                  {agents.length > 1 ? ` in ${c.agent}` : ""}: {c.changedKeys!.join(", ")}
                </span>
              ))}
            {g.entries.map((c) => (
              <SettingLines key={`${c.op}|${c.agent}|${c.relPath}`} change={c} kept={isKept(c) && !overwrite} />
            ))}
          </span>
          <span className="whitespace-nowrap text-ink-dim">
            {isOpen ? "hide" : <>{<span className="max-sm:sr-only">see </span>}diff</>}{" "}
            <span aria-hidden className={`inline-block transition-transform duration-200 ${isOpen ? "rotate-90" : ""}`}>
              ▸
            </span>
          </span>
        </button>
        {isOpen ? (
          <div className="px-2 pb-1">
            {agents.length > 1 ? (
              <div role="group" aria-label={`Agent to compare for ${g.artifact}`} className="mt-1 flex flex-wrap gap-1.5">
                {agents.map((a) => (
                  <button
                    key={a}
                    type="button"
                    className="chip font-mono text-xs"
                    data-on={openRow?.agent === a}
                    aria-pressed={openRow?.agent === a}
                    onClick={() => open(a)}
                  >
                    {a}
                  </button>
                ))}
              </div>
            ) : null}
            <RowDiff loading={rowDiff.isLoading} diffs={(rowDiff.data ?? []).filter((d) => Boolean(d.held) === isKept(g.entries[0]))} legend={g.legend} />
          </div>
        ) : null}
      </li>
    );
  };

  return (
    <section aria-label="Pending changes" className="fixed inset-x-0 bottom-0 z-30">
      <div className="mx-auto max-w-6xl px-3 pb-3 sm:px-6 sm:pb-5">
        <div className="dock-up rounded-2xl border border-line-strong bg-raised shadow-[0_-12px_48px_rgb(0_0_0/0.6)]">
          {done !== null && !plan ? (
            <div className="flex items-start justify-between gap-4 px-5 py-3">
              <div className="min-w-0 flex-1">
              {done.held.length > 0 ? (
                <div role="alert" className="mb-2 rounded-lg border border-warn/60 p-3 text-sm leading-relaxed text-ink">
                  <p className="font-medium text-warn">
                    {plural(done.held.length, "file")} not written — {done.held.length === 1 ? "it" : "they"} changed
                    on disk while this review was open.
                  </p>
                  <ul className="mt-1.5 space-y-1 font-mono text-xs">
                    {done.held.map((h) => (
                      <li key={`${h.agent}|${h.relPath}`} className="break-words">
                        <span className="text-ink">
                          {h.agent} · {h.relPath}
                        </span>
                        {h.reason ? <span className="text-ink-dim"> — {h.reason}</span> : null}
                      </li>
                    ))}
                  </ul>
                  <p className="mt-1.5 text-ink-dim">
                    Left exactly as {done.held.length === 1 ? "it is" : "they are"} now; nothing was lost.{" "}
                    <button
                      type="button"
                      onClick={() => planMutation.mutate([])}
                      className="font-medium text-ember underline-offset-2 hover:underline"
                    >
                      Review again
                    </button>{" "}
                    to see {done.held.length === 1 ? "it" : "them"} as {done.held.length === 1 ? "it is" : "they are"} now.
                  </p>
                </div>
              ) : null}
              <p role="status" className="stamp text-sm leading-relaxed text-ink-dim">
                <span className="text-sync">
                  <span aria-hidden className="mr-2 font-mono text-[10px]">
                    ■
                  </span>
                  Wrote {plural(done.written, "file")}.
                </span>{" "}
                {done.waiting.length > 0
                  ? `Left out, because you didn't tick ${done.waiting.length === 1 ? "it" : "them"}: ${done.waiting.join(", ")}. `
                  : ""}
                {done.kept > 0 ? `${done.kept} kept exactly as ${done.kept === 1 ? "it was" : "they were"}. ` : ""}
                {done.replaced > 0 ? (
                  <span className="text-danger">
                    {done.replaced} of yours {done.replaced === 1 ? "was" : "were"} replaced.{" "}
                  </span>
                ) : null}
                Changed your mind? Anything that was replaced was saved first —{" "}
                <code className="font-mono text-xs text-ink">loadout restore</code> in a terminal brings
                it back.
              </p>
              {done.todos.map((t) => (
                <p key={t.agent} role="alert" className="mt-2 text-sm leading-relaxed text-warn">
                  Left to do: {t.text}
                </p>
              ))}
              </div>
              <button type="button" onClick={() => setDone(null)} className="btn-ghost flex-none !px-2.5 !py-1 text-xs">
                Dismiss
              </button>
            </div>
          ) : plan ? (
            <div className="flex max-h-[80vh] flex-col px-4 py-4 sm:px-5">
              <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                <h2 className="font-display text-sm font-semibold text-ink">
                  Review — nothing has been written yet
                </h2>
                <p className="font-mono text-xs text-ink-dim">
                  {plural(writing.length, "file")} to write
                  {kept.length > 0 ? (
                    <span className={overwrite ? "text-danger" : ""}>
                      {" "}
                      · {kept.length} of yours {overwrite ? "replaced" : "kept"}
                    </span>
                  ) : null}
                </p>
              </div>

              <div className="mt-3 min-h-0 flex-1 space-y-4 overflow-y-auto pr-1">
                <SettingChoices
                  clashes={plan.settings ?? []}
                  kept={overwrite ? [] : kept}
                  uses={uses}
                  busy={planMutation.isPending}
                  onChange={(next) => planMutation.mutate(next)}
                />
                {planMutation.isError ? (
                  <p role="alert" className="text-xs text-danger">
                    Could not use that: {planMutation.error.message}
                  </p>
                ) : null}
                <Asks asks={asks} allowed={allowed} onChange={setAllowed} />
                <WhatRuns notices={notices} />
                <BrokenItems items={plan.broken} />
                <NotForEveryone items={plan.notFor ?? []} />
                {kept.length > 0 ? (
                  <div>
                    <h3 className={`font-mono text-xs uppercase tracking-[0.14em] ${overwrite ? "text-danger" : "text-sync"}`}>
                      {overwrite
                        ? `Will be replaced — ${kept.length}`
                        : `Kept exactly as ${kept.length === 1 ? "it is" : "they are"} — ${kept.length}`}
                    </h3>
                    <ul className="mt-1.5 space-y-0.5">
                      {keptGroups.map(row)}
                    </ul>
                    {!overwrite ? (
                      <p className="mt-1.5 px-1 text-xs leading-relaxed text-ink-dim">
                        <span className="font-mono">your edit</span>: you changed a file loadout installed.{" "}
                        <span className="font-mono">your file</span>: it was there before loadout. Files you
                        edited by hand are kept unless you tick the box below. In a settings file that goes for
                        each value you changed or took out.
                        {adoptable ? (
                          <>
                            {" "}
                            To make an edit the store's version, in a terminal:{" "}
                            <code className="break-all font-mono text-ink">
                              loadout adopt {word(adoptable.artifact)} --agent {word(adoptable.agent)}
                            </code>
                          </>
                        ) : null}
                      </p>
                    ) : null}
                  </div>
                ) : null}

                {writing.length > 0 ? (
                  <div>
                    <h3 className="font-mono text-xs uppercase tracking-[0.14em] text-ink-dim">
                      Will be written into your agents — {plural(changeGroups.length, "item")},{" "}
                      {plural(writing.length, "file")}
                    </h3>
                    <ul className="mt-1.5 space-y-0.5">
                      {changeGroups.map(row)}
                    </ul>
                  </div>
                ) : null}
                {waitingGroups.length > 0 ? (
                  <div>
                    <h3 className="font-mono text-xs uppercase tracking-[0.14em] text-ink-dim">
                      Not written until you tick {waitingGroups.length === 1 ? "it" : "them"} above —{" "}
                      {plural(waitingGroups.length, "item")}
                    </h3>
                    <ul className="mt-1.5 space-y-0.5">
                      {waitingGroups.map(row)}
                    </ul>
                  </div>
                ) : null}
              </div>

              {kept.length > 0 ? (
                <label
                  className={`mt-3 flex cursor-pointer items-start gap-3 rounded-lg border p-3 text-sm leading-relaxed ${
                    overwrite ? "border-danger bg-danger-dim/40 text-ink" : "border-line text-ink-dim"
                  }`}
                >
                  <input
                    type="checkbox"
                    checked={overwrite}
                    onChange={(e) => {
                      setOverwrite(e.target.checked);
                      setOpenRow(null);
                    }}
                    className="mt-1 h-4 w-4 flex-none"
                  />
                  <span>
                    <span className="font-medium text-danger">
                      Replace {kept.length === 1 ? "my file" : `my ${kept.length} files`} with the store's
                      version instead.
                    </span>{" "}
                    {overwrite ? (
                      <span className="font-medium text-ink">
                        What you wrote in {kept.length === 1 ? "it" : "them"} leaves your agents.{" "}
                      </span>
                    ) : (
                      <>What you wrote in {kept.length === 1 ? "it" : "them"} would leave your agents. </>
                    )}
                    A copy is saved first; <code className="font-mono text-ink">loadout restore</code> brings it
                    back.
                  </span>
                </label>
              ) : null}

              <div className="mt-3 flex flex-wrap items-center gap-3 border-t border-line pt-3">
                <button
                  type="button"
                  onClick={() => applyMutation.mutate({ token: plan.token, overwriteConflicts: overwrite })}
                  disabled={applyMutation.isPending || planMutation.isPending || (writeCount === 0 && !answered)}
                  className={overwrite ? "btn-danger" : "btn-ember"}
                >
                  {applyMutation.isPending
                    ? "Writing…"
                    : writeCount === 0
                      ? answered
                        ? "Remember my choice"
                        : asks.length > 0
                        ? "Tick what to install"
                        : "Nothing to write"
                      : overwrite
                        ? `Write ${plural(writeCount, "file")} — replacing ${replacing.length} of mine`
                        : `Write ${plural(writeCount, "file")}`}
                </button>
                <button type="button" onClick={() => setPlan(null)} className="btn-ghost">
                  {writeCount === 0 ? "Close" : "Cancel — write nothing"}
                </button>
                {alarms > 0 ? (
                  <span className="text-xs font-medium text-danger">
                    {alarms === 1 ? "1 line" : `${alarms} lines`} at the top say what this can run or allow
                  </span>
                ) : null}
                {applyMutation.isError ? (
                  <span role="alert" className="text-xs text-danger">
                    Nothing was written: {applyMutation.error.message}
                  </span>
                ) : null}
              </div>
            </div>
          ) : (
            <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-5 py-3">
              <p className="min-w-0 flex-1 text-sm text-ink-dim">
                <span aria-hidden className="ember-pulse mr-2.5 inline-block h-2 w-2 bg-ember align-baseline" />
                {pending > 0 ? (
                  <>
                    {itemsReady > 0 ? (
                      <>
                        <span className="tnum font-medium text-ink">{itemsReady}</span> item
                        {itemsReady === 1 ? "" : "s"} to install or update
                        <span className="max-sm:hidden">
                          {" "}
                          — <span className="tnum">{pending}</span> file{pending === 1 ? "" : "s"} across your agents
                        </span>
                      </>
                    ) : (
                      <>
                        <span className="tnum font-medium text-ink">{pending}</span> change
                        {pending === 1 ? "" : "s"} ready for your agents
                      </>
                    )}
                    {pendingKept > 0 ? (
                      <>
                        {" "}
                        · <span className="tnum font-medium text-ink">{pendingKept}</span> of your files kept
                      </>
                    ) : null}
                  </>
                ) : pendingKept > 0 ? (
                  <>
                    <span className="tnum font-medium text-ink">{pendingKept}</span> file
                    {pendingKept === 1 ? "" : "s"} of yours differ from the store — kept until you decide
                  </>
                ) : undecided > 0 ? (
                  <>
                    <span className="tnum font-medium text-ink">{undecided}</span> setting{undecided === 1 ? "" : "s"}: items in
                    your store disagree — pick whose value counts
                  </>
                ) : (
                  <>Changes are waiting for review</>
                )}
                {planMutation.isError ? (
                  <span role="alert" className="mt-1 block break-words font-mono text-xs text-danger">
                    Could not prepare the review: {planMutation.error.message}
                  </span>
                ) : null}
              </p>
              <button
                type="button"
                onClick={() => planMutation.mutate([])}
                disabled={planMutation.isPending}
                className="btn-outline"
              >
                {planMutation.isPending ? "Preparing…" : "Review changes"}
              </button>
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
