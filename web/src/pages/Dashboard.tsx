import type { CSSProperties } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { api } from "../api";
import { BrokenItems } from "../components/BrokenItems";
import { PageHeader } from "../components/Layout";
import { LoadError } from "../components/LoadError";
import { StateBadge, needsAttention, stateOf, stateOrder } from "../components/StateBadge";
import { Num } from "../components/motion";
import { AddToStore } from "./Store";

const segColor: Record<string, string> = {
  "in-sync": "var(--color-sync-dim)",
  unrecorded: "var(--color-sync-dim)",
  missing: "var(--color-warn-dim)",
  "drifted-local": "var(--color-warn-dim)",
  "drifted-store": "var(--color-drift-dim)",
  conflict: "var(--color-danger-dim)",
};
const segEdge: Record<string, string> = {
  "in-sync": "var(--color-sync)",
  unrecorded: "var(--color-sync)",
  missing: "var(--color-warn)",
  "drifted-local": "var(--color-warn)",
  "drifted-store": "var(--color-drift)",
  conflict: "var(--color-danger)",
};

export function Dashboard() {
  const overview = useQuery({ queryKey: ["overview"], queryFn: api.overview });

  if (overview.isLoading) return <p className="text-sm text-ink-faint">Loading…</p>;
  if (overview.isError)
    return <LoadError what="the overview" error={overview.error} onRetry={() => void overview.refetch()} />;

  const data = overview.data!;
  const installed = data.agents.filter((a) => a.installed);
  const present = stateOrder.filter((s) => (data.states[s] ?? 0) > 0);
  const total = present.reduce((n, s) => n + (data.states[s] ?? 0), 0);
  const differing = present.filter(needsAttention).reduce((n, s) => n + (data.states[s] ?? 0), 0);

  return (
    <div>
      <PageHeader
        crate="armory / overview"
        title={data.store.name}
        sub={`${data.store.artifacts} item${data.store.artifacts === 1 ? "" : "s"} in your store · ${installed.length} of ${data.agents.length} supported agents found on this machine`}
      />

      {data.broken.length > 0 ? (
        <div className="mb-8 max-w-3xl">
          <BrokenItems items={data.broken} />
        </div>
      ) : null}

      {data.store.artifacts === 0 ? (
        <section className="rise max-w-3xl">
          <p className="font-display text-lg font-medium text-ink">Your store is empty.</p>
          <p className="mb-5 mt-2 max-w-[65ch] text-sm leading-relaxed text-ink-dim">
            The store is where loadout keeps your skills, instructions, commands, hooks and MCP servers.
            Put something in it, then loadout shows you exactly what it would write into each agent —
            and writes nothing until you say so.
          </p>
          <AddToStore defaultOpen />
        </section>
      ) : (
        <section>
          <h2 className="crate">installed copies, across your agents</h2>

          {/* Segmented bar: one band per state, most urgent first. */}
          {total > 0 ? (
            <>
              <div className="mt-4 flex h-2.5 gap-[3px]" aria-hidden>
                {present.map((s, i) => (
                  <div
                    key={s}
                    className="grow-x relative min-w-[6px]"
                    style={
                      {
                        flexGrow: data.states[s],
                        "--i": i,
                        background: segColor[s],
                      } as CSSProperties
                    }
                  >
                    <span className="absolute inset-y-0 left-0 w-[3px]" style={{ background: segEdge[s] }} />
                  </div>
                ))}
              </div>
              <ul className="mt-4 flex flex-wrap gap-x-3 gap-y-2">
                {present.map((s, i) => (
                  <li key={s} className="rise" style={{ "--i": i + 2 } as CSSProperties}>
                    <Link
                      to="/agents"
                      search={s === "in-sync" ? {} : { state: s }}
                      title={`${stateOf(s).meaning} — show these`}
                      className="brk flex items-baseline gap-2.5 rounded-lg px-3 py-2 transition-colors hover:bg-surface"
                    >
                      <Num
                        value={data.states[s]}
                        className={`font-display text-[1.7rem] font-semibold leading-none ${stateOf(s).color}`}
                      />
                      <StateBadge state={s} />
                    </Link>
                  </li>
                ))}
              </ul>
              <p className="mt-3 max-w-[65ch] text-sm leading-relaxed text-ink-dim">
                {differing === 0
                  ? data.broken.length > 0
                    ? "Every agent has exactly what the rest of your store holds."
                    : "Every agent has exactly what is in your store."
                  : "Pick a number to see which items, and what differs. Nothing changes until you review and write in the bar at the bottom."}
              </p>
            </>
          ) : (
            <p className="mt-3 text-sm text-ink-dim">
              None of the supported agents is installed on this machine yet, so there is nothing to compare.
            </p>
          )}
        </section>
      )}

      <section className="mt-12">
        <h2 className="crate">agents on this machine</h2>
        <ul className="mt-4 divide-y divide-line border-y border-line">
          {data.agents.map((agent, i) => (
            <li
              key={agent.id}
              className="rise flex flex-wrap items-center gap-x-4 gap-y-0.5 py-3"
              style={{ "--i": i } as CSSProperties}
            >
              <span
                aria-hidden
                className={`h-2 w-2 flex-none ${agent.installed ? "bg-sync" : "border border-line-strong"}`}
              />
              <span className="w-32 font-mono text-sm text-ink">{agent.id}</span>
              <span className="w-28 text-sm text-ink-dim">{agent.name}</span>
              {agent.installed ? (
                <span className="min-w-0 flex-1 basis-56 truncate font-mono text-xs text-ink-faint" title={agent.home}>
                  {agent.home}
                </span>
              ) : (
                <span className="flex-1 basis-56 text-xs text-ink-faint">not found on this machine — skipped</span>
              )}
            </li>
          ))}
        </ul>
      </section>

      <section className="mt-12 max-w-[65ch]">
        <h2 className="crate">share</h2>
        <p className="mt-4 text-sm leading-relaxed text-ink-dim">
          <Link to="/export" className="text-ember underline-offset-2 hover:underline">
            Share items with a git repo, or send a bundle
          </Link>
          . Whoever{" "}
          <Link to="/sources" className="text-ember underline-offset-2 hover:underline">
            follows the repo
          </Link>{" "}
          is told about updates; a bundle is a one-time copy.
        </p>
      </section>
    </div>
  );
}
