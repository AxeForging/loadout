import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { SourcesPage } from "./Sources";
import { overview, renderWithDock } from "../test/render";
import { api, type Source, type SourceUpdatePlanResponse } from "../api";

afterEach(cleanup);

vi.mock("../api", async () =>
  (await import("../test/api")).apiWith(
    "sources",
    "sourcesCheck",
    "sourcesAdd",
    "sourcesUpdatePlan",
    "sourcesUpdateApply",
    "overview",
  ),
);

const sampleSources: Source[] = [
  { name: "team-skills", url: "git@github.com:team/skills.git", ref: "main", commit: "abc1234def5678" },
];

const planWithConflict: SourceUpdatePlanResponse = {
  token: "tok-1",
  plans: [
    {
      source: "team-skills",
      from: "abc1234def5678",
      to: "fff9999aaa0000",
      upToDate: false,
      log: ["fff9999 feat: rework alpha"],
      changed: ["beta"],
      added: [],
      locallyEdited: ["gamma"],
      conflicts: ["alpha"],
      ownedElsewhere: [],
      legacyBaseline: [],
      removed: [],
      ambiguous: [],
      leftOut: [],
      items: [],
      review: [],
    },
  ],
};

const renderPage = () => renderWithDock(SourcesPage);

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.overview).mockResolvedValue(overview(0));
  vi.mocked(api.sourcesCheck).mockResolvedValue([]);
  vi.mocked(api.sources).mockResolvedValue(sampleSources);
  vi.mocked(api.sourcesUpdatePlan).mockResolvedValue(planWithConflict);
  vi.mocked(api.sourcesUpdateApply).mockResolvedValue({ applied: 1 });
});

describe("SourcesPage update flow", () => {
  it("shows, skill by skill and with the commit messages, what taking the update would do", async () => {
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));

    expect(await screen.findByText(/~ update beta — changed in the repo/)).toBeTruthy();
    expect(screen.getByText(/= keep gamma — you edited it; the repo did not change it/)).toBeTruthy();
    expect(screen.getByText(/! keep alpha — you edited it AND the repo changed it; yours stays/)).toBeTruthy();
    // The commit message answers "what exactly is new?" without leaving the page.
    expect(screen.getByText("fff9999 feat: rework alpha")).toBeTruthy();
  });

  it("applies without discarding unless the checkbox names the conflicts and is checked", async () => {
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));
    await screen.findByText(/! keep alpha/);

    // Default: forceDiscard stays false, and the page says agents are not touched yet.
    expect(screen.getByText(/this changes your store only/i)).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Update my store" }));
    expect(vi.mocked(api.sourcesUpdateApply)).toHaveBeenCalledWith("tok-1", false);
  });

  it("discards only after the explicit opt-in checkbox is checked", async () => {
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));
    await screen.findByText(/! keep alpha/);

    const checkbox = screen.getByRole("checkbox", { name: /discard my local edits to alpha/i });
    await userEvent.click(checkbox);
    await userEvent.click(screen.getByRole("button", { name: "Update my store + discard my edits" }));
    expect(vi.mocked(api.sourcesUpdateApply)).toHaveBeenCalledWith("tok-1", true);
  });

  // Regression: adding a source or taking its updates changed the store, but
  // the pending-changes bar kept its old count until a page reload — so the
  // promised "now review and install" step never appeared.
  it("brings up the pending-changes bar right after a source is added", async () => {
    vi.mocked(api.sourcesAdd).mockResolvedValue({
      ref: sampleSources[0],
      added: ["alpha", "beta"],
      skipped: [],
      ambiguous: [],
      leftOut: [],
      review: [],
    });
    renderPage();
    const url = await screen.findByRole("textbox", { name: /repository url/i });
    expect(screen.queryByRole("button", { name: "Review changes" })).toBeNull();

    vi.mocked(api.overview).mockResolvedValue(overview(2));
    await userEvent.type(url, "git@example.com:team/skills.git");
    await userEvent.click(screen.getByRole("button", { name: /^add source$/i }));

    expect(await screen.findByRole("button", { name: "Review changes" })).toBeTruthy();
    expect(screen.getByText(/ready for your agents/)).toBeTruthy();
  });

  it("brings up the pending-changes bar right after source updates are taken", async () => {
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));
    await screen.findByText(/beta/);
    expect(screen.queryByRole("button", { name: "Review changes" })).toBeNull();

    vi.mocked(api.overview).mockResolvedValue(overview(1));
    await userEvent.click(screen.getByRole("button", { name: "Update my store" }));

    expect(await screen.findByRole("button", { name: "Review changes" })).toBeTruthy();
  });

  it("checks every followed repo for updates by itself and says how many have something new", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      { name: "team-skills", pinned: "abc1234", remote: "fff9999", hasUpdate: true },
    ]);
    renderPage();

    expect(await screen.findByText("1 of 1 has something new.")).toBeTruthy();
    expect(screen.getByText(/update available/)).toBeTruthy();
    expect(api.sourcesUpdatePlan).not.toHaveBeenCalled();
    expect(api.sourcesUpdateApply).not.toHaveBeenCalled();
  });

  it("shows why a repo could not be checked instead of hiding it in a tooltip", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      { name: "team-skills", pinned: "abc1234", remote: "", hasUpdate: false, error: "authentication failed" },
    ]);
    renderPage();

    expect(await screen.findByText("authentication failed")).toBeTruthy();
    expect(screen.getByText(/could not check/)).toBeTruthy();
    expect(screen.queryByText(/up to date/)).toBeNull();
  });

  it("does not suggest a source brings anything but skills", async () => {
    renderPage();
    expect(await screen.findByText(/skills only for now/i)).toBeTruthy();
  });

  it("shows what an update can run before it is applied", async () => {
    vi.mocked(api.sourcesUpdatePlan).mockResolvedValue({
      ...planWithConflict,
      plans: [
        {
          ...planWithConflict.plans[0],
          review: [{ artifact: "beta", kind: "skill", does: "runs", what: "runs when it is used: `git push`" }],
        },
      ],
    });
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));

    expect(await screen.findByRole("region", { name: "What this can run or allow" })).toHaveTextContent("git push");
    expect(api.sourcesUpdateApply).not.toHaveBeenCalled();
  });

  it("names a skill found in two folders instead of calling the plan empty", async () => {
    vi.mocked(api.sourcesUpdatePlan).mockResolvedValue({
      token: "tok-2",
      plans: [
        {
          ...planWithConflict.plans[0],
          to: planWithConflict.plans[0].from,
          upToDate: true,
          changed: [],
          locallyEdited: [],
          conflicts: [],
          ambiguous: [{ name: "lint", paths: ["a/lint", "b/lint"] }],
        },
      ],
    });
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));

    expect(await screen.findByText(/lint is in 2 folders \(a\/lint, b\/lint\)/)).toBeTruthy();
    expect(screen.queryByText(/nothing new for you here/)).toBeNull();
    expect(screen.getByRole("button", { name: "Update my store" })).toHaveProperty("disabled", true);
  });

  const refused = "notes.md is a link to a file outside the skill";

  it("names a skill the repo can't give, and that yours stays", async () => {
    vi.mocked(api.sourcesUpdatePlan).mockResolvedValue({
      ...planWithConflict,
      plans: [
        {
          ...planWithConflict.plans[0],
          changed: [],
          locallyEdited: [],
          conflicts: [],
          leftOut: [{ kind: "skill", name: "new-one", reason: "unreadable", problem: refused }],
          items: [{ kind: "skill", name: "beta", id: "my-beta", state: "unreadable", problem: refused }],
        },
      ],
    });
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));

    expect(await screen.findByText(`! new-one in the repo can't be used, so it is not taken: ${refused}`)).toBeTruthy();
    expect(screen.getByText(`! my-beta: the version in the repo can't be used, yours stays — ${refused}`)).toBeTruthy();
    expect(screen.queryByText(/nothing new for you here/)).toBeNull();
  });

  it("says which skills an add left out because two folders share the name", async () => {
    vi.mocked(api.sourcesAdd).mockResolvedValue({
      ref: sampleSources[0],
      added: ["alpha"],
      skipped: [],
      ambiguous: [{ name: "lint", paths: ["a/lint", "b/lint"] }],
      leftOut: [{ kind: "skill", name: "new-one", reason: "unreadable", problem: refused }],
      review: [{ artifact: "alpha", kind: "skill", does: "allows", what: "allowed-tools: Bash" }],
    });
    renderPage();
    await userEvent.type(await screen.findByRole("textbox", { name: /repository url/i }), "/srv/x");
    await userEvent.click(screen.getByRole("button", { name: /^add source$/i }));

    expect(await screen.findByText(/left out lint: it is in a\/lint and b\/lint/)).toHaveTextContent(
      `left out new-one, which can't be used (${refused})`,
    );
    expect(screen.getByRole("region", { name: "What this can run or allow" })).toHaveTextContent("allowed-tools: Bash");
  });

});
