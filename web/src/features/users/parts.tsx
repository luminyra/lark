import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { columns } from "@luminyra/console/lib/table";
import { moreLink } from "@luminyra/console/overview";
import { List, ListItem, Section } from "@luminyra/console/section";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { MicOff } from "lucide-react";
import { useTranslation } from "react-i18next";

import { GroupName } from "@/components/group-name";
import { Outcome, Place, ReportTitle } from "@/components/report-parts";
import { RoleName, Silenced } from "@/components/state";
import type { Report, User, UserGroup } from "@/lib/api";
import { atLeast, moment } from "@/lib/format";
import { latestReportsQuery } from "@/lib/queries";

// The parts of what lark knows of one user, on their page here and on that of
// a unified console.

export function useGroupColumns(app: string) {
  const { t } = useTranslation();
  const col = columns<UserGroup>();
  return col.columns([
    col.display({ id: "group", header: t("groups.group"), cell: ({ row: { original: { group: g } } }) => <GroupName app={app} id={g.conversationId} name={g.name} members={g.memberCount} /> }),
    col.display({ id: "role", header: t("members.role"), cell: ({ row }) => <RoleName role={row.original.role} /> }),
    col.display({ id: "silence", header: t("members.speaking"), cell: ({ row }) => <Silenced until={row.original.silenceUntil} /> }),
    col.display({ id: "joined", header: t("members.joined"), cell: ({ row }) => <When value={row.original.joinTime} /> }),
  ]);
}

// LatestReports are the newest of the reports against someone, or by them.
export function LatestReports({ app, user, by }: { app: string; user: string; by: "reported" | "reporter" }) {
  const { t } = useTranslation();
  const q = useQuery(latestReportsQuery(app, by === "reported" ? { reportedUserId: user } : { reporterId: user }));
  const col = columns<Report>();
  const cols = col.columns([
    col.display({ id: "kind", header: t("reports.report"), cell: ({ row }) => <ReportTitle report={row.original} /> }),
    col.display({ id: "place", header: t("reports.place"), cell: ({ row }) => <Place report={row.original} /> }),
    col.display({ id: "outcome", header: t("reports.outcome"), cell: ({ row }) => <Outcome report={row.original} /> }),
    col.display({ id: "time", header: t("reports.time"), cell: ({ row }) => <When value={row.original.createTime} /> }),
  ]);
  return (
    <Section flush title={t(`users.${by}`)} action={!!q.data?.length && <Link to="/apps/$app/reports" params={{ app }} search={{ state: "all", [by]: user }} className={moreLink}>{t("users.all")}</Link>}>
      <DataTable columns={cols} rowId={(r) => r.reportId} data={q.data} loading={q.isPending} error={q.error} empty={t(`users.no_${by}`)} />
    </Section>
  );
}

// Against is how often someone was reported, and how much of it waits.
export function Against({ user: u }: { user: User }) {
  const { t } = useTranslation();
  return u.openReportsAgainst.value ? t("users.ofWhichOpen", { number: atLeast(u.reportsAgainst), open: atLeast(u.openReportsAgainst) }) : atLeast(u.reportsAgainst);
}

// Silences are the groups in which someone may not speak now.
export function Silences({ app, user: u, error }: { app: string; user?: User; error?: Error | null }) {
  const { t } = useTranslation();
  const list = u?.silences ?? [];
  return (
    <Section flush title={t("users.silences")}>
      {error ? (
        <ErrorAlert error={error} className="m-4 w-auto sm:m-5" />
      ) : (
        <List loading={!u} empty={!list.length && t("users.noSilences")}>
          {list.map((s) => (
            <ListItem key={s.conversationId}>
              <span className="flex min-w-0 items-center gap-2.5">
                <MicOff className="size-4 shrink-0 text-warning" aria-hidden="true" />
                <span className="flex min-w-0 flex-col leading-snug">
                  <Link to="/apps/$app/groups/$group" params={{ app, group: s.conversationId }} className="truncate rounded-sm font-medium outline-ring hover:text-brand-ink focus-visible:outline-2">{s.groupName}</Link>
                  <span className="text-xs text-muted-foreground">{t("silence.until", { time: moment(s.until) })}</span>
                </span>
              </span>
            </ListItem>
          ))}
        </List>
      )}
    </Section>
  );
}
