import { Crumbs } from "@luminyra/console/crumbs";
import { useHost } from "@luminyra/console/embed";
import { useQuery } from "@tanstack/react-query";
import { useLocation, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { nav, within } from "@/components/layout/nav";
import { useApp } from "@/hooks/use-apps";
import { useKind } from "@/hooks/use-label";
import { groupQuery, reportQuery, userQuery } from "@/lib/queries";

// PageCrumbs names the app, the page and, on a detail page, the item by what
// the page read of it. Pages outside an app are named by their title alone.
export function PageCrumbs() {
  const { t } = useTranslation();
  const kind = useKind();
  const hosted = !!useHost();
  const pathname = useLocation({ select: (l) => l.pathname });
  const { app: id = "", report = "", group = "", user = "" } = useParams({ strict: false }) as Record<string, string | undefined>;
  const app = useApp(id);
  // The pages ask for these: they are only read here.
  const reported = useQuery({ ...reportQuery(id, report), enabled: false }).data;
  const opened = useQuery({ ...groupQuery(id, group), enabled: false }).data;
  const person = useQuery({ ...userQuery(id, user), enabled: false }).data;
  if (!id) return null;
  const outer = hosted ? [] : [{ label: app.name, wide: true }];
  if (user) return <Crumbs items={[...outer, { label: t("users.user") }, { label: person?.user.name || user }]} />;
  const page = nav(id)[0].items.find((i) => within(pathname, i));
  if (!page) return null;
  const here = { label: t(`nav.pages.${page.label}`), to: page.path };
  const part = /\/settings\/(push|words)$/.exec(pathname)?.[1] as "push" | "words" | undefined;
  const item = part ? t(`settings.${part}.title`) : report ? (reported ? kind(reported.kind) : report) : group ? opened?.group.name || group : "";
  return <Crumbs items={[...outer, here, ...(item ? [{ label: item }] : [])]} back={item ? here : undefined} />;
}
