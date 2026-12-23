import { useState } from "react";
import type { CSSProperties } from "react";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { api, type SourceCheck, type SourceUpdatePlanResponse } from "../api";
import { WhatRuns, applying } from "../components/WhatRuns";
import { PageHeader } from "../components/Layout";
import { LoadError } from "../components/LoadError";

export function SourcesPage() {
  const queryClient = useQueryClient();
  const sources = useQuery({ queryKey: ["sources"], queryFn: api.sources });
  const hasSources = (sources.data ?? []).length > 0;
  // Asking each repo "anything new?" only reads (git ls-remote), so it runs
  // by itself when the page opens — nobody should have to press a button to
  // learn their team shipped something.
  const check = useQuery({
    queryKey: ["sources-check"],
    queryFn: api.sourcesCheck,
    enabled: hasSources,
    staleTime: 60_000,
  });

  const results: Record<string, SourceCheck> = {};
  for (const r of check.data ?? []) results[r.name] = r;
  const waiting = (check.data ?? []).filter((r) => r.hasUpdate).length;
  const unchecked = (check.data ?? []).filter((r) => r.error).length;
  // Anything that changes the store can change what agents need: refresh it
  // all, so the pending-changes bar appears without a reload.
  const storeChanged = () => void queryClient.invalidateQueries();

  return (
    <div>
      <PageHeader
        crate="armory / sources"
        title="Sources"
        sub="Follow a git repo of skills — your team's, or a public one. loadout tells you when it has something new and shows what changed before anything is taken. A skill you edited yourself is never replaced unless you say so."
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
          You follow no repos yet. Paste a git link above to get its skills and hear about updates.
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
                  : waiting > 0
                    ? `${waiting} of ${(sources.data ?? []).length} ${waiting === 1 ? "has" : "have"} something new.`
                    : unchecked > 0
                      ? `${unchecked} could not be checked.`
                      : "Everything you follow is up to date."}
            </p>
            <button
              type="button"
              onClick={() => void check.refetch()}
              disabled={check.isFetching}
              className="btn-ghost ml-auto !py-1 text-xs"
              title="Only reads from each repo — nothing is downloaded or changed"
            >
              Check again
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
                    ) : r.hasUpdate ? (
                      <span className="stamp inline-block text-drift">◨ update available</span>
                    ) : (
                      <span className="stamp inline-block text-sync">■ up to date</span>
                    )}
                  </span>
                  {r?.error ? (
                    <span className="basis-full break-words font-mono text-xs text-danger">{r.error}</span>
                  ) : null}
                </li>
              );
            })}
          </ul>

          <UpdatePlanner
            hasUpdates={waiting > 0}
            onApplied={storeChanged}
          />
        </>
      )}
    </div>
  );
}

// UpdatePlanner is the web counterpart of `loadout update`: plan first, show
// the three-way classification with the CLI's vocabulary, and only apply
// after review. Discarding locally edited skills is a separate, explicit
// checkbox naming exactly what would be lost.
function UpdatePlanner({ hasUpdates, onApplied }: { hasUpdates: boolean; onApplied: () => void }) {
  const [planData, setPlanData] = useState<SourceUpdatePlanResponse | null>(null);
  const [discard, setDiscard] = useState(false);

  const plan = useMutation({
    mutationFn: api.sourcesUpdatePlan,
    onSuccess: (d) => {
      setPlanData(d);
      setDiscard(false);
    },
  });
  const apply = useMutation({
    mutationFn: () => api.sourcesUpdateApply(planData?.token ?? "", discard),
    onSuccess: () => {
      setPlanData(null);
      onApplied();
    },
  });

  const conflictNames = (planData?.plans ?? []).flatMap((p) => p.conflicts);
  const writes = (planData?.plans ?? []).some(
    (p) => p.changed.length > 0 || p.added.length > 0 || p.removed.length > 0 || !p.upToDate,
  );

  return (
    <div className="mt-6">
      <div className="flex items-center gap-3">
        <button
          type="button"
          onClick={() => plan.mutate()}
          disabled={plan.isPending}
          className={hasUpdates ? "btn-ember" : "btn-ghost"}
        >
          {plan.isPending ? "Fetching…" : "See what changed"}
        </button>
        {!planData ? (
          <span className="text-xs text-ink-faint">
            Downloads the new commits and lists, skill by skill, what would change. Your store is not
            touched yet.
          </span>
        ) : null}
      </div>
      {plan.isError ? <p className="stamp mt-2 text-xs text-danger">{String(plan.error)}</p> : null}

      {planData ? (
        <div className="rise mt-4 rounded-lg border border-line p-5">
          {planData.plans.map((p) => (
            <div key={p.source} className="mb-4 last:mb-0">
              <p className="font-mono text-sm text-ink">
                {p.source}{" "}
                <span className="text-ink-faint">
                  {p.upToDate
                    ? `up to date at ${p.from.slice(0, 7)}`
                    : `${p.from.slice(0, 7)} → ${p.to.slice(0, 7)}`}
                </span>
              </p>
              {!p.upToDate && (p.log ?? []).length > 0 ? (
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
                {p.changed.map((n) => (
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
                    ! keep {n} — you edited it AND the repo changed it; yours stays unless you tick the box below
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
                {p.leftOut.map((l) => (
                  <li key={`l-${l.name}`} className="text-drift">
                    ! {l.name} in the repo can't be used, so it is not taken: {l.problem}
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
                {p.changed.length +
                  p.added.length +
                  p.locallyEdited.length +
                  p.conflicts.length +
                  p.ownedElsewhere.length +
                  p.ambiguous.length +
                  p.leftOut.length +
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
                onChange={(e) => setDiscard(e.target.checked)}
                className="mt-0.5"
              />
              <span>
                Discard my local edits to{" "}
                <span className="font-mono">{conflictNames.join(", ")}</span> and take the repo's
                version. Your edits are lost from the store; a copy is saved first, and{" "}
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
                  ? "Update my store + discard my edits"
                  : "Update my store"}
            </button>
            <button type="button" onClick={() => setPlanData(null)} className="btn-ghost">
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
  const [more, setMore] = useState(false);

  const add = useMutation({
    mutationFn: () =>
      api.sourcesAdd({
        url: url.trim(),
        name: name.trim() || undefined,
        ref: ref.trim() || undefined,
        subdir: subdir.trim() || undefined,
      }),
    onSuccess: () => {
      setUrl("");
      setName("");
      setRef("");
      setSubdir("");
      onAdded();
    },
  });

  return (
    <div className="rise brk rounded-lg border border-line p-5" data-active="false">
      <h2 className="font-display text-sm font-semibold uppercase tracking-wider text-ink">
        Follow a repo
      </h2>

      <div className="mt-3.5 flex flex-wrap items-center gap-3">
        <input
          type="text"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && url.trim() !== "" && !add.isPending) add.mutate();
          }}
          placeholder="https://github.com/team/skills or git@github.com:team/skills.git"
          aria-label="Repository URL"
          className="field w-full max-w-md flex-1"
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

      <div className="expander" data-open={more}>
        <div>
          <div className="flex flex-wrap items-end gap-3 pt-4">
            <Field label="Name" value={name} onChange={setName} placeholder="repo basename" />
            <Field label="Branch or tag" value={ref} onChange={setRef} placeholder="default branch" />
            <Field label="Only this folder" value={subdir} onChange={setSubdir} placeholder="whole repo" />
          </div>
        </div>
      </div>

      <p className="mt-3 text-xs text-ink-faint">
        Copies the skills it finds into your store and remembers the exact commit, so you can see
        later what changed. Skills only for now — commands, instructions, hooks and MCP servers in
        the same repo are not imported. Private repos use the git credentials you already have;
        loadout stores none.
      </p>
      {add.isSuccess ? (
        <div className="mt-3">
          <WhatRuns notices={add.data.review} done />
        </div>
      ) : null}
      {add.isError ? (
        <p className="stamp mt-2 text-xs text-danger">{String(add.error)}</p>
      ) : add.isSuccess ? (
        <p className="stamp mt-2 text-xs text-sync">
          ■ Now following {add.data.ref.name} at {add.data.ref.commit.slice(0, 7)} — added{" "}
          {(add.data.added ?? []).length} skill{(add.data.added ?? []).length === 1 ? "" : "s"}
          {(add.data.skipped ?? []).length > 0
            ? `, skipped ${(add.data.skipped ?? []).length} you already have`
            : ""}
          {add.data.ambiguous
            .map((a) => `, left out ${a.name}: it is in ${a.paths.join(" and ")} (pick one with “Only this folder”)`)
            .join("")}
          {add.data.leftOut.map((l) => `, left out ${l.name}, which can't be used (${l.problem})`).join("")}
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
