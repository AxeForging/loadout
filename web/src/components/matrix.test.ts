import { describe, expect, it } from "vitest";
import { ATTENTION, agentsIn, matches, pivot, worstState } from "./matrix";

const rows = [
  { artifact: "a", kind: "skill", agent: "claude-code", state: "in-sync" },
  { artifact: "a", kind: "skill", agent: "codex", state: "drifted-store" },
  { artifact: "b", kind: "hook", agent: "claude-code", state: "drifted-local" },
  { artifact: "b", kind: "hook", agent: "codex", state: "n/a" },
  { artifact: "c", kind: "skill", agent: "claude-code", state: "in-sync" },
  { artifact: "c", kind: "skill", agent: "codex", state: "conflict" },
  { artifact: "d", kind: "command", agent: "claude-code", state: "in-sync" },
];

describe("matrix", () => {
  const { agents, items } = pivot(rows);
  const byId = Object.fromEntries(items.map((i) => [i.id, i]));

  it("pivots status rows into one item per artifact with a cell per agent", () => {
    expect(agents).toEqual(["claude-code", "codex"]);
    expect(items.map((i) => i.id)).toEqual(["a", "b", "c", "d"]);
    expect(byId.a.cells).toEqual({ "claude-code": "in-sync", codex: "drifted-store" });
  });

  it("summarises an item by its most urgent state, not its first or its commonest", () => {
    expect(worstState(byId.a)).toBe("drifted-store");
    expect(worstState(byId.b)).toBe("drifted-local");
    expect(worstState(byId.c)).toBe("conflict");
    expect(worstState(byId.d)).toBe("in-sync");
    expect(worstState({ id: "x", kind: "hook", cells: { codex: "n/a" } })).toBe("n/a");
  });

  it("names the agents an item has a given state on", () => {
    expect(agentsIn(byId.a, "drifted-store")).toEqual(["codex"]);
    expect(agentsIn(byId.a, "conflict")).toEqual([]);
  });

  it("'needs attention' keeps anything that differs and drops what is only up to date or unsupported", () => {
    const ids = (f: string | null, q = "") => items.filter((i) => matches(i, f, q)).map((i) => i.id);
    expect(ids(ATTENTION)).toEqual(["a", "b", "c"]);
    expect(ids("conflict")).toEqual(["c"]);
    expect(ids(null)).toEqual(["a", "b", "c", "d"]);
    // text narrows by name or kind, case-insensitively, combined with the state filter
    expect(ids(null, "HOOK")).toEqual(["b"]);
    expect(ids(ATTENTION, "skill")).toEqual(["a", "c"]);
    expect(ids("conflict", "zzz")).toEqual([]);
    expect(ids(null, "  ")).toEqual(["a", "b", "c", "d"]);
  });
});
