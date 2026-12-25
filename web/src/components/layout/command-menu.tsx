import { AppMark } from "@luminyra/console/app-mark";
import { CommandPalette, PaletteGroup, PaletteRow } from "@luminyra/console/command-palette";
import { useHost } from "@luminyra/console/embed";
import type { CommandMenuProps } from "@luminyra/console/shell";
import { useNavigate } from "@tanstack/react-router";
import { Flag, User, Users } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { useAuditSearch } from "@/hooks/use-app-of-page";
import { markOf, useApps } from "@/hooks/use-apps";
import { useCurrentApp } from "@/hooks/use-current-app";

// CommandMenu jumps to a page or an app, looks up a group by its name, a
// report or a group by its ID and a user by theirs, and changes the console's
// preferences. It finds no messages: the console never does.
export default function CommandMenu({ open, onOpenChange }: CommandMenuProps) {
  const { t } = useTranslation();
  const { signOut } = useSession();
  const navigate = useNavigate();
  const hosted = !!useHost();
  const app = useCurrentApp();
  const apps = useApps();
  const search = useAuditSearch();
  const [query, setQuery] = useState("");
  const typed = query.trim();
  const at = { app: app?.appId ?? "" };
  const isID = /^\d{15,19}$/.test(typed);
  const isUser = typed.length > 2 && !/\s/.test(typed) && !isID;
  return (
    <CommandPalette open={open} onOpenChange={onOpenChange} query={query} onQueryChange={setQuery} onSignOut={signOut}>
      <PaletteGroup heading={t("finder.pages")}>
        {nav(app?.appId).flatMap((g) => g.items.map((item) => (
          <PaletteRow key={item.path} value={`page ${item.path}`} keywords={[t(`nav.pages.${item.label}`), item.label]} icon={item.icon} title={t(`nav.pages.${item.label}`)} sub={g.title === "app" ? app?.name : undefined} opens={{ path: item.path, search: item.label === "audit" ? search : undefined }} />
        )))}
      </PaletteGroup>

      {typed && app && (
        <PaletteGroup heading={t("finder.lookUp", { name: app.name })}>
          {isID ? (
            <>
              <PaletteRow key={`report ${typed}`} value={`look up report ${typed}`} keywords={[typed]} icon={Flag} title={t("finder.report", { id: typed })} runs={() => navigate({ to: "/apps/$app/reports/$report", params: { ...at, report: typed } })} />
              <PaletteRow key={`group ${typed}`} value={`look up group ${typed}`} keywords={[typed]} icon={Users} title={t("finder.group", { id: typed })} runs={() => navigate({ to: "/apps/$app/groups/$group", params: { ...at, group: typed } })} />
            </>
          ) : (
            <PaletteRow key={`groups ${typed}`} value={`look up groups ${typed}`} keywords={[typed]} icon={Users} title={t("finder.groups", { query: typed })} runs={() => navigate({ to: "/apps/$app/groups", params: at, search: { name: typed } })} />
          )}
          {isUser && <PaletteRow key={`user ${typed}`} value={`look up user ${typed}`} keywords={[typed]} icon={User} title={t("finder.user", { id: typed })} sub={t("finder.userHint")} runs={() => navigate({ to: "/apps/$app/users/$user", params: { ...at, user: typed } })} />}
        </PaletteGroup>
      )}

      {!hosted && apps.length > 1 && (
        <PaletteGroup heading={t("nav.apps")}>
          {apps.map((a) => (
            <PaletteRow key={a.appId} value={`app ${a.appId}`} keywords={[a.name, a.appId]} mark={<AppMark {...markOf(a)} size="sm" beside />} title={a.name} sub={a.appId} opens={{ title: a.name, path: `/apps/${encodeURIComponent(a.appId)}` }} />
          ))}
        </PaletteGroup>
      )}
    </CommandPalette>
  );
}
