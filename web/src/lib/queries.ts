import type { Cursor } from "@luminyra/console/data-table/data-table";
import { infiniteQueryOptions, queryOptions, useInfiniteQuery } from "@tanstack/react-query";

import { api, type App, type AppKey, appPath, type AppSettings, type AuditEvent, type Group, type GroupDetail, type GroupMember, groupPath, type Overview, type PushSettings, type Query, type Report, reportPath, type User, type UserGroup, userPath, type WordList } from "@/lib/api";
import { qk } from "@/lib/query-keys";

// How many rows a page of a table has, which is one page of the API.
export const pageSize = 25;

// How many are shown of a list that has a page of its own.
const few = 5;

type Filter = Record<string, string | undefined>;
type Answer = Record<string, unknown>;

// lark's lists come in pages, each with the token of the next.
function pages<T>(key: readonly unknown[], path: string, name: string, query?: Query) {
  return infiniteQueryOptions({
    queryKey: key,
    queryFn: async ({ pageParam }) => {
      const r = await api.get<Answer>(path, { ...query, pageSize, pageToken: pageParam });
      return { items: (r[name] ?? []) as T[], next: String(r.nextPageToken ?? "") };
    },
    initialPageParam: "",
    getNextPageParam: (last) => last.next || undefined,
  });
}

// usePages reads such a list as a table's cursor.
export function usePages<T>(options: ReturnType<typeof pages<T>>): { cursor: Cursor<T>; error: Error | null; loading: boolean } {
  const q = useInfiniteQuery(options);
  return {
    cursor: { pages: q.data?.pages.map((p) => p.items) ?? [], hasMore: q.hasNextPage, loading: q.isFetching, load: () => q.fetchNextPage() },
    error: q.error,
    loading: q.isPending,
  };
}

const list = <T>(r: Answer, name: string) => (r[name] ?? []) as T[];

export const appsQuery = queryOptions({ queryKey: qk.apps(), queryFn: () => api.get<Answer>("apps").then((r) => list<App>(r, "apps")), staleTime: 60_000 });

export const appSettingsQuery = (app: string) => queryOptions({ queryKey: qk.appSettings(app), queryFn: () => api.get<AppSettings>(appPath(app)) });
export const appKeysQuery = (app: string) => queryOptions({ queryKey: qk.appKeys(app), queryFn: () => api.get<Answer>(appPath(app, "/keys")).then((r) => list<AppKey>(r, "keys")) });
export const pushQuery = (app: string) => queryOptions({ queryKey: qk.push(app), queryFn: () => api.get<PushSettings>(appPath(app, "/push")) });
export const wordListQuery = (app: string) => queryOptions({ queryKey: qk.wordList(app), queryFn: () => api.get<WordList>(appPath(app, "/wordList")) });

// Reports come in while the console is open: their number is read again each
// minute, which is as often as lark counts messages.
export const overviewQuery = (app: string) => queryOptions({ queryKey: qk.overview(app), queryFn: () => api.get<Overview>(appPath(app, "/overview")), refetchInterval: 60_000 });

const open = "REPORT_STATE_OPEN";
export const oldest = "REPORT_ORDER_OLDEST_FIRST";

// queueQuery is the open reports that wait longest, that one first.
export const queueQuery = (app: string, filter: Filter = {}) =>
  queryOptions({ queryKey: qk.queue(app, filter), queryFn: () => api.get<Answer>(appPath(app, "/reports"), { ...filter, state: open, order: oldest, pageSize: few }).then((r) => list<Report>(r, "reports")), refetchInterval: 60_000 });
export const reportsQuery = (app: string, filter: Filter) => pages<Report>(qk.reports(app, filter), appPath(app, "/reports"), "reports", filter);
export const latestReportsQuery = (app: string, filter: Filter) => queryOptions({ queryKey: qk.latestReports(app, filter), queryFn: () => api.get<Answer>(appPath(app, "/reports"), { ...filter, pageSize: few }).then((r) => list<Report>(r, "reports")) });
export const reportQuery = (app: string, id: string) => queryOptions({ queryKey: qk.report(app, id), queryFn: () => api.get<Report>(reportPath(app, id)) });

export const groupsQuery = (app: string, filter: Filter) => pages<Group>(qk.groups(app, filter), appPath(app, "/groups"), "groups", filter);
export const groupQuery = (app: string, id: string) => queryOptions({ queryKey: qk.group(app, id), queryFn: () => api.get<GroupDetail>(groupPath(app, id)) });
export const membersQuery = (app: string, group: string) => pages<GroupMember>(qk.members(app, group), groupPath(app, group, "/members"), "members");

export const userQuery = (app: string, id: string) => queryOptions({ queryKey: qk.user(app, id), queryFn: () => api.get<User>(userPath(app, id)) });
export const userGroupsQuery = (app: string, user: string) => pages<UserGroup>(qk.userGroups(app, user), userPath(app, user, "/groups"), "groups");
export const latestUserGroupsQuery = (app: string, user: string) => queryOptions({ queryKey: qk.latestUserGroups(app, user), queryFn: () => api.get<Answer>(userPath(app, user, "/groups"), { pageSize: few }).then((r) => list<UserGroup>(r, "groups")) });

export const auditQuery = (filter: Filter) => pages<AuditEvent>(qk.audit(filter), "audit", "events", filter);

// trailQuery is what operators did last to one report or group.
export const trailQuery = (app: string, type: "report" | "group", id: string) => queryOptions({ queryKey: qk.trail(app, type, id), queryFn: () => api.get<Answer>("audit", { appId: app, resourceType: type, resourceId: id, pageSize: 20 }).then((r) => list<AuditEvent>(r, "events")) });
