import type { BrokenItem } from "../api";
import { word } from "../word";

// Items of the store whose files are missing or can't be used. The rest of
// the store keeps working, so this names them instead of failing the page.
// The same goes for a file of an agent that can't be read.
export function BrokenItems({ items: all }: { items: BrokenItem[] }) {
  const items = all.filter((b) => !b.agent);
  const files = [...new Set(all.filter((b) => b.agent).map((b) => `${b.agent}: ${b.file}`))];
  return (
    <>
      {files.map((name) => (
        <BadFile key={name} name={name} items={all.filter((b) => `${b.agent}: ${b.file}` === name)} />
      ))}
      <BadItems items={items} />
    </>
  );
}

function BadFile({ name, items }: { name: string; items: BrokenItem[] }) {
  return (
    <div role="alert" className="mb-3 rounded-lg border border-warn/60 p-3 text-sm leading-relaxed text-ink last:mb-0">
      <p className="break-words font-medium text-warn">
        A file can't be read and stays as it is — <span className="break-all font-mono text-xs">{name}</span>
      </p>
      <p className="mt-1.5 break-words font-mono text-xs text-ink-dim">{items[0].reason}</p>
      <p className="mt-1.5 text-ink-dim">
        Left out for now: {items.map((b) => `${b.kind} ${b.artifact}`).join(", ")}. Fix that file, then look again.
        Everything else works.
      </p>
    </div>
  );
}

function BadItems({ items }: { items: BrokenItem[] }) {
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
                  : `Still active in ${c.agent}${c.edited ? ", and you changed it" : ""}: ${c.path} — remove that copy with “loadout rm ${c.edited ? "--force " : ""}${word(b.artifact)}” in a terminal.`}
              </p>
            ))}
          </li>
        ))}
      </ul>
      <p className="mt-1.5 text-ink-dim">
        Fix what the reason names, or drop it with{" "}
        <code className="break-all font-mono text-xs text-ink">loadout rm {word(items[0].artifact)}</code> in a terminal.
      </p>
    </div>
  );
}
