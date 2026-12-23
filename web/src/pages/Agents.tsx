import { Fragment, useState } from "react";
import type { CSSProperties } from "react";
import { useQuery } from "@tanstack/react-query";
import { useSearch } from "@tanstack/react-router";
import { api } from "../api";
import { PageHeader } from "../components/Layout";
import { LoadError } from "../components/LoadError";
import { ATTENTION, matches, pivot } from "../components/matrix";
import { StateDetail } from "../components/StateDetail";
import { KindGlyph, needsAttention, stateOf, stateOrder } from "../components/StateBadge";

// What is installed where: store items down, agents across, every cell a
// state marker. The legend doubles as the filter, and a cell opens its
// comparison right under its own row — never somewhere off-screen.
export function AgentsPage() {
  const status = useQuery({ queryKey: ["status"], queryFn: api.status });
  const search = useSearch({ strict: false }) as { state?: string };
  const [filter, setFilter] = useState<string | null>(search.state ?? null);
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState<{ artifact: string; agent: string } | null>(null);

  const rows = status.data?.rows ?? [];
  const skips = status.data?.skips ?? [];
  const { agents, items } = pivot(rows);
  const shown = items.filter((it) => matches(it, filter, query));

  const count = (f: string | null) => items.filter((it) => matches(it, f, "")).length;
  const chips: { key: string | null; label: string; mark?: string; color?: string }[] = [
    { key: null, label: "all" },
    { key: ATTENTION, label: "needs attention" },
    ...stateOrder
      .filter((s) => s !== "in-sync" && count(s) > 0)
      .map((s) => ({ key: s, label: stateOf(s).label, mark: stateOf(s).mark, color: stateOf(s).color })),
  ];

  const cols = `minmax(9.5rem, 300px) repeat(${Math.max(agents.length, 1)}, minmax(5.5rem, 148px))`;

  return (
    <div>
      <PageHeader
        crate="armory / agents"
        title="Installed where"
        sub="Every item in your store, per agent on this machine. Pick a marker to see exactly what differs and what applying would do — nothing changes from this page."
      />

      {status.isLoading ? (
        <p className="text-sm text-ink-faint">Loading…</p>
      ) : status.isError ? (
        <LoadError what="the install status" error={status.error} onRetry={() => void status.refetch()} />
      ) : rows.length === 0 ? (
        <p className="max-w-[65ch] text-sm text-ink-dim">
          Nothing to compare yet — the store has no items, or none of the supported agents is
          installed on this machine.
        </p>
      ) : (
        <>
          <div className="mb-5 flex flex-wrap items-center gap-2">
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Filter by name or kind…"
              aria-label="Filter items by name or kind"
              className="field w-full sm:w-64"
            />
            {chips.map((c) => (
              <button
                key={c.key ?? "all"}
                type="button"
                className="chip inline-flex items-center gap-1.5 font-mono text-xs"
                data-on={filter === c.key}
                aria-pressed={filter === c.key}
                onClick={() => setFilter(filter === c.key ? null : c.key)}
              >
                {c.mark ? (
                  <span aria-hidden className={`text-[10px] ${c.color}`}>
                    {c.mark}
                  </span>
                ) : null}
                {c.label} <span className="tnum text-ink-faint">{count(c.key)}</span>
              </button>
            ))}
          </div>

          {shown.length === 0 ? (
            <p className="max-w-[65ch] text-sm text-ink-dim">
              {filter === ATTENTION && !query
                ? "Everything is up to date on every agent."
                : "No item matches this filter."}{" "}
              <button
                type="button"
                className="text-ember underline-offset-2 hover:underline"
                onClick={() => {
                  setFilter(null);
                  setQuery("");
                }}
              >
                Show all {items.length}
              </button>
            </p>
          ) : (
            <div className="overflow-x-auto" tabIndex={-1}>
              <div className="min-w-fit">
                <div
                  className="grid items-end gap-x-2 border-b border-line-strong pb-2"
                  style={{ gridTemplateColumns: cols }}
                >
                  <span className="sticky left-0 z-[1] bg-bg font-mono text-xs uppercase tracking-[0.14em] text-ink-faint">
                    item
                  </span>
                  {agents.map((a) => (
                    <span key={a} className="text-center font-mono text-xs text-ink-dim">
                      {a}
                    </span>
                  ))}
                </div>

                {shown.map((item, i) => (
                  <Fragment key={item.id}>
                    <div
                      className="wipe grid items-center gap-x-2 border-b border-line"
                      style={{ gridTemplateColumns: cols, "--i": Math.min(i, 12) } as CSSProperties}
                    >
                      <span
                        className="sticky left-0 z-[1] flex min-w-0 items-center gap-2.5 bg-bg py-2 pr-3"
                        title={item.id}
                      >
                        <KindGlyph kind={item.kind} className="flex-none text-ink-faint" />
                        <span className="truncate font-mono text-sm text-ink">{item.id}</span>
                      </span>
                      {agents.map((agent) => {
                        const state = item.cells[agent] ?? "n/a";
                        const s = stateOf(state);
                        const clickable = needsAttention(state);
                        const isOpen = open?.artifact === item.id && open?.agent === agent;
                        return (
                          <button
                            key={agent}
                            type="button"
                            onClick={() => setOpen(isOpen ? null : { artifact: item.id, agent })}
                            disabled={!clickable}
                            aria-expanded={clickable ? isOpen : undefined}
                            aria-label={`${item.id} on ${agent}: ${s.label}`}
                            title={clickable ? `${s.label} — show what differs` : s.label}
                            data-active={isOpen}
                            className={`brk mx-auto my-1 flex h-8 w-full max-w-[9rem] items-center justify-center gap-1.5 rounded-lg font-mono text-xs transition-colors ${
                              s.color
                            } ${clickable ? "cursor-pointer hover:bg-surface" : ""} ${isOpen ? "bg-surface" : ""}`}
                          >
                            <span aria-hidden>{s.mark}</span>
                            {clickable ? <span className="hidden lg:inline">{s.label}</span> : null}
                          </button>
                        );
                      })}
                    </div>
                    {open && open.artifact === item.id ? (
                      <div className="sticky left-0 max-w-[calc(100vw-3rem)] border-b border-line py-3">
                        <StateDetail
                          artifact={open.artifact}
                          agent={open.agent}
                          state={item.cells[open.agent] ?? "n/a"}
                          onClose={() => setOpen(null)}
                        />
                      </div>
                    ) : null}
                  </Fragment>
                ))}
              </div>
            </div>
          )}

          <dl className="mt-6 grid max-w-3xl gap-x-6 gap-y-1.5 text-xs sm:grid-cols-[max-content_1fr]">
            {[...stateOrder, "n/a"]
              .filter((s) => rows.some((r) => r.state === s))
              .map((s) => (
                <Fragment key={s}>
                  <dt className={`whitespace-nowrap font-mono ${stateOf(s).color}`}>
                    <span aria-hidden className="mr-1.5 text-[10px]">
                      {stateOf(s).mark}
                    </span>
                    {stateOf(s).label}
                  </dt>
                  <dd className="mb-1.5 text-ink-dim sm:mb-0">{stateOf(s).meaning}</dd>
                </Fragment>
              ))}
          </dl>
        </>
      )}

      {skips.length > 0 ? (
        <p className="mt-6 text-xs text-ink-faint">
          Not on this machine, so not shown: {skips.map((s) => s.agent).join(", ")}.
        </p>
      ) : null}
    </div>
  );
}
