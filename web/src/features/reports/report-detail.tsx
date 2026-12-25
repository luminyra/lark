import { DetailHeader } from "@luminyra/console/detail-header";
import { Copyable, Facts } from "@luminyra/console/facts";
import { moreLink, overviewColumns } from "@luminyra/console/overview";
import { List, ListItem, Section } from "@luminyra/console/section";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Fragment, useState } from "react";
import { useTranslation } from "react-i18next";

import { Detail } from "@/components/detail";
import { OperatorName } from "@/components/operator-name";
import { PersonCell, PersonName } from "@/components/person";
import { iconOf, isGroup, Outcome, Place } from "@/components/report-parts";
import { ReportPill } from "@/components/state";
import { Trail } from "@/components/trail";
import { useMayChange } from "@/context/session";
import { useKind } from "@/hooks/use-label";
import type { OpenedReport, Person, Report } from "@/lib/api";
import { atLeast, count, moment, relative } from "@/lib/format";
import { reportQuery, userQuery } from "@/lib/queries";
import type { Settlement } from "@/lib/schemas";

import { Messages } from "./messages";
import { SettleButtons } from "./settle";

const route = getRouteApi("/apps/$app/reports/$report");

export function ReportDetail() {
  const { app, report } = route.useParams();
  const kind = useKind();
  const q = useQuery(reportQuery(app, report));
  return (
    <Detail query={q} title={report}>
      {(r) => <Page key={r.reportId} report={r} title={kind(r.kind)} />}
    </Detail>
  );
}

// Page is one report: who reported whom, where and why, the messages once an
// admin opened them, and what was decided.
function Page({ report: r, title }: { report: Report; title: string }) {
  const { t } = useTranslation();
  const mayChange = useMayChange();
  const [opened, setOpened] = useState<OpenedReport | null>(null);
  const open = r.state === "REPORT_STATE_OPEN";
  const users = r.reportedUsers ?? [];
  // What was opened stays on the page: to read it again would be recorded again.
  const recalled = (seq?: string) => setOpened((was) => was && { ...was, messages: was.messages?.map((m) => (!seq || m.seq === seq ? { ...m, recalled: true } : m)) });
  return (
    <>
      <DetailHeader
        name={t("reports.title", { kind: title })}
        icon={iconOf(r.kind)}
        status={<ReportPill state={r.state} />}
        description={open ? t("reports.since", { time: relative(r.createTime) }) : undefined}
        actions={mayChange && <SettleButtons report={r} onSettled={(did: Settlement) => did.recall && recalled()} />}
        label={t("reports.facts")}
        facts={[
          [t("reports.reported"), users.length > 0 ? <People key="reported" app={r.appId} people={users.map((u) => u.user)} /> : t("users.deleted")],
          [t("reports.reporter"), <PersonName key="reporter" app={r.appId} person={r.reporter} />],
          [t("reports.place"), <Place key="place" report={r} whole />],
          [t("reports.time"), moment(r.createTime)],
          [t("reports.count"), count(r.seqs?.length ?? 0)],
          [t("reports.id"), <Copyable key="id" value={r.reportId} />],
        ]}
      />
      <div className={overviewColumns}>
        <div>
          <Messages report={r} opened={opened} onOpened={setOpened} onRecalled={recalled} />
          <Trail app={r.appId} type="report" id={r.reportId} />
        </div>
        <div>
          {!open && <Decision report={r} />}
          {users.length > 0 && <Known app={r.appId} people={users.map((u) => u.user)} />}
        </div>
      </div>
      {!isGroup(r) && open && mayChange && <p className="mt-3 px-1 text-xs text-muted-foreground">{t("reports.directHint")}</p>}
    </>
  );
}

function People({ app, people }: { app: string; people: Person[] }) {
  const { t } = useTranslation();
  return people.map((p, i) => (
    <Fragment key={p.userId}>
      {i > 0 && t("common.and")}
      <PersonName app={app} person={p} />
    </Fragment>
  ));
}

// Decision is how a report was settled, and until when the copy of its
// messages is kept.
function Decision({ report: r }: { report: Report }) {
  const { t } = useTranslation();
  const silenced = (r.reportedUsers ?? []).filter((u) => u.silenceUntil);
  return (
    <Section title={t("reports.decision")}>
      <Outcome report={r} />
      <p className="rounded-lg bg-muted px-3 py-2.5 text-sm text-pretty [overflow-wrap:anywhere] whitespace-pre-wrap">{r.settleReason}</p>
      <Facts
        align="end"
        items={[
          [t("reports.settledBy"), <OperatorName key="by" id={r.settledBy} />],
          [t("reports.settledAt"), moment(r.settleTime)],
          ...silenced.map((u): [React.ReactNode, React.ReactNode] => [t("reports.silencedUntil", { name: u.user.name || u.user.userId }), moment(u.silenceUntil)]),
          [t("reports.copy"), r.messagesAvailable && r.messagesExpireTime ? t("reports.keptUntil", { time: moment(r.messagesExpireTime) }) : t("reports.copyGone")],
        ]}
      />
    </Section>
  );
}

// few is of how many people the page tells how often they were reported.
const few = 3;

function Known({ app, people }: { app: string; people: Person[] }) {
  const { t } = useTranslation();
  return (
    <Section flush title={t("reports.known")} description={t("reports.knownHint")}>
      <List>
        {people.slice(0, few).map((p) => (
          <ListItem key={p.userId}>
            <PersonCell app={app} person={p} />
            <Times app={app} user={p.userId} />
          </ListItem>
        ))}
      </List>
    </Section>
  );
}

function Times({ app, user }: { app: string; user: string }) {
  const { t } = useTranslation();
  const { data } = useQuery(userQuery(app, user));
  if (!data) return null;
  return (
    <Link to="/apps/$app/reports" params={{ app }} search={{ state: "all", reported: user }} className={moreLink}>
      {t("reports.times", { count: data.reportsAgainst.value, number: atLeast(data.reportsAgainst) })}
    </Link>
  );
}
