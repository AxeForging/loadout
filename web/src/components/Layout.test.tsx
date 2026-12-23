import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen, waitFor } from "@testing-library/react";
import { Layout } from "./Layout";
import { news, overview, renderAt } from "../test/render";
import { api } from "../api";

afterEach(cleanup);

vi.mock("../api", async () => (await import("../test/api")).apiWith("overview", "status", "sourcesNews", "sourcesCheck"));

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.overview).mockResolvedValue(overview(0));
  vi.mocked(api.status).mockResolvedValue({ rows: [], skips: [], broken: [] } as never);
  vi.mocked(api.sourcesCheck).mockResolvedValue([]);
});

describe("the sign on Sources in the menu", () => {
  it.each([
    [{ updates: 2, new: 1 }, "Sources, 2 updates, 1 new", "2"],
    [{ updates: 1 }, "Sources, 1 update", "1"],
    [{ new: 3 }, "Sources, 3 new", "new"],
  ])("%o is called %s", async (found, name, shown) => {
    vi.mocked(api.sourcesNews).mockResolvedValue(news(found));
    renderAt(Layout);
    const link = await screen.findByRole("link", { name });
    expect(link).toHaveTextContent(new RegExp(`Sources${shown}$`));
    expect(api.sourcesCheck).not.toHaveBeenCalled();
  });

  it("is absent without news", async () => {
    vi.mocked(api.sourcesNews).mockResolvedValue(news({ unreachable: 1 }));
    renderAt(Layout);
    expect(await screen.findByRole("link", { name: /Sources$/ })).toHaveTextContent(/Sources$/);
  });

  it("checks once behind the page when a day has passed, and then shows what it found", async () => {
    vi.mocked(api.sourcesNews)
      .mockResolvedValueOnce(news({ due: true }))
      .mockResolvedValue(news({ updates: 1 }));
    renderAt(Layout);
    expect(await screen.findByRole("link", { name: "Sources, 1 update" })).toBeInTheDocument();
    expect(api.sourcesCheck).toHaveBeenCalledTimes(1);
  });

  it("stays quiet when that check fails", async () => {
    vi.mocked(api.sourcesNews).mockResolvedValue(news({ due: true }));
    vi.mocked(api.sourcesCheck).mockRejectedValue(new Error("offline"));
    renderAt(Layout);
    await waitFor(() => expect(api.sourcesNews).toHaveBeenCalledTimes(2));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByText(/offline/)).not.toBeInTheDocument();
    expect(api.sourcesCheck).toHaveBeenCalledTimes(1);
  });

  it("never checks when it is switched off", async () => {
    vi.mocked(api.sourcesNews).mockResolvedValue(news({ due: true, byItself: false }));
    renderAt(Layout);
    await screen.findByRole("link", { name: /Sources$/ });
    expect(api.sourcesCheck).not.toHaveBeenCalled();
  });
});
