import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ShareRepo } from "./ShareRepo";
import { api, type SharePlan } from "../api";

afterEach(cleanup);

vi.mock("../api", async () =>
  (await import("../test/api")).apiWith("artifacts", "shares", "sharePlan", "shareCommit", "sharePush"),
);

const plan = (over: Partial<SharePlan> = {}): SharePlan => ({
  address: "git@example.com:team/kit.git",
  branch: "main",
  public: "yes",
  author: "Alice <alice@example.com>",
  message: "add skill review",
  items: [{ kind: "skill", id: "review", yours: "review", state: "new", from: "" }],
  files: [
    { path: "skills/review/SKILL.md", state: "new", executable: false, bytes: 9, diff: "--- /dev/null\n+++ b/x\n@@ -0,0 +1 @@\n+Read it twice.\n" },
    { path: "skills/review/run.sh", state: "new", executable: true, bytes: 12, diff: "" },
  ],
  leftOut: [],
  stays: [],
  ...over,
});

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(api.artifacts).mockResolvedValue([
    { id: "review", kind: "skill", path: "skills/review" },
    { id: "alpha", kind: "skill", path: "skills/alpha", origin: "source:other" },
  ]);
  vi.mocked(api.shares).mockResolvedValue({ addresses: [] });
  vi.mocked(api.sharePlan).mockResolvedValue({ plan: plan(), token: "t1" });
  vi.mocked(api.shareCommit).mockResolvedValue({ commit: "0123456789abcdef", folder: "/data/shares/kit", token: "t2" });
  vi.mocked(api.sharePush).mockResolvedValue({ sent: true, cantWrite: "" });
});

async function look() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ShareRepo />
    </QueryClientProvider>,
  );
  await userEvent.type(screen.getByLabelText("Address of the repo"), "git@example.com:team/kit.git");
  await userEvent.click(await screen.findByRole("checkbox", { name: /^review/ }));
  await userEvent.click(screen.getByRole("button", { name: "Show what goes out" }));
}

describe("ShareRepo", () => {
  it("shows everything first, and commits and sends with a click each", async () => {
    await look();
    expect(api.sharePlan).toHaveBeenCalledWith({
      url: "git@example.com:team/kit.git", items: ["skill/review"], remove: [], notSecret: [], force: false,
    });
    expect(screen.getByRole("checkbox", { name: /alpha.*from other/ })).not.toBeChecked();
    expect(await screen.findByText("+Read it twice.")).toBeInTheDocument();
    expect(within(screen.getByRole("group", { name: "skills/review/run.sh" })).getByText(/12 bytes/)).toBeInTheDocument();
    expect(screen.getByText("can be run")).toBeInTheDocument();
    expect(screen.getByText("Anyone can read this repo")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Send it/ })).not.toBeInTheDocument();

    const message = screen.getByLabelText("Message");
    await userEvent.clear(message);
    await userEvent.type(message, "our reviews");
    await userEvent.click(screen.getByRole("button", { name: "Make the commit" }));
    expect(api.shareCommit).toHaveBeenCalledWith("t1", "our reviews");
    expect(await screen.findByText(/Nothing is sent yet/)).toBeInTheDocument();
    expect(api.sharePush).not.toHaveBeenCalled();

    await userEvent.click(screen.getByRole("button", { name: "Send it to git@example.com:team/kit.git" }));
    expect(api.sharePush).toHaveBeenCalledWith("t2");
    expect(await screen.findByText(/■ Sent/)).toBeInTheDocument();
  });

  it("names what is left out, and looks again when the person overrules it", async () => {
    vi.mocked(api.sharePlan).mockResolvedValue({
      token: "t1",
      plan: plan({
        leftOut: [
          { kind: "command", id: "pass", setting: "", file: "pass.md", line: 2, why: "looks like a secret", secret: true, theirs: false },
          { kind: "skill", id: "one", setting: "", file: "", line: 0, why: "it changed in the repo", secret: false, theirs: true },
        ],
        stays: [{ kind: "skill", id: "hers", yours: "", state: "", from: "" }],
      }),
    });
    await look();
    expect(await screen.findByText(/pass\.md line 2 looks like a secret/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "There is no secret in pass" }));
    expect(api.sharePlan).toHaveBeenLastCalledWith(expect.objectContaining({ notSecret: ["command/pass"], force: false }));
    await userEvent.click(await screen.findByRole("button", { name: "Show it with mine in place of theirs" }));
    expect(api.sharePlan).toHaveBeenLastCalledWith(expect.objectContaining({ notSecret: ["command/pass"], force: true }));
    await userEvent.click(await screen.findByRole("button", { name: "Take hers out of the repo" }));
    expect(api.sharePlan).toHaveBeenLastCalledWith(expect.objectContaining({ items: ["skill/review"], remove: ["skill/hers"] }));
    expect(api.shareCommit).not.toHaveBeenCalled();
  });

  it("never asks to share and to take out the same item", async () => {
    vi.mocked(api.sharePlan).mockResolvedValue({
      token: "t1",
      plan: plan({
        leftOut: [{ kind: "skill", id: "hers", setting: "", file: "", line: 0, why: "it changed in the repo", secret: false, theirs: true }],
        stays: [
          { kind: "skill", id: "hers", yours: "", state: "", from: "" },
          { kind: "skill", id: "review", yours: "", state: "", from: "" },
        ],
      }),
    });
    await look();
    await userEvent.click(await screen.findByRole("button", { name: "Take review out of the repo" }));
    expect(api.sharePlan).toHaveBeenLastCalledWith(expect.objectContaining({ items: [], remove: ["skill/review"] }));
    // None ticked: the items on show stay, without the one that goes.
    await userEvent.click(await screen.findByRole("checkbox", { name: /^review/ }));
    await userEvent.click(screen.getByRole("button", { name: "Show what goes out" }));
    await userEvent.click(await screen.findByRole("button", { name: "Take hers out of the repo" }));
    expect(api.sharePlan).toHaveBeenLastCalledWith(expect.objectContaining({ items: ["skill/review"], remove: ["skill/hers"] }));
  });

  it("says which of yours goes out, how to choose between two, and that comments go", async () => {
    vi.mocked(api.sharePlan).mockResolvedValue({
      token: "t1",
      plan: plan({
        items: [{ kind: "skill", id: "tool", yours: "tool-theirs", state: "changed", from: "" }],
        leftOut: [
          { kind: "skill", id: "a", setting: "", file: "", line: 0, why: "b would be skill x in the repo too", secret: false, theirs: false, thenShare: "loadout share u a" },
        ],
        listAnew: true,
        listLoses: ["notes", "owner"],
      }),
    });
    await look();
    expect(await screen.findByText(/your tool-theirs/)).toBeInTheDocument();
    expect(screen.getByText("loadout share u a")).toBeInTheDocument();
    expect(screen.getByText(/written anew: comments in it go, and what loadout doesn't know: notes, owner\./)).toBeInTheDocument();
  });

  it("says how to take theirs, and doesn't call it all shared when something was held back", async () => {
    vi.mocked(api.sharePlan).mockResolvedValue({
      token: "t1",
      plan: plan({
        items: [],
        files: [],
        leftOut: [
          {
            kind: "skill", id: "one", setting: "", file: "", line: 0, why: "it changed in the repo", secret: false, theirs: true,
            take: ["loadout source add u --none --name kit", "loadout source import kit one --as one-theirs"], thenShare: "loadout share u one-theirs",
          },
        ],
      }),
    });
    await look();
    expect(await screen.findByText("loadout source import kit one --as one-theirs")).toBeInTheDocument();
    expect(screen.getByText("loadout share u one-theirs")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("held back");
    expect(screen.queryByText(/Nothing to share/)).not.toBeInTheDocument();
  });

  it("gives a way on without write access", async () => {
    vi.mocked(api.sharePush).mockResolvedValue({ sent: false, cantWrite: "403" });
    await look();
    await userEvent.click(await screen.findByRole("button", { name: "Make the commit" }));
    await userEvent.click(await screen.findByRole("button", { name: /^Send it/ }));
    expect(await screen.findByText(/You can't write to this repo/)).toBeInTheDocument();
    expect(screen.getByText(/repo of your own/)).toBeInTheDocument();
    expect(screen.queryByText(/■ Sent/)).not.toBeInTheDocument();
  });

  it("drops the review when the address or the items change", async () => {
    await look();
    await screen.findByRole("button", { name: "Make the commit" });
    await userEvent.click(screen.getByRole("checkbox", { name: /alpha/ }));
    expect(screen.queryByRole("button", { name: "Make the commit" })).not.toBeInTheDocument();
  });

  it("says a problem in words", async () => {
    vi.mocked(api.sharePlan).mockRejectedValue(new Error("no access to this repo"));
    await look();
    expect(await screen.findByRole("alert")).toHaveTextContent("no access to this repo");
  });
});
