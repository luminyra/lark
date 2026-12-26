import type { RouterPlace } from "@luminyra/console/embed";
import { NotFound } from "@luminyra/console/not-found";
import type { QueryClient } from "@tanstack/react-query";
import { createRootRouteWithContext, createRoute, createRouter, lazyRouteComponent } from "@tanstack/react-router";
import { z } from "zod";

import { AuthenticatedLayout } from "@/components/layout/authenticated-layout";
import type { Session } from "@/context/session";
import { parseSearch, stringifySearch } from "@/lib/search";

interface RouterContext {
  session: Session;
  queryClient: QueryClient;
}

// Routes live in the URL's hash, so any static host serves one file for
// every page and a reload never reaches the API's paths. Each page is its
// own chunk, loaded when the page is first opened.
const root = createRootRouteWithContext<RouterContext>()({ component: AuthenticatedLayout, notFoundComponent: NotFound });
const getParentRoute = () => root;

// The filters of a list are in its address. One that makes no sense, as in
// a link typed by hand, is left out.
const text = z.coerce.string().optional().catch(undefined);
const day = z.iso.date().optional().catch(undefined);

const routeTree = root.addChildren([
  createRoute({ getParentRoute, path: "/", component: lazyRouteComponent(() => import("@/features/overview/start"), "Start") }),
  createRoute({ getParentRoute, path: "/apps/$app", component: lazyRouteComponent(() => import("@/features/overview"), "OverviewPage") }),
  createRoute({
    getParentRoute,
    path: "/apps/$app/reports",
    // Without a state, the list is of the open reports.
    validateSearch: z.object({ state: z.enum(["upheld", "dismissed", "all"]).optional().catch(undefined), kind: text, reported: text, reporter: text, group: text }),
    component: lazyRouteComponent(() => import("@/features/reports"), "Reports"),
  }),
  createRoute({ getParentRoute, path: "/apps/$app/reports/$report", component: lazyRouteComponent(() => import("@/features/reports/report-detail"), "ReportDetail") }),
  createRoute({
    getParentRoute,
    path: "/apps/$app/groups",
    validateSearch: z.object({ name: text, owner: text, member: text, state: z.enum(["open", "silenced"]).optional().catch(undefined) }),
    component: lazyRouteComponent(() => import("@/features/groups"), "Groups"),
  }),
  createRoute({ getParentRoute, path: "/apps/$app/groups/$group", component: lazyRouteComponent(() => import("@/features/groups/group-detail"), "GroupPage") }),
  createRoute({ getParentRoute, path: "/apps/$app/users/$user", component: lazyRouteComponent(() => import("@/features/users/user-detail"), "UserDetail") }),
  createRoute({ getParentRoute, path: "/apps/$app/settings", component: lazyRouteComponent(() => import("@/features/app-settings"), "AppSettingsPage") }),
  createRoute({ getParentRoute, path: "/apps/$app/settings/words", component: lazyRouteComponent(() => import("@/features/app-settings/word-list"), "WordListPage") }),
  createRoute({ getParentRoute, path: "/apps/$app/settings/push", component: lazyRouteComponent(() => import("@/features/app-settings/push"), "PushPage") }),
  createRoute({
    getParentRoute,
    path: "/audit",
    validateSearch: z.object({ app: text, operator: text, action: text, report: text, group: text, from: day, to: day }),
    component: lazyRouteComponent(() => import("@/features/audit"), "Audit"),
  }),
]);

// makeRouter makes the router of these pages, for a history and the part of the
// address before them.
export const makeRouter = (at: RouterPlace) => createRouter({
  routeTree,
  ...at,
  parseSearch,
  stringifySearch,
  // Whoever renders the router passes the session and query client.
  context: { session: undefined!, queryClient: undefined! },
  defaultPreload: "intent",
  scrollRestoration: true,
});

export type Router = ReturnType<typeof makeRouter>;

declare module "@tanstack/react-router" {
  interface Register {
    router: Router;
  }
}
