import type { NotFor } from "../api";
import { word } from "../word";

// Agents that don't get a hook, or not all of it, once per reason: a guard
// that is missing somewhere is never left unsaid.
export function NotForEveryone({ items }: { items: NotFor[] }) {
  if (items.length === 0) return null;
  const groups = new Map<string, NotFor[]>();
  for (const n of items) {
    const key = `${n.partly ? "only partly for" : "not for"} ${n.agent}`;
    groups.set(`${key}|${n.reason}`, [...(groups.get(`${key}|${n.reason}`) ?? []), n]);
  }
  return (
    <section aria-label="Not for every agent" className="rounded-lg border border-line p-3 text-sm leading-relaxed">
      <h3 className="font-medium text-ink">Not for every agent</h3>
      <ul className="mt-1.5 space-y-1.5 text-xs">
        {[...groups].map(([key, list]) => (
          <li key={key} className="break-words text-ink-dim">
            <span className="text-ink">
              hook {list.map((n) => n.artifact).join(", ")} — {key.split("|")[0]}
            </span>
            : {list[0].reason}
            {list
              .filter((n) => n.active)
              .map((n) => (
                <p key={n.artifact} className="mt-1 text-danger">
                  The copy of {n.artifact} installed before is still active there. To take it out everywhere, then sync again:{" "}
                  <code className="break-all font-mono">loadout rm --keep-store {word(n.artifact)}</code>
                </p>
              ))}
          </li>
        ))}
      </ul>
    </section>
  );
}
