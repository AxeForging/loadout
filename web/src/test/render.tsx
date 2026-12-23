import type { FC } from "react";
import { render } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import type { SourcesNews } from "../api";
import { SyncDock } from "../components/SyncDock";

// Renders one page inside a real router and query client, at `at`
// (path + optional ?search). `path` is the route pattern the page expects,
// e.g. "/store/$artifactId".
export function renderAt(Page: FC, at = "/", path = "/") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const rootRoute = createRootRoute();
  const page = createRoute({ getParentRoute: () => rootRoute, path, component: Page });
  const router = createRouter({
    routeTree: rootRoute.addChildren([page]),
    history: createMemoryHistory({ initialEntries: [at] }),
  });
  return render(
    <QueryClientProvider client={client}>
      {/* eslint-disable-next-line @typescript-eslint/no-explicit-any */}
      <RouterProvider router={router as any} />
    </QueryClientProvider>,
  );
}

// A page with the sync dock below it, as the app shows it.
export const renderWithDock = (Page: FC) =>
  renderAt(() => (
    <>
      <Page />
      <SyncDock />
    </>
  ));

// What the api says about a store with this many changes waiting.
export const overview = (pending: number) => ({
  store: { name: "t", root: "/s", artifacts: 1 },
  agents: [],
  pending,
  conflicts: 0,
  states: {},
  broken: [],
});

// What the api remembers of the last check; nothing new unless told.
export const news = (over: Partial<SourcesNews>): SourcesNews => ({
  updates: 0,
  new: 0,
  unreachable: 0,
  checkedAt: "2026-01-01T00:00:00Z",
  due: false,
  byItself: true,
  ...over,
});
