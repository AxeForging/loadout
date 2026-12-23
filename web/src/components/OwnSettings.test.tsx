import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { OwnSettings } from "./OwnSettings";
import { renderAt } from "../test/render";
import { api, type Setting } from "../api";

afterEach(cleanup);
vi.mock("../api", async () => (await import("../test/api")).apiWith("ownSettings", "ownSettingsAdopt"));

const setting = (over: Partial<Setting>): Setting => ({
  agent: "claude-code", name: "model", value: '"opus"', runs: false, refused: "", taken: false, ...over,
});

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(api.ownSettings).mockResolvedValue([
    {
      agent: "claude-code", file: "/h/.claude/settings.json", sum: "s1", problem: "",
      settings: [setting({ taken: true }), setting({ name: "apiKey", value: "***", refused: "looks like a secret" })],
    },
    { agent: "codex", file: "", sum: "", problem: "loadout can't take settings from codex yet", settings: [] },
  ]);
});

describe("OwnSettings", () => {
  it("ticks nothing, names what is in the store and the agent it can't read", async () => {
    renderAt(OwnSettings);
    expect(await screen.findByRole("checkbox", { name: /^model/ })).not.toBeChecked();
    expect(screen.getByRole("checkbox", { name: /apiKey/ })).toBeDisabled();
    expect(screen.getByText(/In your store already/)).toHaveTextContent("model");
    expect(screen.getByText("loadout can't take settings from codex yet")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Put 0 into the store" })).toBeDisabled();
  });

  it("puts only the ticked ones into the item named, for the file as it was shown", async () => {
    vi.mocked(api.ownSettingsAdopt).mockResolvedValue({ item: "base", settings: [setting({})], replaces: [] });
    renderAt(OwnSettings);
    await userEvent.click(await screen.findByRole("checkbox", { name: /^model/ }));
    const name = screen.getByLabelText("Item they go into");
    await userEvent.clear(name);
    await userEvent.type(name, "base");
    await userEvent.click(screen.getByRole("button", { name: "Put 1 into the store" }));
    expect(api.ownSettingsAdopt).toHaveBeenCalledWith({ agent: "claude-code", sum: "s1", item: "base", settings: ["claude-code/model"], replace: false });
    expect(await screen.findByRole("status")).toHaveTextContent("1 in base");
  });

  it("shows the value an item has before it is replaced, and asks", async () => {
    vi.mocked(api.ownSettingsAdopt)
      .mockResolvedValueOnce({ item: "my-settings", settings: [setting({})], replaces: [setting({ value: '"haiku"' })] })
      .mockResolvedValueOnce({ item: "my-settings", settings: [setting({})], replaces: [] });
    renderAt(OwnSettings);
    await userEvent.click(await screen.findByRole("checkbox", { name: /^model/ }));
    await userEvent.click(screen.getByRole("button", { name: "Put 1 into the store" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Nothing written yet: my-settings has other values now.");
    expect(screen.getByRole("status")).toHaveTextContent('model: "haiku"');
    await userEvent.click(screen.getByRole("button", { name: "Replace it" }));
    expect(api.ownSettingsAdopt).toHaveBeenLastCalledWith(expect.objectContaining({ replace: true, settings: ["claude-code/model"] }));
    expect(await screen.findByText(/Whoever gets your store can read them/)).toBeInTheDocument();
  });

  it("says why it was refused", async () => {
    vi.mocked(api.ownSettingsAdopt).mockRejectedValue(new Error("settings.json changed since you looked at it: look again"));
    renderAt(OwnSettings);
    await userEvent.click(await screen.findByRole("checkbox", { name: /^model/ }));
    await userEvent.click(screen.getByRole("button", { name: "Put 1 into the store" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("look again");
  });
});
