import { AppMark } from "@luminyra/console/app-mark";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { useHost } from "@luminyra/console/embed";
import { Filters, PickFilter, RangeFilter, TextFilter } from "@luminyra/console/filters";
import { columns } from "@luminyra/console/lib/table";
import { useFilters } from "@luminyra/console/lib/use-filters";
import { PageHeader } from "@luminyra/console/page-header";
import { Card } from "@luminyra/console/ui/card";
import { Hint, When } from "@luminyra/console/when";
import { getRouteApi, Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { actions, ActionTile, Did, useAction } from "@/components/event";
import { OperatorName } from "@/components/operator-name";
import { markOf, useApps } from "@/hooks/use-apps";
import type { AuditEvent } from "@/lib/api";
import { short, span, toDay } from "@/lib/format";
import { auditQuery, pageSize, usePages } from "@/lib/queries";

const route = getRouteApi("/audit");

// Audit lists what operators did, the newest first: who, to what and why, each
// opening of reported messages included.
export function Audit() {
  const { t } = useTranslation();
  const action = useAction();
  const hosted = !!useHost();
  const apps = useApps();
  const search = route.useSearch();
  const { set, put, clear, active, key } = useFilters(search);
  const { app, operator, report, group, from, to } = search;
  // lark looks for a report or for a group, never for both.
  const resource = report ? { resourceType: "report", resourceId: report } : group ? { resourceType: "group", resourceId: group } : {};
  const list = usePages(auditQuery({ appId: app, actorId: operator, action: search.action, ...resource, ...span(from, to) }));
  const col = columns<AuditEvent>();
  const cols = col.columns([
    col.display({
      id: "action",
      header: t("audit.action"),
      cell: ({ row: { original: e } }) => (
        <span className="flex items-center gap-3">
          <ActionTile event={e} />
          <span className="flex min-w-0 flex-col gap-0.5 leading-snug">
            <span className="font-medium">{action(e.action)}</span>
            <Resource event={e} />
          </span>
        </span>
      ),
    }),
    col.display({ id: "what", header: t("audit.what"), meta: { className: "sm:max-w-72", wide: true }, cell: ({ row }) => <Did event={row.original} /> }),
    col.display({ id: "reason", header: t("common.reason"), meta: { className: "sm:max-w-72", wide: true }, cell: ({ row }) => (row.original.reason ? <span className="text-pretty [overflow-wrap:anywhere]">{row.original.reason}</span> : <span className="text-muted-foreground">—</span>) }),
    ...(app || apps.length < 2 ? [] : [col.display({ id: "app", header: t("audit.app"), cell: ({ row }) => <AppName id={row.original.appId} /> })]),
    col.display({
      id: "operator",
      header: t("audit.operator"),
      cell: ({ row: { original: e } }) => (
        <Hint content={e.clientIp && t("audit.from", { ip: e.clientIp })}>
          <OperatorName id={e.actorId} />
        </Hint>
      ),
    }),
    col.display({ id: "time", header: t("common.time"), cell: ({ row }) => <When value={row.original.time} /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.audit")} description={t("audit.description")} />
      <Card className="gap-0 py-0">
        <Filters active={active} onClear={clear}>
          <PickFilter label={t("audit.action")} value={search.action} items={actions.map((value) => ({ value, label: action(value) }))} onChange={set("action")} />
          {!hosted && apps.length > 1 && <PickFilter label={t("audit.app")} value={app} items={apps.map((a) => ({ value: a.appId, label: a.name }))} onChange={set("app")} />}
          <TextFilter label={t("audit.operatorId")} value={operator} onChange={set("operator")} />
          <TextFilter label={t("audit.reportId")} value={report} onChange={(v) => put({ report: v, group: undefined })} />
          <TextFilter label={t("audit.groupId")} value={group} onChange={(v) => put({ group: v, report: undefined })} />
          <RangeFilter label={t("filters.dates")} from={from} to={to} max={toDay(new Date())} onChange={(from, to) => put({ from, to })} />
        </Filters>
        <DataTable error={list.error} key={key} columns={cols} rowId={(e) => e.id} loading={list.loading} empty={active ? t("common.noMatches") : t("audit.empty")} pageSize={pageSize} cursor={list.cursor} />
      </Card>
    </>
  );
}

function AppName({ id }: { id: string }) {
  const app = useApps().find((a) => a.appId === id) ?? { appId: id, name: id };
  return (
    <span className="flex max-w-40 items-center gap-1.5">
      <AppMark {...markOf(app)} size="xs" beside />
      <span className="truncate">{app.name}</span>
    </span>
  );
}

const link = "w-fit rounded-sm font-mono text-xs font-normal text-link outline-ring hover:underline focus-visible:outline-2";

// Resource leads to what was changed. A group that was disbanded has no page
// any more.
function Resource({ event: e }: { event: AuditEvent }) {
  const { t } = useTranslation();
  const id = e.resourceId;
  if (e.resourceType === "report") return <Link to="/apps/$app/reports/$report" params={{ app: e.appId, report: id }} title={id} className={link}>{t("audit.report", { id: short(id) })}</Link>;
  if (e.resourceType === "group" && e.action !== "group.disband") return <Link to="/apps/$app/groups/$group" params={{ app: e.appId, group: id }} title={id} className={link}>{t("audit.group", { id: short(id) })}</Link>;
  return <span title={id} className="font-mono text-xs text-muted-foreground">{e.resourceType === "group" ? t("audit.group", { id: short(id) }) : short(id)}</span>;
}
