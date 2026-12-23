import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { StorePage } from "../pages/Store";
import { AgentsPage } from "../pages/Agents";
import { SourcesPage } from "../pages/Sources";
import { api } from "../api";
import { renderAt } from "../test/render";

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

vi.mock("../api", async () =>
  (await import("../test/api")).apiWith(
    "artifacts",
    "status",
    "sources",
    "sourcesCheck",
    "diff",
  ),
);

// Regression: with the server stopped every list rendered its EMPTY state
// ("Nothing here yet", "No rows — the store is empty", "No sources
// registered yet") — telling someone their store was gone.
describe("a failed load is never shown as an empty store", () => {
  it("store: says loadout is not answering instead of 'nothing here yet'", async () => {
    vi.mocked(api.artifacts).mockRejectedValue(new TypeError("Failed to fetch"));
    vi.mocked(api.status).mockRejectedValue(new TypeError("Failed to fetch"));
    renderAt(StorePage);

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(/not answering/i);
    expect(alert).toHaveTextContent(/loadout serve/);
    expect(screen.queryByText(/nothing here yet/i)).not.toBeInTheDocument();
  });

  it("agents: shows the server's own message for a broken item, and retries on demand", async () => {
    vi.mocked(api.status)
      .mockRejectedValueOnce(new Error("artifact vanished-skill: no such file or directory"))
      .mockResolvedValue({
        rows: [{ artifact: "demo", kind: "skill", agent: "claude-code", state: "in-sync" }],
        skips: [], broken: [],
      });
    renderAt(AgentsPage);

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("artifact vanished-skill: no such file or directory");
    expect(alert).toHaveTextContent(/loadout doctor/);
    expect(screen.queryByText(/store is empty/i)).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("demo")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
  });

  it("store: says which address to open when signed out, and doesn't blame the store", async () => {
    vi.mocked(api.artifacts).mockRejectedValue(new Error("not signed in — open the address 'loadout serve' printed"));
    renderAt(StorePage);

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(/open the address/);
    expect(alert).not.toHaveTextContent(/broken/);
  });

  it("sources: says loadout is not answering instead of 'no sources yet'", async () => {
    vi.mocked(api.sources).mockRejectedValue(new TypeError("Failed to fetch"));
    renderAt(SourcesPage);

    expect(await screen.findByRole("alert")).toHaveTextContent(/not answering/i);
    expect(screen.queryByText(/no sources/i)).not.toBeInTheDocument();
  });
});
