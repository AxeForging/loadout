import { vi } from "vitest";
import type { api } from "../api";

/**
 * The api module with these calls replaced by vi.fn(); everything else stays
 * real. For the factory of vi.mock:
 *
 *   vi.mock("../api", async () => (await import("../test/api")).apiWith("artifacts", "status"));
 */
export async function apiWith(...names: (keyof typeof api)[]) {
  const actual = await vi.importActual<typeof import("../api")>("../api");
  return {
    ...actual,
    api: { ...actual.api, ...Object.fromEntries(names.map((name) => [name, vi.fn()])) },
  };
}
