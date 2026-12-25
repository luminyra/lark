import { DataTable } from "@luminyra/console/data-table/data-table";
import { Filters, PickFilter, TextFilter } from "@luminyra/console/filters";
import { columns } from "@luminyra/console/lib/table";
import { useFilters } from "@luminyra/console/lib/use-filters";
import { PageHeader } from "@luminyra/console/page-header";
import { Segmented } from "@luminyra/console/segmented";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { X } from "lucide-react";
import { useTranslation } from "react-i18next";

import { NoReports, Privacy } from "@/components/notes";
import { PersonCell } from "@/components/person";
import { Outcome, Place, ReportTime, ReportTitle } from "@/components/report-parts";
import { useApp } from "@/hooks/use-apps";
import { useKind } from "@/hooks/use-label";
import type { Report } from "@/lib/api";
import { groupQuery, oldest, pageSize, reportsQuery, usePages } from "@/lib/queries";

const route = getRouteApi("/apps/$app/reports");

const states = { open: "REPORT_STATE_OPEN", upheld: "REPORT_STATE_UPHELD", dismissed: "REPORT_STATE_DISMISSED", all: undefined } as const;

// Reports is the queue of reports that wait, those that wait longest first,
// and the settled ones, the newest first.
export function Reports() {
  const { t } = useTranslation();
  const kind = useKind();
  const { app: id } = route.useParams();
  const app = useApp(id);
  const search = route.useSearch();
  const { set, put, key } = useFilters(search);
  const { kind: only, reported, reporter, group } = search;
  const state: keyof typeof states = search.state ?? "open";
  const filtered = !!(only || reported || reporter || group);
  const list = usePages(reportsQuery(id, { state: states[state], order: state === "open" ? oldest : undefined, kind: only, reportedUserId: reported, reporterId: reporter, conversationId: group }));
  const col = columns<Report>();
  const cols = col.columns([
    col.display({ id: "kind", header: t("reports.report"), cell: ({ row }) => <ReportTitle report={row.original} /> }),
    col.display({ id: "reported", header: t("reports.reported"), cell: ({ row: { original: r } }) => <Accused report={r} /> }),
    col.display({ id: "place", header: t("reports.place"), cell: ({ row }) => <Place report={row.original} /> }),
    col.display({ id: "reporter", header: t("reports.reporter"), cell: ({ row: { original: r } }) => <PersonCell app={r.appId} person={r.reporter} /> }),
    ...(state === "open" ? [] : [col.display({ id: "outcome", header: t("reports.outcome"), cell: ({ row }) => <Outcome report={row.original} /> })]),
    col.display({ id: "time", header: t("reports.time"), cell: ({ row }) => <ReportTime report={row.original} /> }),
    ...(state === "open" || state === "all" ? [] : [col.display({ id: "settled", header: t("reports.settledAt"), cell: ({ row }) => <When value={row.original.settleTime ?? undefined} /> })]),
  ]);
  // A kind that the app no longer has is still one to look for.
  const kinds = [...new Set([...(app.reportKinds ?? []), ...(only ? [only] : [])])];
  return (
    <>
      <PageHeader title={t("nav.pages.reports")} description={t(state === "open" ? "reports.queue" : "reports.description")} />
      {!app.reports && <NoReports />}
      <Card className="gap-0 py-0">
        <Filters
          quick={<Segmented size="sm" className="max-sm:w-full max-sm:[&>button]:flex-1" label={t("reports.state")} value={state} onChange={(v) => set("state")(v === "open" ? undefined : v)} items={(["open", "upheld", "dismissed", "all"] as const).map((value) => ({ value, label: t(`reports.states.${value}`) }))} />}
          active={filtered}
          onClear={() => put({ kind: undefined, reported: undefined, reporter: undefined, group: undefined })}
        >
          <PickFilter label={t("reports.kind")} value={only} items={kinds.map((value) => ({ value, label: kind(value) }))} onChange={set("kind")} />
          <TextFilter label={t("reports.reportedId")} value={reported} onChange={set("reported")} className="sm:[&_input]:w-44" />
          <TextFilter label={t("reports.reporterId")} value={reporter} onChange={set("reporter")} className="sm:[&_input]:w-44" />
        </Filters>
        {group && <OnlyGroup app={id} group={group} onClear={() => set("group")(undefined)} />}
        <DataTable error={list.error} key={key} columns={cols} rowId={(r) => r.reportId} loading={list.loading} empty={filtered ? t("common.noMatches") : t(state === "open" ? "overview.done" : "reports.empty")} pageSize={pageSize} cursor={list.cursor} />
      </Card>
      <Privacy className="mt-3 px-1" />
    </>
  );
}

// Accused is whom a report is against: the first, and how many more.
function Accused({ report: r }: { report: Report }) {
  const { t } = useTranslation();
  const [first, ...rest] = r.reportedUsers ?? [];
  return (
    <span className="flex min-w-0 items-center gap-2">
      <PersonCell app={r.appId} person={first?.user} />
      {rest.length > 0 && <span className="shrink-0 text-xs text-muted-foreground">{t("reports.more", { count: rest.length })}</span>}
    </span>
  );
}

// OnlyGroup says that the list is of one group's reports, which a link leads
// to and no filter offers.
function OnlyGroup({ app, group, onClear }: { app: string; group: string; onClear: () => void }) {
  const { t } = useTranslation();
  const { data } = useQuery(groupQuery(app, group));
  return (
    <p className="flex items-center justify-between gap-3 border-b px-4 py-1.5 text-sm text-muted-foreground sm:px-5">
      <span className="min-w-0 truncate">{t("reports.onlyGroup", { name: data?.group.name || group })}</span>
      <Button size="icon-sm" variant="quiet" aria-label={t("filters.clear")} onClick={onClear}><X /></Button>
    </p>
  );
}
