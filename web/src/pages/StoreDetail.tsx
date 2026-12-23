import { useState } from "react";
import type { CSSProperties } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { api } from "../api";
import { LoadError } from "../components/LoadError";
import { StateDetail } from "../components/StateDetail";
import { KindTag, needsAttention, stateOf } from "../components/StateBadge";

export function StoreDetail() {
  const { artifactId } = useParams({ from: "/store/$artifactId" });
  const detail = useQuery({
    queryKey: ["artifact", artifactId],
    queryFn: () => api.artifact(artifactId),
  });
  const status = useQuery({ queryKey: ["status"], queryFn: api.status });
  const [selected, setSelected] = useState<string | null>(null);
  const [openAgent, setOpenAgent] = useState<string | null>(null);

  const crumb = (
    <nav className="crate" aria-label="Breadcrumb">
      <Link to="/store" className="transition-colors hover:text-ink">
        store
      </Link>
      <span aria-hidden className="text-ink-faint">
        /
      </span>
      <span className="min-w-0 truncate normal-case tracking-normal text-ink-dim">{artifactId}</span>
    </nav>
  );

  if (detail.isLoading) return <p className="text-sm text-ink-faint">Loading…</p>;
  if (detail.isError)
    return (
      <div>
        {crumb}
        <div className="mt-6">
          <LoadError what={`“${artifactId}”`} error={detail.error} onRetry={() => void detail.refetch()} />
        </div>
      </div>
    );

  const { artifact, files } = detail.data!;
  const paths = Object.keys(files).sort();
  const active = selected && files[selected] !== undefined ? selected : paths[0];
  const lines = active ? files[active].split("\n").length : 0;
  const installs = (status.data?.rows ?? []).filter((r) => r.artifact === artifact.id && r.state !== "n/a");
  const openRow = installs.find((r) => r.agent === openAgent);
  const source = artifact.origin?.startsWith("source:") ? artifact.origin.slice("source:".length) : null;

  return (
    <div>
      {crumb}
      <header className="wipe mb-6 mt-3 flex flex-wrap items-center gap-3">
        <h1 className="min-w-0 break-words font-display text-[1.9rem] font-semibold leading-tight text-ink [overflow-wrap:anywhere]">
          {artifact.id}
        </h1>
        <KindTag kind={artifact.kind} />
        {source ? (
          <Link to="/sources" className="font-mono text-xs text-drift underline-offset-2 hover:underline">
            from {source}
          </Link>
        ) : null}
      </header>

      {installs.length > 0 ? (
        <section className="mb-6" aria-label="Installed on">
          <h2 className="crate">installed on</h2>
          <div className="mt-3 flex flex-wrap gap-2">
            {installs.map((r) => {
              const s = stateOf(r.state);
              const clickable = needsAttention(r.state);
              const isOpen = openAgent === r.agent;
              return (
                <button
                  key={r.agent}
                  type="button"
                  disabled={!clickable}
                  aria-expanded={clickable ? isOpen : undefined}
                  onClick={() => setOpenAgent(isOpen ? null : r.agent)}
                  title={clickable ? `${s.meaning} — show what differs` : s.meaning}
                  className="chip inline-flex items-center gap-2 font-mono text-xs disabled:cursor-default"
                  data-on={isOpen}
                >
                  <span className="text-ink">{r.agent}</span>
                  <span className={s.color}>
                    <span aria-hidden className="mr-1 text-[10px]">
                      {s.mark}
                    </span>
                    {s.label}
                  </span>
                </button>
              );
            })}
          </div>
          {openRow ? (
            <div className="mt-3">
              <StateDetail
                artifact={artifact.id}
                agent={openRow.agent}
                state={openRow.state}
                onClose={() => setOpenAgent(null)}
              />
            </div>
          ) : null}
        </section>
      ) : null}

      <div className="rise overflow-hidden rounded-2xl border border-line" style={{ "--i": 2 } as CSSProperties}>
        {/* file rail: folder-tab strip on top of the sheet */}
        <div className="flex flex-wrap items-center border-b border-line bg-surface/60">
          {paths.map((p) => (
            <button
              key={p}
              type="button"
              onClick={() => setSelected(p)}
              aria-pressed={p === active}
              className={`relative px-3.5 py-2 font-mono text-xs transition-colors ${
                p === active ? "text-ink" : "text-ink-dim hover:text-ink"
              }`}
            >
              {p}
              <span
                aria-hidden
                className="absolute inset-x-2 bottom-0 h-[2px] bg-ember transition-transform duration-200"
                style={{
                  transform: p === active ? "scaleX(1)" : "scaleX(0)",
                  transformOrigin: "left center",
                  transitionTimingFunction: "var(--ease-out-quart)",
                }}
              />
            </button>
          ))}
          <span className="ml-auto px-3.5 font-mono text-xs text-ink-faint tnum">{lines} lines</span>
        </div>
        <pre
          key={active}
          tabIndex={0}
          aria-label={`Contents of ${active ?? "file"}`}
          className="page max-h-[65vh] overflow-auto whitespace-pre-wrap break-words p-5 font-mono text-[13px] leading-relaxed text-ink-dim"
        >
          {active ? files[active] : "(empty)"}
        </pre>
      </div>

      <p className="mt-4 max-w-[65ch] text-xs leading-relaxed text-ink-faint">
        Read-only here. To change it, edit the file in your store on disk (
        <span className="break-all font-mono">{artifact.path}</span>) — the change then shows up as “update
        ready” for you to review.
      </p>
    </div>
  );
}
