type Filter = Record<string, string | number | undefined>;

// qk names every query the console caches; each key starts with its own
// first segment and holds one shape of data.
export const qk = {
  config: () => ["config"] as const,
  wardCallback: () => ["ward-callback"] as const,
  me: (session: string) => ["me", session] as const,
  apps: () => ["apps"] as const,
  appSettings: (app: string) => ["app-settings", app] as const,
  appKeys: (app: string) => ["app-keys", app] as const,
  push: (app: string) => ["push", app] as const,
  wordList: (app: string) => ["word-list", app] as const,
  overview: (app: string) => ["overview", app] as const,
  queue: (app: string, filter: Filter) => ["queue", app, filter] as const,
  reports: (app: string, filter: Filter) => ["reports", app, filter] as const,
  latestReports: (app: string, filter: Filter) => ["latest-reports", app, filter] as const,
  report: (app: string, id: string) => ["report", app, id] as const,
  groups: (app: string, filter: Filter) => ["groups", app, filter] as const,
  group: (app: string, id: string) => ["group", app, id] as const,
  members: (app: string, group: string) => ["members", app, group] as const,
  user: (app: string, id: string) => ["user", app, id] as const,
  userGroups: (app: string, user: string) => ["user-groups", app, user] as const,
  latestUserGroups: (app: string, user: string) => ["latest-user-groups", app, user] as const,
  audit: (filter: Filter) => ["audit", filter] as const,
  trail: (app: string, type: string, id: string) => ["trail", app, type, id] as const,
};
