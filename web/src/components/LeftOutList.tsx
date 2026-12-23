import type { LeftOut } from "../api";
import { quote, word } from "../word";

const kinds: Record<LeftOut["kind"], [one: string, many: string]> = {
  skill: ["skill", "skills"],
  command: ["command", "commands"],
  instruction: ["instruction", "instructions"],
  hook: ["hook", "hooks"],
  mcp: ["MCP server", "MCP servers"],
  settings: ["settings file", "settings files"],
};

// In the order they are shown: what you could have first.
const why: Record<LeftOut["reason"], string> = {
  new: "new in the repo",
  "kept-back": "kept back: you said no to this version",
  "not-taken": "in the repo, you don't have it",
  "name-taken": "you already have an item with this name from somewhere else",
  "same-name": "several folders have this name",
  "bad-name": "needs another name here (lowercase letters, digits and dashes)",
  unreadable: "it can't be used",
};

/** What a repo holds that you don't have, one line per kind and reason. */
export function LeftOutList({ source, items }: { source: string; items: LeftOut[] }) {
  const lines = (Object.keys(why) as LeftOut["reason"][]).flatMap((reason) =>
    (Object.keys(kinds) as LeftOut["kind"][]).map((kind) => ({
      reason,
      kind,
      names: items
        .filter((i) => i.reason === reason && i.kind === kind)
        .map((i) => (i.problem ? `${quote(i.name)} (${i.problem})` : quote(i.name))),
    })),
  );
  const renames = items.filter((i) => i.reason === "bad-name");
  if (items.length === 0) return null;
  return (
    <ul aria-label="In the repo, not in your store" className="space-y-1 font-mono text-xs text-ink-dim">
      {lines
        .filter((l) => l.names.length > 0)
        .map((l) => (
          <li key={`${l.reason}-${l.kind}`} className="break-words">
            {l.names.length} {kinds[l.kind][l.names.length === 1 ? 0 : 1]}:{" "}
            <span className="text-ink">{l.names.join(", ")}</span> — {why[l.reason]}
          </li>
        ))}
      {renames.map((i) => (
        <li key={`as-${i.kind}/${i.name}`}>
          To take {quote(i.name)} under a name of yours, in a terminal:
          <TakeAs source={source} item={i} />
        </li>
      ))}
    </ul>
  );
}

/** The command that takes an item under another name. */
export const TakeAs = ({ source, item }: { source: string; item: LeftOut }) => (
  <code className="block text-ink [overflow-wrap:anywhere]">
    loadout source import {word(source)} {word(`${item.kind}/${item.name}`)} --as {"<name>"}
    {item.kind === "settings" ? " --settings <names>" : ""}
  </code>
);
