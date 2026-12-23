import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { StorePage } from "./Store";
import { StoreDetail } from "./StoreDetail";
import { api } from "../api";
import { renderAt } from "../test/render";

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

vi.mock("../api", async () =>
  (await import("../test/api")).apiWith(
    "artifacts",
    "artifact",
    "status",
    "diff",
  ),
);

const row = (artifact: string, agent: string, state: string) => ({ artifact, kind: "skill", agent, state });

beforeEach(() => {
  vi.mocked(api.artifacts).mockResolvedValue([
    { id: "go-cli", kind: "skill", path: "skills/go-cli", origin: "local" },
    { id: "secrets-scan", kind: "skill", path: "skills/secrets-scan", origin: "source:security-skills" },
    { id: "block-secrets", kind: "hook", path: "hooks/block-secrets", origin: "local" },
    { id: "plan", kind: "command", path: "commands/plan.md", origin: "local" },
  ]);
  vi.mocked(api.status).mockResolvedValue({
    rows: [
      row("go-cli", "claude-code", "drifted-local"),
      row("go-cli", "codex", "in-sync"),
      row("secrets-scan", "claude-code", "drifted-store"),
      row("secrets-scan", "codex", "drifted-store"),
      row("plan", "claude-code", "in-sync"),
    ],
    skips: [], broken: [],
  });
});

const names = () => screen.getAllByRole("listitem").map((li) => within(li).getByRole("link").getAttribute("href"));

describe("StorePage", () => {
  it("finds an item by part of its name or by the repo it comes from", async () => {
    renderAt(StorePage);
    const search = await screen.findByRole("searchbox", { name: /find an item/i });
    await screen.findByRole("link", { name: /go-cli/ });

    await userEvent.type(search, "SECR");
    expect(names()).toEqual(["/store/secrets-scan", "/store/block-secrets"]);

    await userEvent.clear(search);
    await userEvent.type(search, "security-skills");
    expect(names()).toEqual(["/store/secrets-scan"]);
  });

  it("combines the kind chips with the search, and offers a way back when nothing matches", async () => {
    renderAt(StorePage);
    await screen.findByRole("link", { name: /go-cli/ });

    await userEvent.type(screen.getByRole("searchbox"), "secr");
    await userEvent.click(screen.getByRole("button", { name: /hook 1/ }));
    expect(names()).toEqual(["/store/block-secrets"]);

    await userEvent.click(screen.getByRole("button", { name: /command 1/ }));
    expect(screen.getByText(/nothing matches “secr” among commands/i)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Show all 4" }));
    expect(names()).toHaveLength(4);
  });

  it("shows each item's most urgent install state and where, in plain words", async () => {
    renderAt(StorePage);

    const mine = (await screen.findByRole("link", { name: /go-cli/ })).closest("li")!;
    expect(await within(mine).findByText("edited here")).toBeInTheDocument();
    expect(within(mine).getByText("on claude-code · your edit is kept")).toBeInTheDocument();

    const sourced = screen.getByRole("link", { name: /secrets-scan/ }).closest("li")!;
    expect(within(sourced).getByText("update ready")).toBeInTheDocument();
    expect(within(sourced).getByText("on 2 agents · review to update")).toBeInTheDocument();
    expect(within(sourced).getByText("from security-skills")).toBeInTheDocument();

    const fine = screen.getByRole("link", { name: /plan/ }).closest("li")!;
    expect(within(fine).getByText("up to date")).toBeInTheDocument();
    expect(within(fine).queryByText(/^on /)).not.toBeInTheDocument();
  });

  it("puts what needs a look first, most urgent on top, and can show only that", async () => {
    vi.mocked(api.status).mockResolvedValue({
      rows: [
        row("go-cli", "claude-code", "drifted-store"),
        row("secrets-scan", "claude-code", "in-sync"),
        row("block-secrets", "claude-code", "missing"),
        row("plan", "claude-code", "conflict"),
      ],
      skips: [], broken: [],
    });
    renderAt(StorePage);
    await screen.findByText("conflict");

    // conflict, then update ready, then not installed; up to date keeps its place at the end
    expect(names()).toEqual(["/store/plan", "/store/go-cli", "/store/block-secrets", "/store/secrets-scan"]);
    expect(screen.getByText("on claude-code · yours is kept — you decide")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: /needs attention 3/ }));
    expect(names()).toEqual(["/store/plan", "/store/go-cli", "/store/block-secrets"]);

    await userEvent.click(screen.getByRole("button", { name: /needs attention 3/ }));
    expect(names()).toHaveLength(4);
  });

  it("offers no 'needs attention' filter when nothing needs it, and keeps the store's own order", async () => {
    vi.mocked(api.status).mockResolvedValue({ rows: [row("plan", "claude-code", "in-sync")], skips: [], broken: [] });
    renderAt(StorePage);
    await screen.findByText("up to date");

    expect(screen.queryByRole("button", { name: /needs attention/ })).not.toBeInTheDocument();
    expect(names()).toEqual(["/store/go-cli", "/store/secrets-scan", "/store/block-secrets", "/store/plan"]);
  });

  it("still lists the store when the install status cannot be loaded", async () => {
    vi.mocked(api.status).mockRejectedValue(new Error("boom"));
    renderAt(StorePage);

    expect(await screen.findByRole("link", { name: /go-cli/ })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("an empty store opens the list of every way to add something, including the ones only the CLI has", async () => {
    vi.mocked(api.artifacts).mockResolvedValue([]);
    renderAt(StorePage);

    expect(await screen.findByText(/your store is empty/i)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Follow a git repo" })).toHaveAttribute("href", "/sources");
    expect(screen.getByRole("link", { name: "Add an MCP server" })).toHaveAttribute("href", "/mcp");
    expect(screen.getByRole("link", { name: "Import a bundle" })).toHaveAttribute("href", "/export");
    // One command that works pasted as it is — no placeholders, no a|b|c.
    expect(screen.getByText("loadout new skill my-first-skill")).toBeInTheDocument();
  });

  it("keeps the ways to add folded away once the store has items, one click to open", async () => {
    renderAt(StorePage);
    await screen.findByRole("link", { name: /go-cli/ });
    expect(screen.queryByRole("link", { name: "Add an MCP server" })).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: /add to the store/i }));
    expect(screen.getByRole("link", { name: "Add an MCP server" })).toBeInTheDocument();
  });
});

describe("StoreDetail", () => {
  beforeEach(() => {
    vi.mocked(api.artifact).mockResolvedValue({
      artifact: { id: "go-cli", kind: "skill", path: "skills/go-cli", origin: "local" },
      files: { "SKILL.md": "# go-cli\nbody" },
    });
    vi.mocked(api.diff).mockResolvedValue([
      { agent: "claude-code", artifact: "go-cli", relPath: "skills/go-cli/SKILL.md", diff: "@@ -1 +1 @@\n-mine\n+store" },
    ]);
  });

  it("shows where the item is installed and opens the comparison for an agent that differs", async () => {
    renderAt(StoreDetail, "/store/go-cli", "/store/$artifactId");

    const installed = await screen.findByRole("region", { name: "Installed on" });
    const differs = await within(installed).findByRole("button", { name: /claude-code.*edited here/ });
    expect(within(installed).getByRole("button", { name: /codex.*up to date/ })).toBeDisabled();

    await userEvent.click(differs);
    const panel = await screen.findByRole("region", { name: "go-cli on claude-code" });
    expect(api.diff).toHaveBeenCalledWith({ artifact: "go-cli", agent: "claude-code" });
    expect(await within(panel).findByText("-mine")).toBeInTheDocument();
    expect(within(panel).getByText(/applying keeps your version/i)).toBeInTheDocument();
  });

  it("a broken item shows the server's reason and the way back, not an endless 'Loading…'", async () => {
    vi.mocked(api.artifact).mockRejectedValue(new Error("artifact go-cli: no such file or directory"));
    renderAt(StoreDetail, "/store/go-cli", "/store/$artifactId");

    expect(await screen.findByRole("alert")).toHaveTextContent("artifact go-cli: no such file or directory");
    expect(screen.getByRole("link", { name: "store" })).toHaveAttribute("href", "/store");
  });
});
