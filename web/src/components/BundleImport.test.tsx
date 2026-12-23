import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BundleImport } from "./BundleImport";
import { api, type BundleImportPlan } from "../api";

afterEach(cleanup);

vi.mock("../api", async () =>
  (await import("../test/api")).apiWith(
    "bundleImportPlan",
    "bundleImportPlanYAML",
    "bundleImportApply",
  ),
);

function renderWithClient() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <BundleImport />
    </QueryClientProvider>,
  );
}

const bundleFile = new File(["fake-archive-bytes"], "team.loadout.tar.gz", {
  type: "application/gzip",
});

const samplePlan: BundleImportPlan = {
  token: "tok-123",
  meta: { name: "team-kit", createdBy: "loadout cli", createdAt: "2026-01-01T00:00:00Z", artifacts: 2 },
  new: [{ id: "extra", kind: "skill", path: "skills/extra" }],
  conflicts: [],
  identical: [],
  sources: [],
  warnings: [],
  review: [],
};

describe("BundleImport", () => {
  it("renders the idle upload prompt", () => {
    renderWithClient();
    expect(screen.getByText("Choose bundle or YAML…")).toBeInTheDocument();
  });

  it("shows a pending state while the plan request is in flight", async () => {
    let resolvePlan!: (p: BundleImportPlan) => void;
    vi.mocked(api.bundleImportPlan).mockReturnValue(
      new Promise((resolve) => {
        resolvePlan = resolve;
      }),
    );
    renderWithClient();

    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, bundleFile);

    expect(await screen.findByText("Reviewing…")).toBeInTheDocument();
    resolvePlan(samplePlan);
  });

  it("shows an error state when the plan request fails", async () => {
    vi.mocked(api.bundleImportPlan).mockRejectedValue(new Error("not a loadout bundle"));
    renderWithClient();

    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, bundleFile);

    expect(await screen.findByText(/not a loadout bundle/)).toBeInTheDocument();
  });

  it("renders the plan review with new/conflict/source counts once resolved", async () => {
    vi.mocked(api.bundleImportPlan).mockResolvedValue(samplePlan);
    renderWithClient();

    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, bundleFile);

    await waitFor(() => expect(screen.getByText(/team-kit/)).toBeInTheDocument());
    expect(screen.getByText("extra")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add 1 to my store" })).toBeInTheDocument();
  });

  it("switches to the paste-YAML tab and reviews a pasted document", async () => {
    vi.mocked(api.bundleImportPlanYAML).mockResolvedValue(samplePlan);
    renderWithClient();

    await userEvent.click(screen.getByText("paste YAML"));
    expect(screen.queryByText("Choose bundle or YAML…")).not.toBeInTheDocument();

    await userEvent.type(
      screen.getByPlaceholderText(/Paste a loadout-config\/v1 YAML document/),
      "apiVersion: loadout-config/v1",
    );
    await userEvent.click(screen.getByText("Review"));

    await waitFor(() => expect(screen.getByText(/team-kit/)).toBeInTheDocument());
    expect(api.bundleImportPlanYAML).toHaveBeenCalledWith("apiVersion: loadout-config/v1");
  });

  it("the Review button is disabled until something is pasted", async () => {
    renderWithClient();
    await userEvent.click(screen.getByText("paste YAML"));

    expect(screen.getByText("Review")).toBeDisabled();
  });

  it("accepts YAML files in the file picker, not just tar.gz", () => {
    renderWithClient();
    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    const accept = input.getAttribute("accept") ?? "";
    expect(accept).toContain(".yaml");
    expect(accept).toContain(".yml");
    expect(accept).toContain(".tar.gz");
  });

  it("surfaces reserved-name warnings in the plan review", async () => {
    vi.mocked(api.bundleImportPlan).mockResolvedValue({
      ...samplePlan,
      warnings: ["plan collides with Claude Code's built-in /plan"],
    });
    renderWithClient();

    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, bundleFile);

    await waitFor(() => expect(screen.getByText(/built-in \/plan/)).toBeInTheDocument());
  });

  it("shows what the bundle can run, and more when it replaces mine", async () => {
    vi.mocked(api.bundleImportPlan).mockResolvedValue({
      ...samplePlan,
      conflicts: [{ id: "go-cli", kind: "skill", path: "skills/go-cli" }],
      review: [
        { artifact: "guard", kind: "hook", does: "runs", what: "run.sh on pre-tool, for Bash" },
        { artifact: "go-cli", kind: "skill", does: "runs", what: "files that can run: scripts/a.sh", onlyIfReplaced: true },
      ],
    });
    renderWithClient();
    await userEvent.upload(document.querySelector('input[type="file"]') as HTMLInputElement, bundleFile);

    const box = await screen.findByRole("region", { name: "What this can run or allow" });
    expect(box).toHaveTextContent("run.sh on pre-tool, for Bash");
    expect(box).not.toHaveTextContent("scripts/a.sh");
    await userEvent.click(screen.getByRole("checkbox"));
    expect(box).toHaveTextContent("scripts/a.sh");
  });

  it("keeps my version of a clashing item unless I name it for replacement", async () => {
    vi.mocked(api.bundleImportPlan).mockResolvedValue({
      ...samplePlan,
      conflicts: [{ id: "go-cli", kind: "skill", path: "skills/go-cli" }],
    });
    vi.mocked(api.bundleImportApply).mockResolvedValue({ applied: ["extra"], sourcesAdded: 0 });
    renderWithClient();
    await userEvent.upload(document.querySelector('input[type="file"]') as HTMLInputElement, bundleFile);

    // Default: mine is kept, and the plan says so in words.
    expect(await screen.findByText("= keep mine")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add 1 to my store" })).toBeInTheDocument();

    // Opting in names the item and changes the button to say what is lost.
    await userEvent.click(screen.getByRole("checkbox", { name: /replace my go-cli with the bundle's version/i }));
    expect(screen.getByText("! replace mine")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Add 1 + replace 1 of mine" }));
    expect(api.bundleImportApply).toHaveBeenCalledWith("tok-123", true);
  });

  it("says in plain words that a file is not a bundle, keeping the detail", async () => {
    vi.mocked(api.bundleImportPlan).mockRejectedValue(new Error("parse flat config: [1:1] string was used"));
    renderWithClient();
    await userEvent.upload(document.querySelector('input[type="file"]') as HTMLInputElement, bundleFile);

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(/could not read this as a loadout bundle/i);
    expect(alert).toHaveTextContent("parse flat config: [1:1] string was used");
    expect(alert).toHaveTextContent(/nothing was changed/i);
  });
});
