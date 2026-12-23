import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { AgentsPage } from "./Agents";
import { api } from "../api";
import { renderAt } from "../test/render";

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

vi.mock("../api", async () => (await import("../test/api")).apiWith("status", "diff"));

const row = (artifact: string, agent: string, state: string, kind = "skill") => ({ artifact, kind, agent, state });

beforeEach(() => {
  vi.mocked(api.status).mockResolvedValue({
    rows: [
      row("fine", "claude-code", "in-sync"),
      row("fine", "codex", "in-sync"),
      row("mine", "claude-code", "drifted-local"),
      row("mine", "codex", "in-sync"),
      row("newer", "claude-code", "drifted-store"),
      row("newer", "codex", "drifted-store"),
      row("guard", "claude-code", "in-sync", "hook"),
      row("guard", "codex", "n/a", "hook"),
    ],
    skips: [{ agent: "cursor", reason: "not installed" }], broken: [],
  });
  vi.mocked(api.diff).mockResolvedValue([
    { agent: "claude-code", artifact: "mine", relPath: "skills/mine/SKILL.md", diff: "@@ -1 +1 @@\n-my note\n+store text" },
  ]);
});

const items = () => screen.getAllByTitle(/^(fine|mine|newer|guard)$/).map((e) => e.textContent);

describe("AgentsPage", () => {
  it("names every state in plain words, never the internal ids", async () => {
    renderAt(AgentsPage);

    expect(await screen.findByRole("button", { name: "mine on claude-code: edited here" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "newer on codex: update ready" })).toBeEnabled();
    // Nothing to compare for these, so they are not clickable.
    expect(screen.getByRole("button", { name: "fine on codex: up to date" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "guard on codex: not supported" })).toBeDisabled();
    expect(screen.queryByText(/drifted/)).not.toBeInTheDocument();
  });

  it("filters to what needs attention, to one state, and by name — and can always get back to all", async () => {
    renderAt(AgentsPage);
    await screen.findByRole("button", { name: /mine on claude-code/ });
    expect(items()).toEqual(["fine", "mine", "newer", "guard"]);

    await userEvent.click(screen.getByRole("button", { name: /needs attention 2/ }));
    expect(items()).toEqual(["mine", "newer"]);

    await userEvent.click(screen.getByRole("button", { name: /edited here 1/ }));
    expect(items()).toEqual(["mine"]);

    // Clicking the active chip again clears it.
    await userEvent.click(screen.getByRole("button", { name: /edited here 1/ }));
    expect(items()).toHaveLength(4);

    await userEvent.type(screen.getByRole("searchbox", { name: /filter items/i }), "hook");
    expect(items()).toEqual(["guard"]);

    await userEvent.clear(screen.getByRole("searchbox", { name: /filter items/i }));
    await userEvent.type(screen.getByRole("searchbox", { name: /filter items/i }), "nope");
    expect(screen.getByText(/no item matches this filter/i)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Show all 4" }));
    expect(items()).toHaveLength(4);
  });

  it("opens already filtered when the overview links in with ?state=", async () => {
    renderAt(AgentsPage, "/?state=drifted-local");

    await screen.findByRole("button", { name: /mine on claude-code/ });
    expect(items()).toEqual(["mine"]);
    expect(screen.getByRole("button", { name: /edited here 1/ })).toHaveAttribute("aria-pressed", "true");
  });

  it("explains an edited file before showing its diff: it is kept, and how to keep it for good", async () => {
    renderAt(AgentsPage);
    await userEvent.click(await screen.findByRole("button", { name: "mine on claude-code: edited here" }));

    const panel = await screen.findByRole("region", { name: "mine on claude-code" });
    expect(api.diff).toHaveBeenCalledWith({ artifact: "mine", agent: "claude-code" });
    expect(within(panel).getByText(/applying keeps your version/i)).toBeInTheDocument();
    expect(await within(panel).findByText("− your installed copy — kept")).toBeInTheDocument();
    expect(within(panel).getByText("-my note")).toBeInTheDocument();
    expect(within(panel).getByText("loadout adopt mine --agent claude-code")).toBeInTheDocument();

    await userEvent.click(within(panel).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("region", { name: "mine on claude-code" })).not.toBeInTheDocument();
  });

  it("tells an update apart from an edit: the installed copy WILL be replaced, and no adopt hint", async () => {
    renderAt(AgentsPage);
    await userEvent.click(await screen.findByRole("button", { name: "newer on codex: update ready" }));

    const panel = await screen.findByRole("region", { name: "newer on codex" });
    expect(within(panel).getByText(/applying replaces the installed copy/i)).toBeInTheDocument();
    expect(await within(panel).findByText("+ your store's newer version")).toBeInTheDocument();
    expect(within(panel).queryByText(/loadout adopt/)).not.toBeInTheDocument();
  });

  it("names agents that are not on this machine instead of dropping them silently", async () => {
    renderAt(AgentsPage);
    expect(await screen.findByText(/not on this machine, so not shown: cursor/i)).toBeInTheDocument();
  });
});
