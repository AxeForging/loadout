import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { SyncDock } from "./SyncDock";
import { api, type Overview, type SyncPlan } from "../api";

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

vi.mock("../api", async () =>
  (await import("../test/api")).apiWith(
    "overview",
    "status",
    "syncPlan",
    "syncApply",
    "diff",
  ),
);

function renderWithClient() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <SyncDock />
    </QueryClientProvider>,
  );
}

async function openReview() {
  renderWithClient();
  await userEvent.click(await screen.findByRole("button", { name: "Review changes" }));
}

const overviewWithConflict: Overview = {
  store: { name: "test", root: "/store", artifacts: 1 },
  agents: [],
  pending: 0,
  conflicts: 1,
  states: { conflict: 1 },
  broken: [],
};

const planWithConflict: SyncPlan = {
  token: "tok-abcdef12", // gitleaks:allow (fake plan token)
  changes: [],
  conflicts: [{ op: "conflict", agent: "claude-code", artifact: "plan", relPath: "commands/plan.md" }],
  broken: [],
  review: [],
  asks: [],
};

const overviewWithPending: Overview = {
  store: { name: "test", root: "/store", artifacts: 1 },
  agents: [],
  pending: 1,
  conflicts: 0,
  states: { missing: 1 },
  broken: [],
};

const planWithBroken: SyncPlan = {
  token: "p1",
  changes: [{ op: "update", agent: "claude-code", artifact: "context7", relPath: ".claude.json" }],
  conflicts: [],
  broken: [{ artifact: "gone", kind: "skill", reason: "no such folder", active: [{ agent: "claude-code", path: "/home/you/.claude/skills/gone" }] }],
  review: [],
  asks: [],
};

const planWithUpdate: SyncPlan = {
  token: "tok-abcdef12", // gitleaks:allow (fake plan token)
  changes: [{ op: "update", agent: "claude-code", artifact: "context7", relPath: ".claude.json" }],
  conflicts: [],
  broken: [],
  review: [],
  asks: [],
};

// The same skill going to three agents, plus one MCP entry on a single agent.
const planAcrossAgents: SyncPlan = {
  token: "tok-abcdef12", // gitleaks:allow (made-up plan token)
  changes: [
    { op: "update", agent: "claude-code", artifact: "code-review", relPath: "skills/code-review/SKILL.md" },
    { op: "update", agent: "codex", artifact: "code-review", relPath: "skills/code-review/SKILL.md" },
    { op: "create", agent: "gemini-cli", artifact: "code-review", relPath: "skills/code-review/SKILL.md" },
    { op: "update", agent: "cursor", artifact: "code-review", relPath: "skills/code-review/SKILL.md" },
    { op: "update", agent: "claude-code", artifact: "context7", relPath: ".claude.json" },
  ],
  conflicts: [],
  broken: [],
  review: [],
  asks: [],
};

describe("SyncDock", () => {
  beforeEach(() => {
    // Not every server answer is needed for the bar to work.
    vi.mocked(api.status).mockRejectedValue(new Error("not loaded"));
  });

  it("shows in full what will run or be allowed, before anything is written", async () => {
    const long = `sh -c "${"x".repeat(200)} | sh"`;
    vi.mocked(api.overview).mockResolvedValue(overviewWithPending);
    vi.mocked(api.syncPlan).mockResolvedValue({
      ...planWithUpdate,
      conflicts: [{ op: "conflict", agent: "claude-code", artifact: "plan", relPath: "commands/plan.md" }],
      review: [
        { artifact: "db", kind: "mcp", agents: ["claude-code", "cursor"], does: "runs", what: `MCP server db starts ${long}` },
        { artifact: "team", kind: "settings", agents: ["claude-code"], does: "allows", what: "permissions.allow: Bash(*)" },
        { artifact: "guard", kind: "settings", agents: ["claude-code"], does: "removes", what: "protection that goes away: permissions.deny: Read(.env)" },
        { artifact: "plan", kind: "command", agents: ["claude-code"], does: "runs", what: "runs when it is used: `git status`", onlyIfReplaced: true },
      ],
    });
    await openReview();

    const box = await screen.findByRole("region", { name: "What this can run or allow" });
    expect(box).toHaveTextContent(long);
    expect(box).toHaveTextContent("mcp db, in claude-code, cursor");
    expect(box).toHaveTextContent("permissions.allow: Bash(*)");
    expect(box).toHaveTextContent("! removesprotection that goes away: permissions.deny: Read(.env)");
    // A file of mine that is kept runs nothing new; replacing it does.
    expect(box).not.toHaveTextContent("git status");
    expect(screen.getByText("3 lines at the top say what this can run or allow")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("checkbox"));
    expect(box).toHaveTextContent("git status");
    expect(api.syncApply).not.toHaveBeenCalled();
  });

  it("adds no such box for plain text", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithPending);
    vi.mocked(api.syncPlan).mockResolvedValue(planWithUpdate);
    await openReview();
    await screen.findByRole("button", { name: "Write 1 file" });
    expect(screen.queryByRole("region", { name: "What this can run or allow" })).not.toBeInTheDocument();
  });

  it("names an item that can't be used and still offers the rest", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithPending);
    vi.mocked(api.syncPlan).mockResolvedValue(planWithBroken);
    await openReview();

    expect(await screen.findByRole("alert")).toHaveTextContent("skill gone — no such folder");
    expect(screen.getByRole("alert")).toHaveTextContent("Still active in claude-code: /home/you/.claude/skills/gone — remove that copy with “loadout rm gone”");
    expect(screen.getByRole("button", { name: "Write 1 file" })).toBeEnabled();
  });

  it("lists one row per item and action, naming its agents — not one row per agent", async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overviewWithPending, pending: 5 });
    vi.mocked(api.syncPlan).mockResolvedValue(planAcrossAgents);
    vi.mocked(api.diff).mockImplementation(async ({ agent }) => [
      { agent: agent!, artifact: "code-review", relPath: "skills/code-review/SKILL.md", diff: `@@ -1 +1 @@\n+for ${agent}` },
    ]);
    await openReview();

    const rows = (await screen.findAllByRole("button", { expanded: false })).map((b) => b.textContent);
    expect(rows).toHaveLength(3);
    expect(rows[0]).toMatch(/~ update.*code-review.*in 3 agents: claude-code, codex, cursor/);
    expect(rows[1]).toMatch(/\+ install.*code-review.*in gemini-cli/);
    expect(rows[2]).toMatch(/~ update.*context7.*\.claude\.json · in claude-code/);
    // The totals still count every file that will be written.
    expect(screen.getByRole("heading", { name: /will be written into your agents — 3 items, 5 files/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Write 5 files" })).toBeEnabled();

    // One click shows a diff; any other agent's is one more, and is really that agent's.
    await userEvent.click(screen.getByRole("button", { name: /~ update.*code-review/ }));
    expect(api.diff).toHaveBeenLastCalledWith({ artifact: "code-review", agent: "claude-code" });
    expect(await screen.findByText("+for claude-code")).toBeInTheDocument();

    const pick = screen.getByRole("group", { name: "Agent to compare for code-review" });
    await userEvent.click(within(pick).getByRole("button", { name: "cursor" }));
    expect(api.diff).toHaveBeenLastCalledWith({ artifact: "code-review", agent: "cursor" });
    expect(await screen.findByText("+for cursor")).toBeInTheDocument();
    expect(screen.queryByText("+for claude-code")).not.toBeInTheDocument();
    expect(within(pick).getByRole("button", { name: "cursor" })).toHaveAttribute("aria-pressed", "true");
  });

  it("counts items in the closed bar, so its number matches what the lists show", async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overviewWithPending, pending: 12, conflicts: 3 });
    vi.mocked(api.status).mockResolvedValue({
      rows: [
        ...["claude-code", "codex", "cursor"].map((agent) => ({ artifact: "a", kind: "skill", agent, state: "drifted-store" })),
        { artifact: "b", kind: "skill", agent: "codex", state: "missing" },
        { artifact: "c", kind: "skill", agent: "codex", state: "drifted-local" },
        { artifact: "d", kind: "skill", agent: "codex", state: "in-sync" },
      ],
      skips: [], broken: [],
    });
    renderWithClient();

    const bar = await screen.findByRole("region", { name: "Pending changes" });
    await waitFor(() => expect(bar).toHaveTextContent("2 items to install or update — 12 files across your agents"));
    expect(bar).toHaveTextContent("3 of your files kept");
  });

  it("still says how much is pending when the per-item status cannot be loaded", async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overviewWithPending, pending: 12 });
    renderWithClient();

    expect(await screen.findByText(/changes ready for your agents/)).toBeInTheDocument();
  });

  it("after replacing, the done message says so — it does not stay silent about the loss", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithConflict);
    vi.mocked(api.syncPlan).mockResolvedValue(planWithConflict);
    vi.mocked(api.syncApply).mockResolvedValue({ applied: 1 });
    await openReview();
    const box = await screen.findByRole("checkbox", { name: /replace my file/i });
    // The warning states the loss and the way back, without repeating the paths listed above it.
    expect(box).toHaveAccessibleName(/would leave your agents.*copy is saved first.*loadout restore/i);
    expect(box).not.toHaveAccessibleName(/commands\/plan\.md/);
    await userEvent.click(box);
    await userEvent.click(screen.getByRole("button", { name: /^Write 1 file — replacing 1 of mine$/ }));

    const done = await screen.findByRole("status");
    expect(done).toHaveTextContent("1 of yours was replaced.");
    expect(done).not.toHaveTextContent(/kept/);
    expect(done).toHaveTextContent(/loadout restore/);
  });

  it("expands a plan row into the exact diff apply would write", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithPending);
    vi.mocked(api.syncPlan).mockResolvedValue(planWithUpdate);
    vi.mocked(api.diff).mockResolvedValue([
      {
        agent: "claude-code",
        artifact: "context7",
        relPath: ".claude.json",
        diff: "--- a/.claude.json\n+++ b/.claude.json\n+  \"context7\": {}",
      },
    ]);
    await openReview();
    await userEvent.click(await screen.findByRole("button", { name: /\.claude\.json/ }));

    expect(api.diff).toHaveBeenCalledWith({ artifact: "context7", agent: "claude-code" });
    expect(await screen.findByText('+ "context7": {}')).toBeInTheDocument();

    // Collapses again on a second click.
    await userEvent.click(screen.getByRole("button", { name: /\.claude\.json/ }));
    expect(screen.queryByText('+ "context7": {}')).not.toBeInTheDocument();
  });

  it("surfaces a conflict-only state even with zero pending changes", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithConflict);
    renderWithClient();

    expect(await screen.findByText(/of yours differ from the store — kept until you decide/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Review changes" })).toBeInTheDocument();
  });

  it("keeps the apply disabled until the overwrite box is checked, and forwards the flag", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithConflict);
    vi.mocked(api.syncPlan).mockResolvedValue(planWithConflict);
    vi.mocked(api.syncApply).mockResolvedValue({ applied: 1 });
    await openReview();

    // The conflicting file is listed; with nothing to write, apply is disabled.
    await waitFor(() => expect(screen.getByText("commands/plan.md · in claude-code")).toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Nothing to write" })).toBeDisabled();

    // Opting in promotes the conflict and forwards overwriteConflicts=true.
    await userEvent.click(screen.getByRole("checkbox"));
    const apply = screen.getByRole("button", { name: "Write 1 file — replacing 1 of mine" });
    expect(apply).toBeEnabled();
    await userEvent.click(apply);

    expect(api.syncApply).toHaveBeenCalledWith("tok-abcdef12", true, []);
  });

  it("labels a local edit as kept, and as replaced once overwrite is checked", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithConflict);
    vi.mocked(api.syncPlan).mockResolvedValue({
      token: "tok-abcdef12", // gitleaks:allow (made-up plan token)
      changes: [],
      conflicts: [{ op: "overwrite-local", agent: "claude-code", artifact: "conventions", relPath: "CLAUDE.md" }],
      broken: [],
      review: [],
      asks: [],
    });
    await openReview();
    expect(await screen.findByText("= your edit")).toBeInTheDocument();
    expect(screen.getByText(/1 of yours kept/)).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /kept exactly as it is — 1/i })).toBeInTheDocument();
    expect(screen.queryByText("= your file")).not.toBeInTheDocument();
    // The way to keep the edit for good is named, with this file's own ids.
    expect(screen.getByText("loadout adopt conventions --agent claude-code")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("checkbox", { name: /replace my file with the store's version/i }));
    expect(screen.getByText("! replace")).toBeInTheDocument();
    // No part of the review may still claim the file is kept.
    expect(screen.getByText(/1 of yours replaced/)).toBeInTheDocument();
    expect(screen.queryByText(/of yours kept/)).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /will be replaced — 1/i })).toBeInTheDocument();
    expect(screen.queryByText("= your edit")).not.toBeInTheDocument();
  });
  // Regression: after an apply that held files back, the bar still said
  // "Agents are up to date" — false, and no word on how to undo.
  it("after applying, says what was kept and how to undo — never 'up to date' with files held back", async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overviewWithPending, conflicts: 1 });
    vi.mocked(api.syncPlan).mockResolvedValue({
      token: "tok-abcdef12", // gitleaks:allow (made-up plan token)
      changes: planWithUpdate.changes,
      conflicts: [{ op: "overwrite-local", agent: "claude-code", artifact: "conventions", relPath: "CLAUDE.md" }],
      broken: [],
      review: [],
      asks: [],
    });
    vi.mocked(api.syncApply).mockResolvedValue({ applied: 1 });
    renderWithClient();

    await userEvent.click(await screen.findByRole("button", { name: /review/i }));
    await userEvent.click(await screen.findByRole("button", { name: "Write 1 file" }));

    const done = await screen.findByRole("status");
    expect(done).toHaveTextContent(/1 file/);
    expect(done).toHaveTextContent(/1 kept/i);
    expect(done).not.toHaveTextContent(/replaced\./);
    expect(done).toHaveTextContent(/loadout restore/);
    expect(done).not.toHaveTextContent(/up to date/i);
    expect(api.syncApply).toHaveBeenCalledWith("tok-abcdef12", false, []);
  });

  // Regression: a failed plan (server stopped, broken store) left the button
  // silently doing nothing.
  it("says why when the review cannot be prepared", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithPending);
    vi.mocked(api.syncPlan).mockRejectedValue(new Error("artifact vanished-skill: no such file or directory"));
    renderWithClient();

    await userEvent.click(await screen.findByRole("button", { name: /review/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent("artifact vanished-skill: no such file or directory");
  });

  it("Escape cancels the review without writing anything", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithPending);
    vi.mocked(api.syncPlan).mockResolvedValue(planWithUpdate);
    await openReview();
    await screen.findByRole("heading", { name: /nothing has been written yet/i });
    await userEvent.keyboard("{Escape}");

    expect(screen.queryByRole("heading", { name: /nothing has been written yet/i })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Review changes" })).toBeInTheDocument();
    expect(api.syncApply).not.toHaveBeenCalled();
  });

  it("names the settings a write would change on disk — names only", async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overviewWithPending, pending: 2 });
    vi.mocked(api.syncPlan).mockResolvedValue({
      token: "tok-abcdef12", // gitleaks:allow (made-up plan token)
      changes: [
        { op: "update", agent: "claude-code", artifact: "context7", relPath: ".claude.json", changedKeys: ["mcpServers.context7.command", "mcpServers.context7.env.API_KEY"] },
        { op: "update", agent: "codex", artifact: "context7", relPath: "config.toml" },
      ],
      conflicts: [],
      broken: [],
      review: [],
      asks: [],
    });
    await openReview();

    // Visible on the row itself, before any diff is opened, and tied to the agent it concerns.
    const row = await screen.findByRole("button", { name: /context7/ });
    expect(row).toHaveTextContent(
      "changes settings you have now in claude-code: mcpServers.context7.command, mcpServers.context7.env.API_KEY",
    );
    expect(row).not.toHaveTextContent(/settings you have now in codex/);
  });

  it("names the values it keeps in a settings file, with that file's diff only, and offers no adopt", async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overviewWithPending, conflicts: 2 });
    vi.mocked(api.syncPlan).mockResolvedValue({
      token: "t1",
      changes: [{ op: "update", agent: "claude-code", artifact: "team", relPath: "settings.json", changedKeys: ["env.B"] }],
      conflicts: [
        { op: "overwrite-local", agent: "claude-code", artifact: "team", relPath: "settings.json", changedKeys: ["model"] },
        { op: "conflict", agent: "claude-code", artifact: "team", relPath: "settings.json", changedKeys: ["theme"] },
      ],
      broken: [],
      review: [],
      asks: [],
    });
    vi.mocked(api.diff).mockResolvedValue([
      { agent: "claude-code", artifact: "team", relPath: "settings.json", diff: "+written-line", held: false, shared: true },
      { agent: "claude-code", artifact: "team", relPath: "settings.json", diff: "-kept-line", held: true, shared: true },
    ]);
    await openReview();

    const edit = await screen.findByRole("button", { name: /your edit/ });
    expect(edit).toHaveTextContent("yours is kept: model");
    expect(screen.getByRole("button", { name: /your file/ })).toHaveTextContent("yours is kept: theme");
    expect(screen.queryByText(/loadout adopt/)).not.toBeInTheDocument();

    await userEvent.click(edit);
    expect(await screen.findByText(/kept-line/)).toBeInTheDocument();
    expect(screen.queryByText(/written-line/)).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("checkbox"));
    expect(screen.getByRole("button", { name: /! replace/ })).toHaveTextContent("replaces yours: model");
  });

  it("says nothing about settings when a write changes none", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithPending);
    vi.mocked(api.syncPlan).mockResolvedValue(planWithUpdate);
    await openReview();

    expect(await screen.findByRole("button", { name: /context7/ })).not.toHaveTextContent(/settings you have now/);
  });

  // Regression: a file that changed while the review was open was left alone
  // by the server, and the person only saw a lower "wrote N" count.
  it("says which files were not written because they changed during the review, why, and what to do", async () => {
    vi.mocked(api.overview).mockResolvedValue({ ...overviewWithPending, pending: 5 });
    vi.mocked(api.syncPlan).mockResolvedValue(planAcrossAgents);
    vi.mocked(api.syncApply).mockResolvedValue({
      applied: 4,
      held: [
        { op: "held", agent: "codex", artifact: "code-review", relPath: "skills/code-review/SKILL.md", reason: "changed while loadout was waiting for the answer" },
      ],
    });
    await openReview();
    await userEvent.click(await screen.findByRole("button", { name: "Write 5 files" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("1 file not written — it changed on disk while this review was open.");
    expect(alert).toHaveTextContent("codex · skills/code-review/SKILL.md — changed while loadout was waiting for the answer");
    expect(alert).toHaveTextContent(/nothing was lost/i);
    expect(screen.getByRole("status")).toHaveTextContent("Wrote 4 files.");

    // The next step is one click: a fresh review of things as they are now.
    await userEvent.click(within(alert).getByRole("button", { name: "Review again" }));
    expect(api.syncPlan).toHaveBeenCalledTimes(2);
    expect(await screen.findByRole("heading", { name: /nothing has been written yet/i })).toBeInTheDocument();
  });

  it("does not count a held file of mine as replaced", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithConflict);
    vi.mocked(api.syncPlan).mockResolvedValue(planWithConflict);
    vi.mocked(api.syncApply).mockResolvedValue({
      applied: 0,
      held: [{ op: "held", agent: "claude-code", artifact: "plan", relPath: "commands/plan.md", reason: "changed while loadout was waiting for the answer" }],
    });
    await openReview();
    await userEvent.click(await screen.findByRole("checkbox", { name: /replace my file/i }));
    await userEvent.click(screen.getByRole("button", { name: /replacing 1 of mine$/ }));

    expect(await screen.findByRole("alert")).toHaveTextContent("claude-code · commands/plan.md");
    expect(screen.getByRole("status")).not.toHaveTextContent(/replaced\./);
  });

  it("shows no warning when the server held nothing back, or is too old to say", async () => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithPending);
    vi.mocked(api.syncPlan).mockResolvedValue(planWithUpdate);
    vi.mocked(api.syncApply).mockResolvedValue({ applied: 1 });
    await openReview();
    await userEvent.click(await screen.findByRole("button", { name: "Write 1 file" }));

    expect(await screen.findByRole("status")).toHaveTextContent("Wrote 1 file.");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

describe("what runs something needs a yes of its own", () => {
  const runs = (artifact: string, what: string) => ({ artifact, kind: "hook", agents: ["claude-code"], does: "runs" as const, what });
  const plan: SyncPlan = {
    token: "p-asks",
    changes: [
      { op: "create", agent: "claude-code", artifact: "notes", relPath: "CLAUDE.md" },
      { op: "create", agent: "claude-code", artifact: "guard", relPath: "hooks/guard.sh" },
      { op: "create", agent: "claude-code", artifact: "lint", relPath: "hooks/lint.sh" },
    ],
    conflicts: [],
    broken: [],
    review: [runs("guard", "guard.sh on Stop"), runs("lint", "lint.sh on Stop")],
    asks: [
      { artifact: "guard", kind: "hook", agents: ["claude-code"], again: false, review: [runs("guard", "guard.sh on Stop")] },
      { artifact: "lint", kind: "hook", agents: ["claude-code"], again: true, review: [runs("lint", "lint.sh on Stop")] },
    ],
  };

  beforeEach(() => {
    vi.mocked(api.overview).mockResolvedValue(overviewWithPending);
    vi.mocked(api.status).mockResolvedValue({ rows: [], skips: [], broken: [] } as never);
    vi.mocked(api.syncPlan).mockResolvedValue(plan);
  });

  it("ticks none for you, and writes only the ones you tick", async () => {
    vi.mocked(api.syncApply).mockResolvedValue({ applied: 2, waiting: [plan.asks[1]] });
    await openReview();
    const guard = await screen.findByRole("checkbox", { name: "Install hook guard in claude-code" });
    const lint = screen.getByRole("checkbox", { name: "Install hook lint in claude-code — changed since your last yes" });
    expect(guard).not.toBeChecked();
    expect(lint).not.toBeChecked();
    expect(screen.getAllByText("guard.sh on Stop")).toHaveLength(1);

    expect(screen.getByRole("button", { name: "Write 1 file" })).toBeEnabled();
    await userEvent.click(guard);
    await userEvent.click(screen.getByRole("button", { name: "Write 2 files" }));
    expect(api.syncApply).toHaveBeenCalledWith("p-asks", false, ["guard"]);
    expect(await screen.findByRole("status")).toHaveTextContent("Left out, because you didn't tick it: lint.");
  });

  it("names every agent a yes is for, who doesn't get it, and what is left to do there", async () => {
    vi.mocked(api.syncPlan).mockResolvedValue({
      ...plan,
      asks: [{ ...plan.asks[0], agents: ["claude-code", "codex"] }],
      notFor: [
        { artifact: "guard", agent: "antigravity", reason: "a script can't block there", partly: false, active: true },
        { artifact: "log", agent: "codex", reason: "loadout knows no tool there for Read", partly: true, active: false },
        { artifact: "reads", agent: "codex", reason: "loadout knows no tool there for Read", partly: false, active: false },
      ],
    });
    vi.mocked(api.syncApply).mockResolvedValue({ applied: 2, todos: [{ agent: "codex", text: "open Codex and type /hooks" }] });
    await openReview();
    const box = await screen.findByRole("checkbox", { name: "Install hook guard in claude-code, codex" });
    const notFor = screen.getByRole("region", { name: "Not for every agent" });
    expect(notFor).toHaveTextContent("hook guard — not for antigravity: a script can't block there");
    expect(notFor).toHaveTextContent("still active there");
    expect(notFor).toHaveTextContent("loadout rm --keep-store guard");
    expect(notFor).toHaveTextContent("hook log — only partly for codex: loadout knows no tool there for Read");
    expect(notFor).toHaveTextContent("hook reads — not for codex: loadout knows no tool there for Read");
    await userEvent.click(box);
    await userEvent.click(screen.getByRole("button", { name: "Write 3 files" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Left to do: open Codex and type /hooks");
  });

  it("forgets the ticks when the review is made again", async () => {
    await openReview();
    await userEvent.click(await screen.findByRole("checkbox", { name: "Install hook guard in claude-code" }));
    await userEvent.keyboard("{Escape}");
    await userEvent.click(await screen.findByRole("button", { name: "Review changes" }));
    expect(await screen.findByRole("checkbox", { name: "Install hook guard in claude-code" })).not.toBeChecked();
  });

  it("asks for what only replacing brings when that is chosen", async () => {
    vi.mocked(api.syncPlan).mockResolvedValue({
      ...plan,
      changes: [],
      conflicts: [{ op: "conflict", agent: "claude-code", artifact: "guard", relPath: "hooks/guard.sh" }],
      asks: [{ ...plan.asks[0], onlyIfReplaced: true }],
    });
    await openReview();
    const replace = await screen.findByRole("checkbox", { name: /Replace my file/ });
    expect(screen.queryByRole("checkbox", { name: "Install hook guard in claude-code" })).not.toBeInTheDocument();
    await userEvent.click(replace);
    expect(screen.getByRole("button", { name: "Tick what to install" })).toBeDisabled();
    await userEvent.click(screen.getByRole("checkbox", { name: "Install hook guard in claude-code" }));
    expect(screen.getByRole("button", { name: "Write 1 file — replacing 1 of mine" })).toBeEnabled();
  });
});
