import { cameFrom } from "../word";
import { useState } from "react";
import type { CSSProperties } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { api } from "../api";
import { PageHeader } from "../components/Layout";
import { OwnSettings } from "../components/OwnSettings";
import { LoadError } from "../components/LoadError";
import { agentsIn, pivot, worstState } from "../components/matrix";
import { KindGlyph, StateBadge, needsAttention, stateOf, stateOrder } from "../components/StateBadge";

// Every way something gets into the store, in one place. Only some of them
// are forms in this UI today — the rest name the exact terminal command
// instead of leaving people to hunt for a button that does not exist.
export function AddToStore({ defaultOpen = false }: { defaultOpen?: boolean }) {
  const [open, setOpen] = useState(defaultOpen);
  const [own, setOwn] = useState(false);
  const link = "text-ember underline-offset-2 transition-colors hover:text-ember-bright hover:underline";
  return (
    <section className="mb-6 rounded-lg border border-line">
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        className="flex w-full items-center gap-2 rounded-lg px-4 py-2.5 text-left text-sm font-medium text-ink"
      >
        <span aria-hidden className="font-mono text-ember">
          {open ? "−" : "+"}
        </span>
        Add to the store
      </button>
      {open ? (
        <dl className="grid gap-x-6 gap-y-3 border-t border-line px-4 py-4 text-sm sm:grid-cols-[max-content_1fr]">
          <dt className="font-medium text-ink">A team's kit</dt>
          <dd className="text-ink-dim">
            <Link to="/sources" className={link}>
              Follow a git repo
            </Link>{" "}
            — you get its skills, commands, instructions, settings, hooks and MCP servers, and hear about updates.
          </dd>
          <dt className="font-medium text-ink">Settings you have now</dt>
          <dd className="min-w-0 text-ink-dim">
            <button type="button" aria-expanded={own} onClick={() => setOwn((o) => !o)} className={link}>
              Choose from your agents' settings
            </button>{" "}
            — by name; secrets stay out.
            {own ? (
              <div className="mt-3">
                <OwnSettings />
              </div>
            ) : null}
          </dd>
          <dt className="font-medium text-ink">An MCP server</dt>
          <dd className="text-ink-dim">
            <Link to="/mcp" className={link}>
              Add an MCP server
            </Link>{" "}
            — a short form.
          </dd>
          <dt className="font-medium text-ink">A whole starter kit</dt>
          <dd className="text-ink-dim">
            <Link to="/builder" className={link}>
              Answer the Builder's questions
            </Link>{" "}
            — it writes skills, instructions and commands for you.
          </dd>
          <dt className="font-medium text-ink">A teammate's bundle</dt>
          <dd className="text-ink-dim">
            <Link to="/export" className={link}>
              Import a bundle
            </Link>{" "}
            — a file or pasted YAML.
          </dd>
          <dt className="font-medium text-ink">One skill, instruction, command or hook</dt>
          <dd className="text-ink-dim">
            Not in this UI yet. In a terminal, this works as it is:
            <code className="my-1.5 block overflow-x-auto whitespace-nowrap rounded-md border border-line bg-surface px-3 py-2 font-mono text-[13px] text-ink">
              loadout new skill my-first-skill
            </code>
            It creates the file in your store for you to edit, and shows up here. For the others, swap{" "}
            <code className="font-mono text-xs text-ink">skill</code> for{" "}
            <code className="font-mono text-xs text-ink">instruction</code>,{" "}
            <code className="font-mono text-xs text-ink">command</code> or{" "}
            <code className="font-mono text-xs text-ink">hook</code>. Already wrote one inside an agent? Bring it in
            with <code className="whitespace-nowrap font-mono text-xs text-ink">loadout add</code> and its path.
          </dd>
        </dl>
      ) : null}
    </section>
  );
}

export function StorePage() {
  const artifacts = useQuery({ queryKey: ["artifacts"], queryFn: api.artifacts });
  // Install state is a nicety on this page: if it fails, the list still shows.
  const status = useQuery({ queryKey: ["status"], queryFn: api.status });
  const [kind, setKind] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [attentionOnly, setAttentionOnly] = useState(false);

  const all = artifacts.data ?? [];
  const kinds = [...new Set(all.map((a) => a.kind))];
  const q = query.trim().toLowerCase();
  const matrix = new Map(pivot(status.data?.rows ?? []).items.map((it) => [it.id, it]));
  // What needs a look comes first, most urgent on top; everything else keeps
  // the store's own order. Thirty "up to date" rows no longer bury the five
  // that want a decision.
  const urgency = (id: string) => {
    const item = matrix.get(id);
    const worst = item ? worstState(item) : "in-sync";
    return needsAttention(worst) ? stateOrder.indexOf(worst) : stateOrder.length;
  };
  const wantsAttention = (id: string) => urgency(id) < stateOrder.length;
  const attentionCount = all.filter((a) => wantsAttention(a.id)).length;
  const shown = all
    .filter(
      (a) =>
        (!kind || a.kind === kind) &&
        (!attentionOnly || wantsAttention(a.id)) &&
        (!q || a.id.toLowerCase().includes(q) || (a.origin ?? "").toLowerCase().includes(q)),
    )
    .map((a, i) => ({ a, i }))
    .sort((x, y) => urgency(x.a.id) - urgency(y.a.id) || x.i - y.i)
    .map(({ a }) => a);

  return (
    <div>
      <PageHeader
        crate="armory / store"
        title="Store"
        sub="Everything loadout keeps for you — skills, instructions, commands, hooks, settings, MCP servers. Your agents get copies of these when you apply changes."
      />

      {artifacts.isLoading ? (
        <p className="text-sm text-ink-faint">Loading…</p>
      ) : artifacts.isError ? (
        <LoadError what="your store" error={artifacts.error} onRetry={() => void artifacts.refetch()} />
      ) : all.length === 0 ? (
        <>
          <p className="mb-5 max-w-[65ch] text-sm text-ink-dim">
            Your store is empty. Pick how you want to fill it:
          </p>
          <AddToStore defaultOpen />
        </>
      ) : (
        <>
          <AddToStore />
          <div className="rise mb-5 flex flex-wrap items-center gap-2">
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Find by name or source…"
              aria-label="Find an item by name or source"
              className="field w-full sm:w-64"
            />
            {attentionCount > 0 ? (
              <button
                type="button"
                className="chip font-mono text-xs"
                data-on={attentionOnly}
                aria-pressed={attentionOnly}
                onClick={() => setAttentionOnly((v) => !v)}
              >
                needs attention <span className="tnum text-ink-faint">{attentionCount}</span>
              </button>
            ) : null}
            {kinds.length > 1 ? (
              <>
                <button
                  type="button"
                  className="chip font-mono text-xs"
                  data-on={kind === null}
                  aria-pressed={kind === null}
                  onClick={() => setKind(null)}
                >
                  all <span className="tnum text-ink-faint">{all.length}</span>
                </button>
                {kinds.map((k) => (
                  <button
                    key={k}
                    type="button"
                    className="chip inline-flex items-center gap-1.5 font-mono text-xs"
                    data-on={kind === k}
                    aria-pressed={kind === k}
                    onClick={() => setKind(kind === k ? null : k)}
                  >
                    <KindGlyph kind={k} />
                    {k} <span className="tnum text-ink-faint">{all.filter((a) => a.kind === k).length}</span>
                  </button>
                ))}
              </>
            ) : null}
          </div>

          {shown.length === 0 ? (
            <p className="text-sm text-ink-dim">
              Nothing matches{query ? ` “${query}”` : ""}
              {kind ? ` among ${kind}s` : ""}
              {attentionOnly ? " that needs attention" : ""}.{" "}
              <button
                type="button"
                className="text-ember underline-offset-2 hover:underline"
                onClick={() => {
                  setQuery("");
                  setKind(null);
                  setAttentionOnly(false);
                }}
              >
                Show all {all.length}
              </button>
            </p>
          ) : (
            <ul key={kind ?? "all"} className="divide-y divide-line border-y border-line">
              {shown.map((a, i) => {
                const item = matrix.get(a.id);
                const worst = item ? worstState(item) : null;
                const where = item && worst ? agentsIn(item, worst) : [];
                const source = cameFrom(a.origin);
                return (
                  <li key={a.id} className="wipe" style={{ "--i": Math.min(i, 12) } as CSSProperties}>
                    <Link
                      to="/store/$artifactId"
                      params={{ artifactId: a.id }}
                      className="brk group flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg py-3 pl-1 pr-2 transition-colors hover:bg-surface/50"
                    >
                      <KindGlyph kind={a.kind} className="flex-none text-ink-faint transition-colors group-hover:text-ember" />
                      <span
                        className="min-w-0 flex-1 basis-56 truncate font-mono text-sm text-ink transition-colors group-hover:text-ember-bright"
                        title={a.id}
                      >
                        {a.id}
                      </span>
                      <span className="w-24 font-mono text-xs text-ink-dim">{a.kind}</span>
                      <span className={`truncate font-mono text-xs text-ink-faint sm:w-44 ${source ? "" : "max-sm:hidden"}`}>
                        {source ? `from ${source}` : ""}
                      </span>
                      <span className="flex w-full flex-wrap items-center gap-x-2 lg:w-80">
                        {worst && worst !== "n/a" ? (
                          <>
                            <StateBadge state={worst} />
                            {needsAttention(worst) ? (
                              <span className="text-xs text-ink-dim">
                                on {where.length === 1 ? where[0] : `${where.length} agents`} · {stateOf(worst).next}
                              </span>
                            ) : null}
                          </>
                        ) : null}
                      </span>
                    </Link>
                  </li>
                );
              })}
            </ul>
          )}
        </>
      )}
    </div>
  );
}
