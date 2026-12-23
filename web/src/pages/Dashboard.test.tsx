import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { cleanup, screen } from "@testing-library/react";
import { Dashboard } from "./Dashboard";
import { api, type Overview } from "../api";
import { renderAt } from "../test/render";

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

vi.mock("../api", async () => (await import("../test/api")).apiWith("overview"));

// jsdom has no matchMedia. Answer "reduced motion" so the count-up numerals
// show their final value at once, as they do for a person with that setting.
beforeAll(() => {
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: true, media: query }));
});

const base: Overview = {
  store: { name: "team-kit", root: "/s", artifacts: 3 },
  agents: [
    { id: "claude-code", name: "Claude Code", installed: true, home: "/h/.claude" },
    { id: "cursor", name: "Cursor", installed: false, home: "/h/.cursor" },
  ],
  pending: 2,
  conflicts: 1,
  states: { "in-sync": 5, "drifted-local": 1, "drifted-store": 2, missing: 0 },
  broken: [],
};

describe("Dashboard", () => {
  it("names an item that can't be used, and doesn't call the store complete", async () => {
    vi.mocked(api.overview).mockResolvedValue({
      ...base,
      states: { "in-sync": 5 },
      broken: [{ artifact: "gone", kind: "skill", reason: "no such folder", active: [{ agent: "claude-code", path: "/home/you/.claude/skills/gone" }] }],
    });
    renderAt(Dashboard);

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("skill gone — no such folder");
    expect(screen.getByRole("alert")).toHaveTextContent("Still active in claude-code: /home/you/.claude/skills/gone — remove that copy with “loadout rm gone”");
    expect(alert).toHaveTextContent("loadout rm gone");
    expect(screen.queryByText("Every agent has exactly what is in your store.")).not.toBeInTheDocument();
  });

  it("names a file that can't be read once, with what was left out, and doesn't blame the items", async () => {
    const bad = { reason: "line 3: a comma too much", agent: "claude-code", file: "/home/you/.claude/settings.json", active: [] };
    vi.mocked(api.overview).mockResolvedValue({
      ...base,
      broken: [{ ...bad, artifact: "team", kind: "settings" }, { ...bad, artifact: "guard", kind: "hook" }],
    });
    renderAt(Dashboard);

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("stays as it is — claude-code: /home/you/.claude/settings.json");
    expect(alert).toHaveTextContent("line 3: a comma too much");
    expect(alert).toHaveTextContent("Left out for now: settings team, hook guard");
    expect(alert).not.toHaveTextContent("loadout rm");
  });

  it("each count is a link to exactly those items, labelled in plain words", async () => {
    vi.mocked(api.overview).mockResolvedValue(base);
    renderAt(Dashboard);

    expect(await screen.findByRole("link", { name: /1\s*◧?\s*edited here/ })).toHaveAttribute(
      "href",
      "/agents?state=drifted-local",
    );
    expect(screen.getByRole("link", { name: /update ready/ })).toHaveAttribute("href", "/agents?state=drifted-store");
    expect(screen.getByRole("link", { name: /up to date/ })).toHaveAttribute("href", "/agents");
    // A state with nothing in it is not offered.
    expect(screen.queryByRole("link", { name: /not installed/ })).not.toBeInTheDocument();
    expect(screen.queryByText(/drifted/)).not.toBeInTheDocument();
  });

  it("says so when every agent already has exactly what is in the store", async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...base, pending: 0, conflicts: 0, states: { "in-sync": 8 } });
    renderAt(Dashboard);

    expect(await screen.findByText("Every agent has exactly what is in your store.")).toBeInTheDocument();
  });

  it("shows what is there without a record, and that nothing differs", async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...base, pending: 0, conflicts: 0, states: { "in-sync": 8, unrecorded: 2 } });
    renderAt(Dashboard);

    expect(await screen.findByRole("link", { name: /2\s*▣?\s*already there/ })).toHaveAttribute("href", "/agents?state=unrecorded");
    expect(screen.getByText("Every agent has exactly what is in your store.")).toBeInTheDocument();
  });

  it("a first run explains the store and lists the ways to fill it", async () => {
    vi.mocked(api.overview).mockResolvedValue({
      ...base,
      store: { ...base.store, artifacts: 0 },
      pending: 0,
      conflicts: 0,
      states: {},
      broken: [],
    });
    renderAt(Dashboard);

    expect(await screen.findByText("Your store is empty.")).toBeInTheDocument();
    expect(screen.getByText(/writes nothing until you say so/i)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Follow a git repo" })).toHaveAttribute("href", "/sources");
    expect(screen.getByRole("link", { name: "Answer the Builder's questions" })).toHaveAttribute("href", "/builder");
  });

  it("a server error shows its message and a retry — not 'Cannot reach loadout' for a server that answered", async () => {
    vi.mocked(api.overview).mockRejectedValue(new Error("artifact vanished: no such file or directory"));
    renderAt(Dashboard);

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("artifact vanished: no such file or directory");
    expect(alert).not.toHaveTextContent(/not answering/i);
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});
