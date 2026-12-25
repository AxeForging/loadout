import { quote } from "../word";
import { useState } from "react";
import type { CSSProperties } from "react";
import { useQuery, useMutation, useQueryClient, type UseMutationResult } from "@tanstack/react-query";
import { api, type SourceCheck, type SourceUpdatePlanResponse } from "../api";
import { WhatRuns, applying } from "../components/WhatRuns";
import { PageHeader } from "../components/Layout";
import { LeftOutList, TakeAs } from "../components/LeftOutList";
import { LoadError } from "../components/LoadError";
import { DiffView } from "../components/DiffView";
import { sourcesCheck, sourcesNews } from "../hooks/useSourcesNews";
import { TakenTexts } from "../components/TakenTexts";
import { SourceItems, canTake } from "../components/SourceItems";

/** How many items of a repo are new, changed or gone since you last took them. */
const somethingNew = (r: SourceCheck) =>
  r.items.filter((it) => it.state === "update-ready" || it.state === "removed").length +
  r.leftOut.filter((l) => l.reason === "new").length;

/** What to plan: everything, some items of one repo, or going back one version. */
type PlanRequest = { source: string; item: string; undo?: boolean } | null;

export function SourcesPage() {
  const queryClient = useQueryClient();
  const sources = useQuery({ queryKey: ["sources"], queryFn: api.sources });
  const hasSources = (sources.data ?? []).length > 0;
  // Asking each repo "anything new?" never changes the store (new commits only
  // go to loadout's own copy of the repo), so it runs by itself when the page
  // opens — nobody should have to press a button to learn their team shipped
  // something.
  // With the switch below off, only the button asks.
  const news = useQuery(sourcesNews);
  const byItself = news.data?.byItself === true;
  const check = useQuery({ ...sourcesCheck, enabled: hasSources && byItself });

  const results: Record<string, SourceCheck> = {};
  for (const r of check.data ?? []) results[r.name] = r;
  const waiting = (check.data ?? []).filter((r) => r.hasUpdate).length;
  const waitingItems = (check.data ?? []).reduce((n, r) => n + somethingNew(r), 0);
  const unchecked = (check.data ?? []).filter((r) => r.error).length;
  // Anything that changes the store can change what agents need: refresh it
  // all, so the pending-changes bar appears without a reload.
  const storeChanged = () => void queryClient.invalidateQueries();

  const plan = useMutation({
    mutationFn: (what: PlanRequest) =>
      what === null
        ? api.sourcesUpdatePlan()
        : what.undo
          ? api.sourcesUndoPlan(what.source, what.item)
          : api.sourcesUpdatePlan({ sources: [what.source], items: [what.item] }),
  });
  const keepBack = useMutation({
    mutationFn: (what: { source: string; item: string }) => api.sourcesKeepBack(what.source, [what.item]),
    // A plan on screen was made before this no: it must be looked at again.
    onSuccess: () => {
      plan.reset();
      storeChanged();
    },
  });

  const settings = useMutation({
    mutationFn: (what: { source: string; item: string; settings: string[] }) => api.sourcesImport(what),
    onSuccess: () => {
      plan.reset();
      storeChanged();
    },
  });

  return (
    <div>
      <PageHeader
        crate="armory / sources"
        title="Sources"
        sub="Follow a git repo — your team's, or a public one — for its skills, commands, instructions, settings, hooks and MCP servers. loadout tells you when it has something new and shows what changed before anything is taken. An item you edited yourself is never replaced unless you say so."
      />

      <AddSourceForm onAdded={storeChanged} />

      {sources.isLoading ? (
        <p className="mt-10 text-sm text-ink-faint">Loading…</p>
      ) : sources.isError ? (
        <div className="mt-10">
          <LoadError what="your sources" error={sources.error} onRetry={() => void sources.refetch()} />
        </div>
      ) : !hasSources ? (
        <p className="mt-10 max-w-[65ch] text-sm text-ink-dim">
          You follow no repos yet. Paste a git link above to get what it shares and hear about updates.
        </p>
      ) : (
        <>
          <div className="mb-4 mt-10 flex flex-wrap items-center gap-3">
            <h2 className="crate">repos you follow</h2>
            <p role="status" className="text-sm text-ink-dim">
              {check.isFetching
                ? "Checking for updates…"
                : check.isError
                  ? "Could not check for updates."
                  : !check.data
                    ? "Not checked yet."
                    : waiting > 0
                    ? `${waitingItems > 0 ? `${waitingItems} ${waitingItems === 1 ? "item is" : "items are"} new or changed, in ` : "Something new in "}${waiting} of ${(sources.data ?? []).length} ${(sources.data ?? []).length === 1 ? "repo" : "repos"}.`
                    : unchecked > 0
                      ? `${unchecked} could not be checked.`
                      : "Everything you follow is up to date."}
            </p>
            <button
              type="button"
              onClick={() => void check.refetch()}
              disabled={check.isFetching}
              className="btn-ghost ml-auto !py-1 text-xs"
              title="Looks at each repo again — your store is not changed"
            >
              {check.data || check.isError ? "Check again" : "Check now"}
            </button>
          </div>
          {check.isError ? (
            <p role="alert" className="mb-3 break-words font-mono text-xs text-danger">
              {check.error.message}
            </p>
          ) : null}

          <ul className="divide-y divide-line border-y border-line">
            {(sources.data ?? []).map((s, i) => {
              const r = results[s.name];
              return (
                <li
                  key={s.name}
                  className="wipe flex flex-wrap items-center gap-x-4 gap-y-1 py-3"
                  style={{ "--i": i } as CSSProperties}
                >
                  <span className="w-40 truncate font-mono text-sm text-ink" title={s.name}>
                    {s.name}
                  </span>
                  <span className="min-w-0 flex-1 basis-48 truncate font-mono text-xs text-ink-faint" title={s.url}>
                    {s.url}
                  </span>
                  <span
                    className="font-mono text-xs text-ink-dim"
                    title={`You have commit ${s.commit} of ${s.ref || "the default branch"}`}
                  >
                    {s.ref || "default branch"} <span className="text-ink-faint">at</span>{" "}
                    {s.commit.slice(0, 7)}
                  </span>
                  <span className="w-44 text-right font-mono text-xs">
                    {!r ? (
                      <span className="text-ink-faint">{check.isFetching ? "checking…" : "not checked"}</span>
                    ) : r.error ? (
                      <span className="stamp inline-block text-danger">✕ could not check</span>
                    ) : r.nothingForYou ? (
                      <span className="stamp inline-block text-sync">■ nothing new for you</span>
                    ) : r.hasUpdate ? (
                      <span className="stamp inline-block text-drift">◨ update available</span>
                    ) : (
                      <span className="stamp inline-block text-sync">■ up to date</span>
                    )}
                  </span>
                  {r?.error ? (
                    <span className="basis-full break-words font-mono text-xs text-danger">{r.error}</span>
                  ) : null}
                  {r && r.items.length + r.leftOut.length > 0 ? (
                    <div className="basis-full space-y-2 pl-4">
                      <SourceItems
                        check={r}
                        busy={plan.isPending || keepBack.isPending || settings.isPending}
                        onTake={(item) => plan.mutate({ source: s.name, item })}
                        onKeepBack={(item) => keepBack.mutate({ source: s.name, item })}
                        onUndo={(item) => plan.mutate({ source: s.name, item, undo: true })}
                        onSettings={(item, keys) => settings.mutate({ source: s.name, item, settings: keys })}
                      />
                      <LeftOutList source={s.name} items={r.leftOut.filter((l) => !canTake(l))} />
                    </div>
                  ) : null}
                </li>
              );
            })}
          </ul>

          {keepBack.isError ? (
            <p role="alert" className="stamp mt-3 text-xs text-danger">{String(keepBack.error)}</p>
          ) : null}
          {settings.isError ? (
            <p role="alert" className="mt-3 break-words text-xs text-danger">{settings.error.message}</p>
          ) : settings.isSuccess ? (
            <div className="mt-3 space-y-3">
              <p role="status" className="stamp text-xs text-sync">
                ■ <span className="font-mono">{settings.data.id}</span> is in your store with the settings you chose.
                Nothing is in your agents yet — use “Review changes” in the bar at the bottom.
              </p>
              <WhatRuns notices={settings.data.review} done />
            </div>
          ) : null}
          {news.data ? <CheckSwitch on={byItself} /> : null}
          <UpdatePlanner hasUpdates={waiting > 0} plan={plan} onApplied={storeChanged} />
        </>
      )}
    </div>
  );
}

// The one thing here that uses the network without a click, so what it does is
// said where it is switched off.
function CheckSwitch({ on }: { on: boolean }) {
  const queryClient = useQueryClient();
  const set = useMutation({
    mutationFn: api.sourcesCheckByItself,
    onSuccess: (news) => queryClient.setQueryData(sourcesNews.queryKey, news),
  });
  return (
    <div className="mt-4">
      <label className="flex max-w-[65ch] cursor-pointer items-start gap-3 text-xs leading-relaxed text-ink-dim">
        <input
          type="checkbox"
          checked={on}
          disabled={set.isPending}
          onChange={(e) => set.mutate(e.target.checked)}
          className="mt-0.5 h-4 w-4 flex-none"
        />
        <span>
          <span className="text-ink">Check for updates by itself.</span> At most once a day when you open loadout or its
          panel in Grove shows, and when you open this page. It contacts only the repos you follow, and takes nothing.
        </span>
      </label>
      {set.isError ? (
        <p role="alert" className="mt-1 text-xs text-danger">Not saved: {set.error.message}</p>
      ) : null}
    </div>
  );
}

// UpdatePlanner is the web counterpart of `loadout update`: plan first, show
// the three-way classification with the CLI's vocabulary, and only apply
// after review. Discarding locally edited skills is a separate, explicit
// checkbox naming exactly what would be lost.
function UpdatePlanner({
  hasUpdates,
  plan,
  onApplied,
}: {
  hasUpdates: boolean;
  plan: UseMutationResult<SourceUpdatePlanResponse, Error, PlanRequest>;
  onApplied: () => void;
}) {
  const planData = plan.data ?? null;
  // The tick belongs to the plan it was given for, never to the next one.
  const [discardFor, setDiscardFor] = useState("");
  const discard = planData !== null && discardFor === planData.token;
  const undo = (planData?.plans ?? []).some((p) => p.undo);

  const apply = useMutation({
    mutationFn: () => api.sourcesUpdateApply(planData?.token ?? "", discard),
    onSuccess: () => {
      plan.reset();
      onApplied();
    },
  });

  const conflictNames = (planData?.plans ?? []).flatMap((p) => p.conflicts);
  const writes = (planData?.plans ?? []).some(
    (p) => p.changed.length > 0 || p.added.length > 0 || p.removed.length > 0 || (!p.upToDate && p.only.length === 0),
  );

  return (
    <div className="mt-6">
      <div className="flex flex-col items-start gap-3 sm:flex-row sm:items-center">
        <button
          type="button"
          onClick={() => plan.mutate(null)}
          disabled={plan.isPending}
          className={`${hasUpdates ? "btn-ember" : "btn-ghost"} shrink-0`}
        >
          {plan.isPending ? "Fetching…" : "See what changed"}
        </button>
        {!planData ? (
          <span className="text-xs text-ink-faint">
            Downloads the new commits and lists, item by item, what would change. Your store is not
            touched yet.
          </span>
        ) : null}
      </div>
      {plan.isError ? <p className="stamp mt-2 text-xs text-danger">{String(plan.error)}</p> : null}

      {planData ? (
        <div className="rise mt-4 rounded-lg border border-line p-5">
          {planData.errors.map((e) => (
            <p key={e.source} role="alert" className="mb-4 break-words text-xs text-danger">
              <span className="font-mono text-sm">{e.source}</span> can't be updated now, the others can: {e.error}
            </p>
          ))}
          {planData.plans.map((p) => (
            <div key={p.source} className="mb-4 last:mb-0">
              <p className="font-mono text-sm text-ink">
                {p.source}{" "}
                <span className="text-ink-faint">
                  {p.undo
                    ? `${p.only.join(", ")} goes back to its version at ${p.to.slice(0, 7)} and stays there until the repo changes it again`
                    : p.upToDate
                    ? `up to date at ${p.from.slice(0, 7)}`
                    : `${p.from.slice(0, 7)} → ${p.to.slice(0, 7)}`}
                </span>
              </p>
              {p.diffs.map((d) => (
                <div key={`${d.item}/${d.file}`} role="group" aria-label={`${d.item} ${d.file}`.trim()} className="mt-3">
                  <p className="mb-1 break-words font-mono text-xs text-ink">
                    {d.item} <span className="text-ink-faint">{d.file}</span>
                  </p>
                  <DiffView
                    diff={d.diff.replace(/\n$/, "")}
                    legend={{
                      minus: p.conflicts.length > 0 ? "yours, with your edits" : "the version you have",
                      plus: p.undo ? "the version before" : "the repo's version",
                    }}
                  />
                </div>
              ))}
              {!p.undo && !p.upToDate && (p.log ?? []).length > 0 ? (
                <div className="mt-2">
                  <p className="text-xs text-ink-dim">
                    {p.log.length === 1 ? "The new commit:" : `The ${p.log.length} new commits:`}
                  </p>
                  <ul className="mt-1 space-y-0.5 font-mono text-xs text-ink">
                    {p.log.map((line) => (
                      <li key={line} className="break-words">
                        {line}
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}
              <ul className="mt-2 space-y-1 font-mono text-xs">
                {(p.undo ? [] : p.changed).map((n) => (
                  <li key={`c-${n}`} className="text-sync">
                    ~ update {n}{" "}
                    {p.legacyBaseline.includes(n)
                      ? "— changed in the repo (added before loadout tracked edits: any edit of yours cannot be detected and would be replaced)"
                      : "— changed in the repo"}
                  </li>
                ))}
                {p.added.map((n) => (
                  <li key={`a-${n}`} className="text-sync">
                    + add {n} — new in the repo
                  </li>
                ))}
                {p.locallyEdited.map((n) => (
                  <li key={`e-${n}`} className="text-drift">
                    = keep {n} — you edited it; the repo did not change it
                  </li>
                ))}
                {p.conflicts.map((n) => (
                  <li key={`x-${n}`} className="text-danger">
                    ! keep {n} — {p.undo ? "you edited it" : "you edited it AND the repo changed it"}; yours stays
                    unless you tick the box below
                  </li>
                ))}
                {p.ownedElsewhere.map((n) => (
                  <li key={`o-${n}`} className="text-ink-faint">
                    = keep {n} — you already have an item with this name from somewhere else
                  </li>
                ))}
                {p.ambiguous.map((a) => (
                  <li key={`m-${a.name}`} className="text-drift">
                    ? {a.name} is in {a.paths.length} folders ({a.paths.join(", ")}) — can't tell which
                    one you follow, so it is not touched. Follow just one with “Only this folder”.
                  </li>
                ))}
                {p.leftOut.filter((l) => l.reason === "unreadable").map((l) => (
                  <li key={`l-${l.kind}/${l.name}`} className="text-drift">
                    ! {l.name} in the repo can't be used, so it is not taken: {l.problem}
                  </li>
                ))}
                {p.leftOut.filter((l) => l.reason === "bad-name").map((l) => (
                  <li key={`b-${l.kind}/${l.name}`} className="text-ink-dim">
                    . {quote(l.name)} needs another name here, so it is not taken. Under a name of yours, in a terminal:
                    <TakeAs source={p.source} item={l} />
                  </li>
                ))}
                {p.items.map((i) => (
                  <li key={`i-${i.id}`} className="text-drift">
                    ! {i.id}: the version in the repo can't be used, yours stays — {i.problem}
                  </li>
                ))}
                {p.removed.map((n) => (
                  <li key={`r-${n}`} className="text-ink-dim">
                    = keep {n} — removed from the repo; your copy stays, it just stops getting updates
                  </li>
                ))}
                {p.keptBack.map((n) => (
                  <li key={`k-${n}`} className="text-ink-dim">
                    = keep {n} — kept back: you said no to this version
                  </li>
                ))}
                {p.keptBack.length +
                  p.changed.length +
                  p.added.length +
                  p.locallyEdited.length +
                  p.conflicts.length +
                  p.ownedElsewhere.length +
                  p.ambiguous.length +
                  p.leftOut.filter((l) => l.reason === "unreadable" || l.reason === "bad-name").length +
                  p.items.length +
                  p.removed.length ===
                0 ? (
                  <li className="text-ink-faint">nothing new for you here</li>
                ) : null}
              </ul>
            </div>
          ))}

          <WhatRuns notices={applying(planData.plans.flatMap((p) => p.review), discard)} />

          {conflictNames.length > 0 ? (
            <label className="mt-3 flex items-start gap-2 text-xs text-danger">
              <input
                type="checkbox"
                checked={discard}
                onChange={(e) => setDiscardFor(e.target.checked ? planData.token : "")}
                className="mt-0.5"
              />
              <span>
                Discard my local edits to{" "}
                <span className="font-mono">{conflictNames.join(", ")}</span> and take{" "}
                {undo ? "the version before" : "the repo's version"}. Your edits are lost from the store; a copy is saved first, and{" "}
                <code className="font-mono">loadout restore</code> in a terminal brings them back.
              </span>
            </label>
          ) : null}

          <div className="mt-4 flex items-center gap-3">
            <button
              onClick={() => apply.mutate()}
              disabled={apply.isPending || (!writes && !(discard && conflictNames.length > 0))}
              className={discard && conflictNames.length > 0 ? "btn-danger" : "btn-ember"}
            >
              {apply.isPending
                ? "Updating…"
                : discard && conflictNames.length > 0
                  ? undo
                    ? "Go back + discard my edits"
                    : "Update my store + discard my edits"
                  : undo
                    ? "Go back in my store"
                    : "Update my store"}
            </button>
            <button type="button" onClick={() => plan.reset()} className="btn-ghost">
              Cancel — change nothing
            </button>
          </div>
          <p className="mt-2 text-xs leading-relaxed text-ink-faint">
            This changes your store only. Your agents change later, when you review and write in the
            bar at the bottom.
          </p>
          {apply.isError ? (
            <p className="stamp mt-2 text-xs text-danger">{String(apply.error)}</p>
          ) : null}
        </div>
      ) : null}

      {apply.isSuccess && !planData ? (
        <p className="stamp mt-3 text-xs text-sync">
          ■ Store updated. Nothing is in your agents yet — use “Review changes” in the bar at the
          bottom to install it.
        </p>
      ) : null}
    </div>
  );
}

function AddSourceForm({ onAdded }: { onAdded: () => void }) {
  const [url, setUrl] = useState("");
  const [name, setName] = useState("");
  const [ref, setRef] = useState("");
  const [subdir, setSubdir] = useState("");
  const [choose, setChoose] = useState(false);
  const [more, setMore] = useState(false);

  const add = useMutation({
    mutationFn: () =>
      api.sourcesAdd({
        url: url.trim(),
        name: name.trim() || undefined,
        ref: ref.trim() || undefined,
        subdir: subdir.trim() || undefined,
        only: choose ? [] : undefined,
      }),
    onSuccess: () => {
      setUrl("");
      setName("");
      setRef("");
      setSubdir("");
      setChoose(false);
      onAdded();
    },
  });

  return (
    <div className="rise brk rounded-lg border border-line p-5" data-active="false">
      <h2 className="font-display text-sm font-semibold uppercase tracking-wider text-ink">
        Follow a repo
      </h2>

      <div className="mt-3.5 flex flex-col items-stretch gap-3 sm:flex-row sm:items-center">
        <input
          type="text"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && url.trim() !== "" && !add.isPending) add.mutate();
          }}
          placeholder="https://github.com/team/skills or git@github.com:team/skills.git"
          aria-label="Repository URL"
          className="field w-full sm:max-w-md sm:flex-1"
        />
        <button
          onClick={() => add.mutate()}
          disabled={add.isPending || url.trim() === ""}
          className="btn-ember"
        >
          {add.isPending ? "Fetching…" : "Add source"}
        </button>
        <button
          onClick={() => setMore((m) => !m)}
          aria-expanded={more}
          className="font-mono text-xs text-ink-faint transition-colors hover:text-ink"
        >
          {more ? "− options" : "+ options"}
        </button>
      </div>

      {/* Closed means gone, for the keyboard and a screen reader too; what was typed stays. */}
      <div className="expander" data-open={more}>
        <div hidden={!more}>
          <div className="flex flex-wrap items-end gap-3 pt-4">
            <Field label="Name" value={name} onChange={setName} placeholder="repo basename" />
            <Field label="Branch or tag" value={ref} onChange={setRef} placeholder="default branch" />
            <Field label="Only this folder" value={subdir} onChange={setSubdir} placeholder="whole repo" />
          </div>
          <label className="mt-3 flex items-start gap-2 text-xs text-ink-dim">
            <input type="checkbox" checked={choose} onChange={(e) => setChoose(e.target.checked)} className="mt-0.5" />
            <span>
              Let me choose the items. Nothing is taken yet; pick what you want from the list below. New ones are
              offered later, never taken by themselves.
            </span>
          </label>
        </div>
      </div>

      <p className="mt-3 text-xs text-ink-faint">
        Copies its skills into your store, and the commands and instructions its loadout.yaml lists, and
        remembers the exact commit, so you can see later what changed. Anything else is listed for you to
        take; settings you choose one by one, and hooks and MCP servers start programs, so they are never taken by
        themselves. Private repos
        use the git credentials you already have; loadout stores none.
      </p>
      {add.isSuccess ? (
        <div className="mt-3 space-y-3">
          <WhatRuns notices={add.data.review} done />
          <TakenTexts ids={add.data.items.filter((i) => i.kind === "instruction").map((i) => i.id)} />
          <LeftOutList source={add.data.ref.name} items={add.data.leftOut.filter((i) => i.reason === "unreadable" || i.reason === "bad-name")} />
        </div>
      ) : null}
      {add.isError ? (
        <p className="stamp mt-2 text-xs text-danger">{String(add.error)}</p>
      ) : add.isSuccess ? (
        <p className="stamp mt-2 text-xs text-sync">
          ■ Now following {add.data.ref.name} at {add.data.ref.commit.slice(0, 7)} — added{" "}
          {(add.data.added ?? []).length} item{(add.data.added ?? []).length === 1 ? "" : "s"}
          {(add.data.skipped ?? []).length > 0
            ? `, skipped ${(add.data.skipped ?? []).length} you already have`
            : ""}
          {add.data.ambiguous
            .map((a) => `, left out ${a.name}: it is in ${a.paths.join(" and ")} (pick one with “Only this folder”)`)
            .join("")}
          . Nothing is in your agents yet — use “Review changes” in the bar at the bottom.
        </p>
      ) : null}
    </div>
  );
}

function Field({
  label,
  value,
  onChange,
  placeholder,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
}) {
  return (
    <label className="flex flex-col gap-1.5">
      <span className="font-mono text-xs uppercase tracking-[0.14em] text-ink-faint">
        {label} <span className="normal-case tracking-normal">(optional)</span>
      </span>
      <input
        type="text"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        className="field w-44"
      />
    </label>
  );
}
