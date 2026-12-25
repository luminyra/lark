import { AppMark } from "@luminyra/console/app-mark";
import { useHost } from "@luminyra/console/embed";
import { Sidebar, switcherTrigger } from "@luminyra/console/sidebar";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger } from "@luminyra/console/ui/dropdown-menu";
import { useSidebar } from "@luminyra/console/ui/sidebar";
import { useQuery } from "@tanstack/react-query";
import { useLocation, useNavigate } from "@tanstack/react-router";
import { Check, ChevronsUpDown } from "lucide-react";
import { useTranslation } from "react-i18next";

import { nav, within } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { useAuditSearch } from "@/hooks/use-app-of-page";
import { markOf, useApps } from "@/hooks/use-apps";
import { useCurrentApp } from "@/hooks/use-current-app";
import type { App } from "@/lib/api";
import { overviewQuery } from "@/lib/queries";

// AppSwitcher picks the app whose pages follow it. It stays on the same
// page of the other app, or goes to its list when a report or a group is open.
function AppSwitcher({ current }: { current: App }) {
  const { t } = useTranslation();
  const { setOpenMobile } = useSidebar();
  const apps = useApps();
  const navigate = useNavigate();
  const page = useLocation({ select: (l) => /^\/apps\/[^/]+(\/(?:reports|groups))/.exec(l.pathname)?.[1] ?? "" });
  return (
    <DropdownMenu>
      <DropdownMenuTrigger aria-label={t("nav.switchApp", { name: current.name })} className={switcherTrigger}>
        <AppMark {...markOf(current)} size="sm" beside />
        <span className="min-w-0 flex-1 truncate font-medium group-data-[collapsible=icon]:hidden">{current.name}</span>
        <ChevronsUpDown className="size-4 shrink-0 text-sidebar-muted group-data-[collapsible=icon]:hidden" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="max-h-96 min-w-56">
        <DropdownMenuGroup>
          <DropdownMenuLabel>{t("nav.apps")}</DropdownMenuLabel>
          {apps.map((a) => (
            <DropdownMenuItem
              key={a.appId}
              onClick={() => {
                setOpenMobile(false);
                void navigate({ to: `/apps/${encodeURIComponent(a.appId)}${page}` as "/" });
              }}
            >
              <AppMark {...markOf(a)} size="xs" beside />
              <span className="truncate">{a.name}</span>
              {a.appId === current.appId && <Check className="ml-auto" />}
            </DropdownMenuItem>
          ))}
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function AppSidebar() {
  const { t } = useTranslation();
  const app = useCurrentApp();
  const hosted = !!useHost();
  const search = useAuditSearch();
  const pathname = useLocation({ select: (l) => l.pathname });
  const { me } = useSession();
  const { data } = useQuery({ ...overviewQuery(app?.appId ?? ""), enabled: me.apps.some((a) => a.appId === app?.appId) });
  const waiting = data?.openReports.value ?? 0;
  const groups = nav(app?.appId).map((group) => ({
    title: t(`nav.groups.${group.title}`),
    head: group.title === "app" && app && !hosted && <AppSwitcher current={app} />,
    items: group.items.map((item) => ({
      to: item.path,
      search: item.label === "audit" ? search : undefined,
      label: t(`nav.pages.${item.label}`),
      icon: item.icon,
      active: within(pathname, item),
      ...(item.label === "reports" && waiting > 0 && { count: waiting, countLabel: t("overview.reportsTodo", { count: waiting }) }),
    })),
  }));
  return <Sidebar tagline={t("nav.tagline")} groups={groups} />;
}
