import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { api } from "./api";
import { SignedIn } from "./components/SignedIn";
import { key, refuseKey, takeKey } from "./session";

const one = "0123456789abcdef0123456789abcdef";
const two = one.split("").reverse().join("");
const locked = "Open the address from your terminal";

let calls: { url: string; headers: Headers }[];
let answer: () => Response;

beforeEach(() => {
  localStorage.clear();
  refuseKey(key()); // what the last test left in this tab
  history.replaceState(null, "", "/");
  calls = [];
  answer = () => Response.json({});
  vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
    calls.push({ url, headers: new Headers(init?.headers) });
    return Promise.resolve(answer());
  });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const show = () =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <SignedIn>
        <p>the store</p>
      </SignedIn>
    </QueryClientProvider>,
  );

describe("the key in the printed address", () => {
  it("leaves the address bar and the history, and nothing else of the address", () => {
    history.replaceState(null, "", `/agents?state=missing#${one}`);
    const entries = history.length;
    expect(takeKey()).toBe(true);
    expect(location.href).toBe(`${location.origin}/agents?state=missing`);
    expect(history.length).toBe(entries);
    expect(key()).toBe(one);
  });

  it.each(["", "#", "#changes", `#${one}0`, `#${one.slice(1)}`, `#x${one}`])("takes nothing from %j", (hash) => {
    history.replaceState(null, "", "/" + hash);
    expect(takeKey()).toBe(false);
    expect(key()).toBe("");
  });

  it("is in no cookie and no address of a call, only in its header", async () => {
    history.replaceState(null, "", `/#${one}`);
    takeKey();
    await api.overview();
    await api.syncPlan();
    await api.bundleImportPlan(new File(["x"], "b.tar.gz"));
    await api.bundleExportSelected({ artifactIds: [], profileNames: [], libraryEntryIds: [], sources: false });
    expect(calls).toHaveLength(4);
    for (const c of calls) {
      expect(c.url).not.toContain(one);
      expect(c.headers.get("Authorization")).toBe(`Bearer ${one}`);
    }
    // An upload has a boundary only the browser knows.
    expect(calls.map((c) => c.headers.get("Content-Type"))).toEqual(["application/json", "application/json", null, "application/json"]);
    expect(document.cookie).toBe("");
  });

  it("is the newest one, also when another tab opened it", async () => {
    history.replaceState(null, "", `/#${one}`);
    takeKey();
    await api.overview();
    localStorage.setItem("loadout-key", two);
    await api.overview();
    expect(calls.map((c) => c.headers.get("Authorization"))).toEqual([`Bearer ${one}`, `Bearer ${two}`]);
  });

  // Any website can open http://127.0.0.1:4600/# with 32 letters of its choice.
  it("never puts a key that opens nothing in place of the one that works", async () => {
    localStorage.setItem("loadout-key", one);
    history.replaceState(null, "", `/#${"0".repeat(32)}`);
    expect(takeKey()).toBe(true);
    answer = () =>
      calls.at(-1)?.headers.get("Authorization") === `Bearer ${one}` ? Response.json({}) : Response.json({ error: "not signed in" }, { status: 401 });
    show();
    expect(await screen.findByText("the store")).toBeInTheDocument();
    expect(localStorage.getItem("loadout-key")).toBe(one);
    calls = [];
    await api.syncPlan();
    expect(calls.map((c) => c.headers.get("Authorization"))).toEqual([`Bearer ${one}`]);
  });

  it("is kept for other tabs once it opened something, and tried only once when it doesn't", async () => {
    history.replaceState(null, "", `/#${two}`);
    takeKey();
    expect(localStorage.getItem("loadout-key")).toBeNull();
    await api.overview();
    expect(localStorage.getItem("loadout-key")).toBe(two);
    answer = () => Response.json({ error: "not signed in" }, { status: 401 });
    calls = [];
    await expect(api.overview()).rejects.toThrow("not signed in");
    expect(calls).toHaveLength(1);
  });

  it("still works in a browser that gives the page no storage", () => {
    const refuse = () => {
      throw new DOMException("no", "SecurityError");
    };
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(refuse);
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(refuse);
    history.replaceState(null, "", `/#${two}`);
    expect(takeKey()).toBe(true);
    expect(key()).toBe(two);
  });
});

describe("SignedIn", () => {
  it("shows the UI to a browser with the key", async () => {
    localStorage.setItem("loadout-key", one);
    show();
    expect(await screen.findByText("the store")).toBeInTheDocument();
  });

  it("says what to open without a key, and asks the server nothing", () => {
    localStorage.setItem("loadout-key", "");
    show();
    expect(screen.getByRole("heading", { name: locked })).toBeInTheDocument();
    expect(screen.queryByText("the store")).toBeNull();
    expect(calls).toHaveLength(0);
  });

  it("says what to open when the key is from an earlier run", async () => {
    localStorage.setItem("loadout-key", one);
    answer = () => Response.json({ error: "not signed in — open the address" }, { status: 401 });
    show();
    expect(await screen.findByRole("heading", { name: locked })).toBeInTheDocument();
    expect(screen.queryByText("the store")).toBeNull();
  });

  it("leaves another problem to the page", async () => {
    localStorage.setItem("loadout-key", one);
    answer = () => Response.json({ error: "the store is broken" }, { status: 500 });
    show();
    expect(await screen.findByText("the store")).toBeInTheDocument();
  });
});
