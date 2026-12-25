import { AppMark } from "@luminyra/console/app-mark";
import { HomeBody, Unserved, useHost } from "@luminyra/console/embed";
import { moreLink, Todo } from "@luminyra/console/overview";
import { useQueries, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Flag } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { WaitingReport } from "@/components/report-parts";
import { markOf, useApps } from "@/hooks/use-apps";
import type { App, Overview } from "@/lib/api";
import { atLeast, count } from "@/lib/format";
import { overviewQuery, queueQuery } from "@/lib/queries";
import { add, today } from "@/lib/totals";

// How many apps are asked about at once, and how many reports a card names.
const most = 10;
const named = 3;

// Home is lark on the first page of a unified console: the reports that wait,
// for the picked app those that wait longest, and for all apps where they are.
export function Home() {
  const apps = useApps();
  const picked = useHost()?.app;
  if (!picked) return <Every apps={apps} />;
  return apps.some((a) => a.appId === picked) ? <One app={picked} /> : <Unserved />;
}

function One({ app }: { app: string }) {
  const { data: o, error } = useQuery(overviewQuery(app));
  const queue = useQuery(queueQuery(app));
  const failed = error ?? queue.error;
  const reports = queue.data?.slice(0, named) ?? [];
  return (
    <Body overviews={o ? [o] : []} loading={!o || !queue.data} error={o && queue.data ? null : failed} count={reports.length}>
      {reports.map((r) => <WaitingReport key={r.reportId} report={r} />)}
    </Body>
  );
}

// Every asks for each app by itself: lark has no numbers of all of them.
function Every({ apps }: { apps: App[] }) {
  const { t } = useTranslation();
  const asked = apps.slice(0, most);
  const answers = useQueries({ queries: asked.map((a) => overviewQuery(a.appId)) });
  const known = answers.flatMap((q, i) => (q.data ? [{ app: asked[i], overview: q.data }] : []));
  const waiting = known.filter((k) => k.overview.openReports.value > 0).sort((a, b) => b.overview.openReports.value - a.overview.openReports.value);
  const failed = answers.filter((q) => q.error && !q.data).length;
  return (
    <>
      {apps.length > most && <Line>{t("embedded.first", { count: most, all: count(apps.length) })}</Line>}
      {failed > 0 && known.length > 0 && <Line warn>{t("embedded.silent", { count: failed })}</Line>}
      <Body overviews={known.map((k) => k.overview)} loading={answers.some((q) => q.isPending)} error={known.length ? null : (answers.find((q) => q.error)?.error ?? null)} count={waiting.length}>
        {waiting.map(({ app, overview: o }) => (
          <Todo key={app.appId} icon={<Flag />} title={t("overview.reportsTodo", { count: o.openReports.value, number: atLeast(o.openReports) })} action={<Link to="/apps/$app/reports" params={{ app: app.appId }} className={moreLink} aria-label={t("embedded.seeOf", { name: app.name })}>{t("embedded.see")}</Link>}>
            <span className="inline-flex max-w-full items-center gap-1.5 align-middle">
              <AppMark {...markOf(app)} size="xs" beside />
              <span className="truncate">{app.name}</span>
            </span>
          </Todo>
        ))}
      </Body>
    </>
  );
}

const Line = ({ warn, children }: { warn?: boolean; children: ReactNode }) => <p className={`border-b px-4 py-2 text-xs text-pretty sm:px-5 ${warn ? "bg-warning/10" : "text-muted-foreground"}`}>{children}</p>;

function Body({ overviews, loading, error, count: waiting, children }: { overviews: Overview[]; loading: boolean; error: Error | null; count: number; children: ReactNode }) {
  const { t } = useTranslation();
  const open = add(overviews.map((o) => o.openReports));
  const messages = today(overviews);
  return (
    <HomeBody
      loading={loading}
      error={error}
      figures={[
        { label: t("overview.open"), value: atLeast(open), tone: open.value > 0 ? "warn" : undefined },
        { label: t("overview.groups"), value: atLeast(add(overviews.map((o) => o.groups))) },
        { label: t("overview.today"), value: messages === undefined ? "—" : count(messages) },
      ]}
      count={waiting}
      done={t("overview.done")}
    >
      {children}
    </HomeBody>
  );
}
