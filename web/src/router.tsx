import type { RouterPlace } from "@luminyra/console/embed";
import { record, scrolls, withRecords } from "@luminyra/console/records";
import { NotFound } from "@luminyra/console/not-found";
import type { QueryClient } from "@tanstack/react-query";
import { type AnyRouter, createRootRouteWithContext, createRoute, createRouter, lazyRouteComponent } from "@tanstack/react-router";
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

const overview = createRoute({ getParentRoute, path: "/apps/$app", component: withRecords(lazyRouteComponent(() => import("@/features/overview"), "OverviewPage")) });

const reports = createRoute({
  getParentRoute,
  path: "/apps/$app/reports",
  // Without a state, the list is of the open reports.
  validateSearch: z.object({ state: z.enum(["upheld", "dismissed", "all"]).optional().catch(undefined), kind: text, reported: text, reporter: text, group: text }),
  component: withRecords(lazyRouteComponent(() => import("@/features/reports"), "Reports")),
});

const groups = createRoute({
  getParentRoute,
  path: "/apps/$app/groups",
  validateSearch: z.object({ name: text, owner: text, member: text, state: z.enum(["open", "silenced"]).optional().catch(undefined) }),
  component: withRecords(lazyRouteComponent(() => import("@/features/groups"), "Groups")),
});

const settings = createRoute({ getParentRoute, path: "/apps/$app/settings", component: withRecords(lazyRouteComponent(() => import("@/features/app-settings"), "AppSettingsPage")) });

const routeTree = root.addChildren([
  createRoute({ getParentRoute, path: "/", component: lazyRouteComponent(() => import("@/features/overview/start"), "Start") }),
  overview.addChildren([
    createRoute({ getParentRoute: () => overview, path: "users/$user", ...record(lazyRouteComponent(() => import("@/features/users/user-detail"), "UserDetail")) }),
  ]),
  reports.addChildren([
    createRoute({ getParentRoute: () => reports, path: "$report", ...record(lazyRouteComponent(() => import("@/features/reports/report-detail"), "ReportDetail")) }),
  ]),
  groups.addChildren([
    createRoute({ getParentRoute: () => groups, path: "$group", ...record(lazyRouteComponent(() => import("@/features/groups/group-detail"), "GroupPage")) }),
  ]),
  settings.addChildren([
    createRoute({ getParentRoute: () => settings, path: "words", ...record(lazyRouteComponent(() => import("@/features/app-settings/word-list"), "WordListPage")) }),
    createRoute({ getParentRoute: () => settings, path: "push", ...record(lazyRouteComponent(() => import("@/features/app-settings/push"), "PushPage")) }),
  ]),
  createRoute({
    getParentRoute,
    path: "/audit",
    validateSearch: z.object({ app: text, operator: text, action: text, report: text, group: text, from: day, to: day }),
    component: lazyRouteComponent(() => import("@/features/audit"), "Audit"),
  }),
]);

// makeRouter makes the router of these pages, for a history and the part of the
// address before them.
export const makeRouter = (at: RouterPlace) => {
  const router = createRouter({
    routeTree,
    ...at,
    parseSearch,
    stringifySearch,
    // Whoever renders the router passes the session and query client.
    context: { session: undefined!, queryClient: undefined! },
    defaultPreload: "intent",
    scrollRestoration: scrolls((): AnyRouter => router),
  });
  return router;
};

export type Router = ReturnType<typeof makeRouter>;

declare module "@tanstack/react-router" {
  interface Register {
    router: Router;
  }
}
