import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { SourcesPage } from "./Sources";
import { news, overview, renderWithDock } from "../test/render";
import { api, type Setting, type Source, type SourceCheck, type SourceItem, type SourceUpdatePlanResponse } from "../api";

afterEach(cleanup);

vi.mock("../api", async () =>
  (await import("../test/api")).apiWith(
    "sources",
    "sourcesCheck",
    "sourcesNews",
    "sourcesCheckByItself",
    "sourcesAdd",
    "sourcesUpdatePlan",
    "sourcesUpdateApply",
    "sourcesUndoPlan",
    "sourcesKeepBack",
    "sourcesImport",
    "artifact",
    "overview",
  ),
);

const sampleSources: Source[] = [
  { name: "team-skills", url: "git@github.com:team/skills.git", ref: "main", commit: "abc1234def5678" },
];

const planWithConflict: SourceUpdatePlanResponse = {
  token: "tok-1", errors: [],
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
      items: [],
      review: [],
      only: [],
      keptBack: [],
      leftOut: [],
      undo: false,
      diffs: [],
    },
  ],
};

const renderPage = () => renderWithDock(SourcesPage);

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.overview).mockResolvedValue(overview(0));
  vi.mocked(api.sourcesCheck).mockResolvedValue([]);
  vi.mocked(api.sourcesNews).mockResolvedValue(news({}));
  vi.mocked(api.sources).mockResolvedValue(sampleSources);
  vi.mocked(api.sourcesUpdatePlan).mockResolvedValue(planWithConflict);
  vi.mocked(api.sourcesUpdateApply).mockResolvedValue({ applied: 1 });
});

describe("SourcesPage checking by itself", () => {
  it("asks no repo when that is switched off, says so, and still checks when told to", async () => {
    vi.mocked(api.sourcesNews).mockResolvedValue(news({ byItself: false, due: true }));
    renderPage();
    expect(await screen.findByText("Not checked yet.")).toBeInTheDocument();
    expect(await screen.findByRole("checkbox", { name: /check for updates by itself/i })).not.toBeChecked();
    expect(api.sourcesCheck).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "Check now" }));
    expect(api.sourcesCheck).toHaveBeenCalledTimes(1);
  });

  it("says what the switch does and keeps the choice", async () => {
    vi.mocked(api.sourcesCheckByItself).mockResolvedValue(news({ byItself: false }));
    renderPage();
    const box = await screen.findByRole("checkbox", { name: /at most once a day.*only the repos you follow/i });
    expect(box).toBeChecked();
    await userEvent.click(box);
    expect(vi.mocked(api.sourcesCheckByItself).mock.calls[0][0]).toBe(false);
    await waitFor(() => expect(box).not.toBeChecked());
  });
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
      skipped: [], items: [],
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
      { name: "team-skills", pinned: "abc1234", remote: "fff9999", hasUpdate: true, held: false, nothingForYou: false, items: [], leftOut: [] },
    ]);
    renderPage();

    expect(await screen.findByText("Something new in 1 of 1 repo.")).toBeTruthy();
    expect(screen.getByText(/update available/)).toBeTruthy();
    expect(api.sourcesUpdatePlan).not.toHaveBeenCalled();
    expect(api.sourcesUpdateApply).not.toHaveBeenCalled();
  });

  it("shows why a repo could not be checked instead of hiding it in a tooltip", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      { name: "team-skills", pinned: "abc1234", remote: "", hasUpdate: false, error: "authentication failed", held: false, nothingForYou: false, items: [], leftOut: [] },
    ]);
    renderPage();

    expect(await screen.findByText("authentication failed")).toBeTruthy();
    expect(screen.getByText(/could not check/)).toBeTruthy();
    expect(screen.queryByText(/up to date/)).toBeNull();
  });

  it("says what a source brings and what it never takes by itself", async () => {
    renderPage();
    expect(await screen.findByText(/hooks and MCP servers start programs, so they are never taken/i)).toBeTruthy();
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
      token: "tok-2", errors: [],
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
          leftOut: [{ kind: "skill", name: "new-one", reason: "unreadable", paths: [], problem: refused, settings: [], review: [], needs: [] }],
          items: [{ kind: "skill", name: "beta", id: "my-beta", state: "unreadable", edited: false, commit: "", previous: "", refused: "", message: "", problem: refused, settings: [], needs: [] }],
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
      skipped: [], items: [],
      ambiguous: [{ name: "lint", paths: ["a/lint", "b/lint"] }],
      leftOut: [
        { kind: "skill", name: "lint", reason: "same-name", paths: ["a/lint", "b/lint"], problem: "", settings: [], review: [], needs: [] },
        { kind: "hook", name: "deploy", reason: "unreadable", paths: [], problem: "it has no hook.yaml", settings: [], review: [], needs: [] },
      ],
      review: [{ artifact: "alpha", kind: "skill", does: "allows", what: "allowed-tools: Bash" }],
    });
    renderPage();
    await userEvent.type(await screen.findByRole("textbox", { name: /repository url/i }), "/srv/x");
    await userEvent.click(screen.getByRole("button", { name: /^add source$/i }));

    expect(await screen.findByText(/left out lint: it is in a\/lint and b\/lint/)).toBeTruthy();
    expect(screen.getByRole("region", { name: "What this can run or allow" })).toHaveTextContent("allowed-tools: Bash");
    // What can't be used is named too, and the ones told above aren't repeated.
    const list = screen.getByRole("list", { name: "In the repo, not in your store" });
    expect(list).toHaveTextContent("1 hook: deploy (it has no hook.yaml) — it can't be used");
    expect(list).not.toHaveTextContent("lint");
  });

  it("shows what a hook or a server would run and which variables are missing, before Take", async () => {
    const offer = { reason: "not-taken" as const, paths: [], problem: "", settings: [] };
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      {
        name: "team-skills", pinned: "abc1234", remote: "abc1234", hasUpdate: false, held: false, nothingForYou: false,
        items: [item({ id: "old", problem: "no frontmatter" })],
        leftOut: [
          { ...offer, kind: "hook", name: "guard", review: [{ artifact: "guard", kind: "hook", does: "runs", what: "run.sh on pre-tool, for Bash" }], needs: [] },
          {
            ...offer, kind: "mcp", name: "github",
            review: [{ artifact: "github", kind: "mcp", does: "runs", what: "MCP server github starts npx -y x" }],
            needs: [{ name: "GITHUB_TOKEN", set: false }, { name: "REGION", set: true }],
          },
        ],
      },
    ]);
    renderPage();
    const list = await screen.findByRole("list", { name: "Items of team-skills" });
    expect(list).toHaveTextContent("run.sh on pre-tool, for Bash");
    expect(list).toHaveTextContent("MCP server github starts npx -y x");
    expect(list).toHaveTextContent("needs REGION: set on this machine");
    expect(list).toHaveTextContent("needs GITHUB_TOKEN: not set here");
    expect(list).toHaveTextContent("agents may not load it: no frontmatter");
    expect(screen.getByRole("button", { name: "Take: github" })).toBeEnabled();
  });

  it("names, by kind, what a followed repo holds that you don't have", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      {
        name: "team-skills",
        pinned: "abc1234",
        remote: "abc1234",
        hasUpdate: false, held: false, nothingForYou: false, items: [],
        leftOut: [
          { kind: "command", name: "deploy", reason: "name-taken", paths: [], problem: "", settings: [], review: [], needs: [] },
          { kind: "command", name: "ship", reason: "name-taken", paths: [], problem: "", settings: [], review: [], needs: [] },
          { kind: "mcp", name: "github", reason: "name-taken", paths: [], problem: "", settings: [], review: [], needs: [] },
          { kind: "skill", name: "lint", reason: "name-taken", paths: [], problem: "", settings: [], review: [], needs: [] },
        ],
      },
    ]);
    renderPage();
    const list = await screen.findByRole("list", { name: "In the repo, not in your store" });
    expect(list).toHaveTextContent("2 commands: deploy, ship");
    expect(list).toHaveTextContent("1 MCP server: github");
    expect(list).toHaveTextContent("1 skill: lint — you already have an item with this name from somewhere else");
  });
});

const item = (over: Partial<SourceItem>): SourceItem => ({
  kind: "skill", needs: [],
  name: over.id ?? "alpha",
  id: "alpha",
  state: "up-to-date",
  edited: false,
  commit: "",
  previous: "",
  refused: "",
  message: "",
  problem: "",
  settings: [],
  ...over,
});

const checked = (over: Partial<SourceCheck>): SourceCheck => ({
  name: "team-skills",
  pinned: "abc1234",
  remote: "fff9999",
  hasUpdate: true,
  held: false,
  nothingForYou: false,
  items: [],
  leftOut: [],
  ...over,
});

describe("SourcesPage items", () => {
  const undoPlan: SourceUpdatePlanResponse = {
    token: "tok-undo", errors: [],
    plans: [
      {
        ...planWithConflict.plans[0],
        log: [],
        changed: ["beta"],
        locallyEdited: [],
        conflicts: [],
        only: ["beta"],
        undo: true,
        diffs: [{ item: "skill beta", file: "SKILL.md", diff: "--- a\n+++ b\n-beta v2\n+beta v1\n" }],
      },
    ],
  };

  it("says for each item what happened, and offers only what makes sense for it", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      checked({
        items: [
          item({ id: "ready", state: "update-ready", message: "feat: better" }),
          item({ id: "mine", state: "update-ready", edited: true }),
          item({ id: "back", state: "kept-back" }),
          item({ id: "fine", previous: "1234567" }),
        ],
        leftOut: [
          { kind: "skill", name: "fresh", reason: "new", paths: [], problem: "", settings: [], review: [], needs: [] },
          { kind: "hook", name: "lint", reason: "name-taken", paths: [], problem: "", settings: [], review: [], needs: [] },
        ],
      }),
    ]);
    renderPage();
    const list = await screen.findByRole("list", { name: "Items of team-skills" });
    expect(list).toHaveTextContent("ready — update ready · feat: better");
    expect(list).toHaveTextContent("mine — update ready; you edited it, yours is kept");
    expect(list).toHaveTextContent("back — kept back: you said no to the version in the repo");
    expect(list).toHaveTextContent("fresh — new in the repo");
    expect(list).not.toHaveTextContent("lint");
    expect(screen.getByRole("list", { name: "In the repo, not in your store" })).toHaveTextContent("1 hook: lint");
    expect(screen.queryByRole("button", { name: "Go back: ready" })).toBeNull();
    expect(screen.getByRole("button", { name: "Go back: fine", hidden: true })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Keep back: back" })).toBeNull();
  });

  it("plans only the item that is taken, and writes nothing before the yes", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([checked({ items: [item({ id: "beta", state: "update-ready" })] })]);
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "Take: beta" }));
    expect(api.sourcesUpdatePlan).toHaveBeenCalledWith({ sources: ["team-skills"], items: ["beta"] });
    await screen.findByText(/~ update beta/);
    expect(api.sourcesUpdateApply).not.toHaveBeenCalled();
  });

  it("shows the difference before going back, and Cancel changes nothing", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      checked({ items: [item({ id: "beta", state: "update-ready", previous: "1234567" })] }),
    ]);
    vi.mocked(api.sourcesUndoPlan).mockResolvedValue(undoPlan);
    renderPage();
    const goBack = await screen.findByRole("button", { name: "Go back: beta" });
    await userEvent.click(goBack);
    expect(api.sourcesUndoPlan).toHaveBeenCalledWith("team-skills", "beta");
    expect(await screen.findByText("-beta v2")).toBeTruthy();
    expect(screen.getByText("+beta v1")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: /^Cancel/ }));
    expect(screen.queryByText("-beta v2")).toBeNull();
    expect(api.sourcesUpdateApply).not.toHaveBeenCalled();

    await userEvent.click(goBack);
    await userEvent.click(await screen.findByRole("button", { name: "Go back in my store" }));
    expect(api.sourcesUpdateApply).toHaveBeenCalledWith("tok-undo", false);
  });

  it("drops a plan on screen when an item in it is kept back", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([checked({ items: [item({ id: "beta", state: "update-ready" })] })]);
    vi.mocked(api.sourcesKeepBack).mockResolvedValue({ commit: "fff9999" });
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));
    await screen.findByText(/~ update beta/);
    await userEvent.click(screen.getByRole("button", { name: "Keep back: beta" }));
    expect(api.sourcesKeepBack).toHaveBeenCalledWith("team-skills", ["beta"]);
    expect(screen.queryByText(/~ update beta/)).toBeNull();
  });

  it("does not carry a tick to discard edits over to another plan", async () => {
    renderPage();
    const see = await screen.findByRole("button", { name: "See what changed" });
    await userEvent.click(see);
    await userEvent.click(await screen.findByRole("checkbox", { name: /discard my local edits/i }));
    vi.mocked(api.sourcesUpdatePlan).mockResolvedValue({ ...planWithConflict, token: "tok-9", errors: [] });
    await userEvent.click(see);
    await userEvent.click(await screen.findByRole("button", { name: "Update my store" }));
    expect(api.sourcesUpdateApply).toHaveBeenCalledWith("tok-9", false);
  });

  it("says so when the repo moved but nothing in it is for you", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      checked({ hasUpdate: false, nothingForYou: true, items: [item({ id: "beta", state: "kept-back" })] }),
    ]);
    renderPage();
    expect(await screen.findByText(/nothing new for you$/)).toBeTruthy();
    expect(screen.getByText("Everything you follow is up to date.")).toBeTruthy();
  });

  it("can follow a repo without taking anything yet", async () => {
    vi.mocked(api.sourcesAdd).mockResolvedValue({
      ref: sampleSources[0], added: [], skipped: [], items: [], ambiguous: [], leftOut: [], review: [],
    });
    renderPage();
    await userEvent.type(await screen.findByRole("textbox", { name: /repository url/i }), "/srv/x");
    await userEvent.click(screen.getByRole("button", { name: /options/ }));
    await userEvent.click(screen.getByRole("checkbox", { name: /let me choose the items/i }));
    await userEvent.click(screen.getByRole("button", { name: /^add source$/i }));
    expect(api.sourcesAdd).toHaveBeenCalledWith(expect.objectContaining({ url: "/srv/x", only: [] }));
  });

  it("counts items, not commits: one left behind is never 'everything is up to date'", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      checked({ remote: "abc1234", items: [item({ id: "lint", state: "update-ready", edited: true })] }),
    ]);
    renderPage();
    expect(await screen.findByText("1 item is new or changed, in 1 of 1 repo.")).toBeTruthy();
    expect(screen.getByText(/update available/)).toBeTruthy();
    expect(screen.queryByText(/up to date/)).toBeNull();
  });

  it("shows what taking an edited item replaces, and needs its own yes for it", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      checked({ items: [item({ id: "alpha", state: "update-ready", edited: true })] }),
    ]);
    vi.mocked(api.sourcesUpdatePlan).mockResolvedValue({
      token: "tok-take", errors: [],
      plans: [{ ...planWithConflict.plans[0], changed: [], locallyEdited: [], only: ["alpha"], diffs: [{ item: "skill alpha", file: "SKILL.md", diff: "-my words\n+their words\n" }] }],
    });
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "Take: alpha" }));
    expect(await screen.findByText("-my words")).toBeTruthy();
    expect(screen.getByText("+their words")).toBeTruthy();
    expect(screen.getByText(/yours, with your edits/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Update my store" })).toHaveProperty("disabled", true);

    await userEvent.click(screen.getByRole("checkbox", { name: /discard my local edits to alpha.*your edits are lost/i }));
    await userEvent.click(screen.getByRole("button", { name: "Update my store + discard my edits" }));
    expect(api.sourcesUpdateApply).toHaveBeenCalledWith("tok-take", true);
  });

  it("keeps closed options away from the keyboard and screen readers, and what was typed in them", async () => {
    renderPage();
    const toggle = await screen.findByRole("button", { name: /options/ });
    expect(screen.queryByRole("textbox", { name: /branch or tag/i })).toBeNull();
    expect(screen.queryByRole("checkbox", { name: /let me choose/i })).toBeNull();
    await userEvent.click(toggle);
    await userEvent.type(screen.getByRole("textbox", { name: /branch or tag/i }), "main");
    await userEvent.click(toggle);
    expect(screen.queryByRole("textbox", { name: /branch or tag/i })).toBeNull();
    await userEvent.click(toggle);
    expect(screen.getByRole("textbox", { name: /branch or tag/i })).toHaveValue("main");
  });

  const setting = (over: Partial<Setting>): Setting => ({
    agent: "claude-code", name: "model", value: '"opus"', runs: false, refused: "", taken: false, ...over,
  });

  it("lets you choose settings one by one, none ticked for you and a secret never", async () => {
    vi.mocked(api.sourcesImport).mockResolvedValue({ id: "base", review: [] });
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      checked({
        leftOut: [
          {
            kind: "settings", name: "base", reason: "not-taken", paths: [], problem: "", review: [], needs: [],
            settings: [
              setting({}),
              setting({ name: "permissions.allow", value: '["Bash(ls:*)"]', runs: true }),
              setting({ name: "apiKey", value: "***", refused: "looks like a secret" }),
            ],
          },
        ],
      }),
    ]);
    renderPage();
    expect(screen.queryByRole("button", { name: "Take: base" })).toBeNull();
    await userEvent.click(await screen.findByRole("button", { name: "Choose settings: base" }));
    const picker = screen.getByRole("region", { name: "Settings in base" });
    for (const box of within(picker).getAllByRole("checkbox")) expect(box).not.toBeChecked();
    expect(within(picker).getByRole("checkbox", { name: /apiKey — can't be shared: looks like a secret/ })).toBeDisabled();
    expect(within(picker).getByRole("checkbox", { name: /permissions.allow.*runs or allows something/ })).toBeEnabled();
    expect(within(picker).getByRole("button", { name: "Take 0 into my store" })).toBeDisabled();
    await userEvent.click(within(picker).getByRole("checkbox", { name: /^model/ }));
    await userEvent.click(within(picker).getByRole("button", { name: "Take 1 into my store" }));
    expect(api.sourcesImport).toHaveBeenCalledWith({ source: "team-skills", item: "base", settings: ["claude-code/model"] });
    expect(await screen.findByText(/is in your store with the settings you chose/)).toBeInTheDocument();
  });

  it("says which settings you don't take, and starts from the ones you do", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      checked({ items: [item({ id: "base", kind: "settings", settings: [setting({ taken: true }), setting({ name: "language" })] })] }),
    ]);
    renderPage();
    const list = await screen.findByRole("list", { name: "Items of team-skills" });
    expect(list).toHaveTextContent("settings base — up to date · also has language, which you don't take");
    await userEvent.click(screen.getByRole("button", { name: "Choose settings: base" }));
    expect(screen.getByRole("checkbox", { name: /^model/ })).toBeChecked();
    // The same choice again changes nothing.
    expect(screen.getByRole("button", { name: "Take 1 into my store" })).toBeDisabled();
  });

  it("says the kind where two items share a name", async () => {
    vi.mocked(api.sourcesCheck).mockResolvedValue([
      checked({
        leftOut: [
          { kind: "command", name: "deploy", reason: "new", paths: [], problem: "", settings: [], review: [], needs: [] },
          { kind: "skill", name: "deploy", reason: "new", paths: [], problem: "", settings: [], review: [], needs: [] },
          { kind: "instruction", name: "bad", reason: "unreadable", paths: [], problem: "it is empty", settings: [], review: [], needs: [] },
        ],
      }),
    ]);
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "Take: command/deploy" }));
    expect(api.sourcesUpdatePlan).toHaveBeenCalledWith({ sources: ["team-skills"], items: ["command/deploy"] });
    expect(screen.getByRole("list", { name: "In the repo, not in your store" })).toHaveTextContent("1 instruction: bad (it is empty) — it can't be used");
  });

  it("shows an instruction in full once it is taken", async () => {
    vi.mocked(api.sourcesAdd).mockResolvedValue({
      ref: sampleSources[0], added: ["style"], skipped: [], items: [{ kind: "instruction", id: "style", needs: [] }], ambiguous: [], leftOut: [], review: [],
    });
    vi.mocked(api.artifact).mockResolvedValue({
      artifact: { id: "style", kind: "instruction", path: "instructions/style.md" },
      files: { "style.md": "Always answer in rhyme." },
    });
    renderPage();
    await userEvent.type(await screen.findByLabelText("Repository URL"), "https://example.com/x.git");
    await userEvent.click(screen.getByRole("button", { name: /^add source$/i }));
    expect(await screen.findByText("Always answer in rhyme.")).toBeInTheDocument();
  });

  it("names a repo that can't be reached and still updates the others", async () => {
    vi.mocked(api.sourcesUpdatePlan).mockResolvedValue({ ...planWithConflict, errors: [{ source: "away", error: "no such repo" }] });
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));
    expect(await screen.findByText(/can't be updated now/)).toHaveTextContent("away can't be updated now, the others can: no such repo");
    await userEvent.click(screen.getByRole("button", { name: "Update my store" }));
    expect(api.sourcesUpdateApply).toHaveBeenCalledWith("tok-1", false);
  });

  it("says how to take an item whose name can't be one here, safe to copy", async () => {
    const odd = { kind: "skill", name: "My $(x)", reason: "bad-name", paths: [], problem: "", settings: [], review: [], needs: [] } as const;
    const command = "loadout source import team-skills 'skill/My $(x)' --as <name>";
    vi.mocked(api.sourcesCheck).mockResolvedValue([checked({ leftOut: [{ ...odd, paths: [], settings: [], review: [], needs: [] }] })]);
    vi.mocked(api.sourcesUpdatePlan).mockResolvedValue({
      ...planWithConflict,
      plans: [{ ...planWithConflict.plans[0], leftOut: [{ ...odd, paths: [], settings: [], review: [], needs: [] }] }],
    });
    renderPage();
    expect(await screen.findByText(command)).toBeInTheDocument();
    // Quoted in the sentence too: people copy both.
    expect(document.body.textContent).not.toMatch(/(^|[^'/])My \$\(x\)/);
    expect(screen.queryByRole("button", { name: /^Take: My/ })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "See what changed" }));
    expect(await screen.findAllByText(command)).toHaveLength(2);
    expect(document.body.textContent).not.toMatch(/(^|[^'/])My \$\(x\)/);
  });

  it("says which text belongs to which item", async () => {
    vi.mocked(api.sourcesUpdatePlan).mockResolvedValue({
      ...planWithConflict,
      plans: [{ ...planWithConflict.plans[0], diffs: [{ item: "skill alpha", file: "SKILL.md", diff: "-a1\n+a2\n" }, { item: "command beta", file: "", diff: "-b1\n+b2\n" }] }],
    });
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "See what changed" }));
    expect(within(await screen.findByRole("group", { name: "skill alpha SKILL.md" })).getByText("+a2")).toBeInTheDocument();
    const beta = within(screen.getByRole("group", { name: "command beta" }));
    expect(beta.getByText("+b2")).toBeInTheDocument();
    expect(beta.queryByText("+a2")).not.toBeInTheDocument();
  });
});
