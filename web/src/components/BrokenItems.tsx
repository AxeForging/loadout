import type { BrokenItem } from "../api";

// Items of the store whose files are missing or can't be used. The rest of
// the store keeps working, so this names them instead of failing the page.
export function BrokenItems({ items }: { items: BrokenItem[] }) {
  if (items.length === 0) return null;
  return (
    <div role="alert" className="rounded-lg border border-warn/60 p-3 text-sm leading-relaxed text-ink">
      <p className="font-medium text-warn">
        {items.length === 1 ? "1 item in your store can't be used" : `${items.length} items in your store can't be used`}
        {" "}— left out, everything else works.
      </p>
      <ul className="mt-1.5 space-y-1.5 font-mono text-xs">
        {items.map((b) => (
          <li key={`${b.kind}/${b.artifact}`} className="break-words">
            <span className="text-ink">
              {b.kind} {b.artifact}
            </span>
            <span className="text-ink-dim"> — {b.reason}</span>
            {b.active.map((c) => (
              <p key={c.agent + c.path} className="mt-1 text-danger">
                {c.unsure
                  ? `May be still active in ${c.agent}: look into ${c.path} yourself — ${c.unsure}`
                  : `Still active in ${c.agent}${c.edited ? ", and you changed it" : ""}: ${c.path} — remove that copy with “loadout rm ${c.edited ? "--force " : ""}${b.artifact}” in a terminal.`}
              </p>
            ))}
          </li>
        ))}
      </ul>
      <p className="mt-1.5 text-ink-dim">
        Fix what the reason names, or drop it with{" "}
        <code className="break-all font-mono text-xs text-ink">loadout rm {items[0].artifact}</code> in a terminal.
      </p>
    </div>
  );
}
