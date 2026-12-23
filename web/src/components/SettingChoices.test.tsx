import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { SyncDock } from "./SyncDock";
import { answer } from "./SettingChoices";
import { api, type Clash, type SyncPlan } from "../api";

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

vi.mock("../api", async () => (await import("../test/api")).apiWith("overview", "status", "syncPlan", "syncApply", "diff"));

const clash: Clash = {
  agent: "claude-code",
  setting: "model",
  chosen: "",
  options: [
    { item: "base", source: "team", value: '"opus"' },
    { item: "mine", source: "", value: '"haiku"' },
  ],
};

const plan = (over: Partial<SyncPlan>): SyncPlan => ({
  token: "t1",
  changes: [],
  conflicts: [],
  broken: [],
  review: [],
  asks: [],
  settings: [],
  ...over,
});

async function review(...plans: SyncPlan[]) {
  vi.mocked(api.overview).mockResolvedValue({
    store: { name: "test", root: "/store", artifacts: 2 },
    agents: [],
    pending: 0,
    conflicts: 0,
    undecided: 1,
    states: {},
    broken: [],
  });
  vi.mocked(api.status).mockResolvedValue({ rows: [], skips: [], broken: [] });
  for (const p of plans) vi.mocked(api.syncPlan).mockResolvedValueOnce(p);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <SyncDock />
    </QueryClientProvider>,
  );
  await userEvent.click(await screen.findByRole("button", { name: "Review changes" }));
}

describe("choosing whose value counts", () => {
  it("picks nothing by itself and says whose each value is", async () => {
    await review(plan({ settings: [clash] }));
    const group = await screen.findByRole("group", { name: /model/ });
    for (const radio of within(group).getAllByRole("radio")) expect(radio).not.toBeChecked();
    expect(within(group).getByRole("radio", { name: /^"opus" — base, from team$/ })).toBeInTheDocument();
    expect(within(group).getByRole("radio", { name: /^"haiku" — mine, your own item$/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Nothing to write" })).toBeDisabled();
  });

  it("makes a new plan for the pick, and writes that one", async () => {
    await review(
      plan({ settings: [clash] }),
      plan({
        token: "t2",
        settings: [{ ...clash, chosen: "mine" }],
        changes: [
          {
            op: "update",
            agent: "claude-code",
            artifact: "mine",
            relPath: "settings.json",
            settings: [{ key: "model", from: '"opus"', to: '"haiku"' }],
            notes: ["your value of x looks like a secret"],
          },
        ],
      }),
    );
    await userEvent.click(await screen.findByRole("radio", { name: /haiku/ }));
    expect(api.syncPlan).toHaveBeenLastCalledWith(["model=mine"]);
    expect(await screen.findByText(/"opus" → "haiku"/)).toBeInTheDocument();
    expect(screen.getByText(/looks like a secret/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /haiku/ })).toBeChecked();
    vi.mocked(api.syncApply).mockResolvedValue({ applied: 1 });
    await userEvent.click(screen.getByRole("button", { name: "Write 1 file" }));
    expect(api.syncApply).toHaveBeenCalledWith("t2", false, []);
  });

  it("remembers a pick when the value is there already", async () => {
    await review(plan({ settings: [clash] }), plan({ token: "t2", settings: [{ ...clash, chosen: "mine" }] }));
    await userEvent.click(await screen.findByRole("radio", { name: /haiku/ }));
    expect(await screen.findByRole("button", { name: "Remember my choice" })).toBeEnabled();
  });

  it("asks again when the chosen item dropped the setting", async () => {
    await review(plan({ settings: [{ ...clash, gone: "base", options: [clash.options[1]] }] }));
    expect(await screen.findByText(/You chose base, and it doesn't set this any more/)).toBeInTheDocument();
    expect(screen.getByRole("radio")).not.toBeChecked();
  });

  it("lets the person keep their own value or take the item's, per setting", async () => {
    const kept = {
      op: "conflict",
      agent: "claude-code",
      artifact: "base",
      relPath: "settings.json",
      changedKeys: ["apiHost"],
      settings: [{ key: "apiHost", from: "yours", to: '"x.example"' }],
    };
    await review(plan({ conflicts: [kept] }), plan({ token: "t2" }), plan({ conflicts: [kept] }));
    expect(await screen.findByRole("radio", { name: /keep mine/ })).toBeChecked();
    await userEvent.click(screen.getByRole("radio", { name: /take it from base/ }));
    expect(api.syncPlan).toHaveBeenLastCalledWith(["apiHost=base"]);
    await userEvent.click(await screen.findByRole("radio", { name: /keep mine/ }));
    expect(api.syncPlan).toHaveBeenLastCalledWith([]);
  });

  it("has one answer per setting, whatever is in its name", () => {
    expect(answer(["a=x", 'env."B=C"=x'], 'env."B=C"', 'env."B=C"=y')).toEqual(["a=x", 'env."B=C"=y']);
    expect(answer(["a=x"], "a", "")).toEqual([]);
  });
});
