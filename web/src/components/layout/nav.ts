import { Flag, LayoutDashboard, type LucideIcon, ScrollText, Settings2, Users } from "lucide-react";

export interface NavItem {
  path: string;
  label: "overview" | "reports" | "groups" | "settings" | "audit";
  icon: LucideIcon;
}

export interface NavGroup {
  title: "app" | "records";
  items: NavItem[];
}

// nav lists the console's pages: those of the current app, if there is one,
// and the audit log. Every role sees them all, and what someone may not do is
// left off the pages themselves. A user has a page too, which no list leads to:
// lark has none of its users.
export function nav(app?: string): NavGroup[] {
  const at = `/apps/${encodeURIComponent(app ?? "")}`;
  return [
    ...(app
      ? [
          {
            title: "app" as const,
            items: [
              { path: at, label: "overview" as const, icon: LayoutDashboard },
              { path: `${at}/reports`, label: "reports" as const, icon: Flag },
              { path: `${at}/groups`, label: "groups" as const, icon: Users },
              { path: `${at}/settings`, label: "settings" as const, icon: Settings2 },
            ],
          },
        ]
      : []),
    { title: "records", items: [{ path: "/audit", label: "audit", icon: ScrollText }] },
  ];
}

// within says whether the open page is an item's own or one below it. The
// overview has all pages of its app below it.
export function within(pathname: string, item: NavItem): boolean {
  return pathname === item.path || (item.label !== "overview" && pathname.startsWith(`${item.path}/`));
}
