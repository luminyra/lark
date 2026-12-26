import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { moreLink, overviewColumns, Picture, Todos } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { Figure, Figures, Section } from "@luminyra/console/section";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { CalendarDays, Flag, MessagesSquare, Users } from "lucide-react";
import { lazy, Suspense } from "react";
import { useTranslation } from "react-i18next";

import { NoReports } from "@/components/notes";
import { WaitingReport } from "@/components/report-parts";
import { AddApp } from "@/features/app-settings/add-app";
import { useApp } from "@/hooks/use-apps";
import type { Overview } from "@/lib/api";
import { atLeast, count, int, moment } from "@/lib/format";
import { overviewQuery, queueQuery } from "@/lib/queries";

const Daily = lazy(() => import("./daily").then((m) => ({ default: m.Daily })));

const route = getRouteApi("/apps/$app");

// OverviewPage answers what waits for somebody, those that wait longest first,
// and then how much goes on in the app.
export function OverviewPage() {
  const { t } = useTranslation();
  const { app: id } = route.useParams();
  const app = useApp(id);
  const { data: o, error } = useQuery(overviewQuery(id));
  const queue = useQuery(queueQuery(id));
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} description={t("overview.description")} actions={<AddApp />} />
      <NoReports app={app} />
      <ErrorAlert error={error} className="mb-5" />
      {(o || !error) && <Headline overview={o} />}
      <div className={overviewColumns}>
        <div>
          <Todos
            title={t("overview.waiting")}
            count={queue.data?.length ?? 0}
            done={t("overview.done")}
            loading={queue.isPending}
            error={queue.error}
            action={!!queue.data?.length && <Link to="/apps/$app/reports" params={{ app: id }} className={moreLink}>{t("overview.allReports", { count: o?.openReports.value ?? queue.data.length, number: o ? atLeast(o.openReports) : queue.data.length })}</Link>}
          >
            {queue.data?.map((r) => <WaitingReport key={r.reportId} report={r} />)}
          </Todos>
          {(o || !error) && (
            <Section title={t("overview.daily")} description={o && (o.messagesCountedUntil ? t("overview.countedUntil", { time: moment(o.messagesCountedUntil) }) : t("overview.counting"))}>
              <Suspense fallback={<Skeleton className="h-62" />}>{o ? <Daily days={o.messages} /> : <Skeleton className="h-62" />}</Suspense>
            </Section>
          )}
        </div>
        <div>
          <Section title={t("overview.sees")}>
            <div className="flex items-center gap-4">
              <Picture />
              <p className="text-sm text-pretty text-muted-foreground">{t("privacy")}</p>
            </div>
            <Facts align="end" items={[[t("overview.canReport"), app.reports ? t("overview.yes") : t("overview.no")]]} />
          </Section>
        </div>
      </div>
    </>
  );
}

// Headline is the app in four figures. While lark has not counted the messages
// from before the console was turned on, theirs would be too low, and is not
// told.
function Headline({ overview: o }: { overview?: Overview }) {
  const { t } = useTranslation();
  const values = o?.messagesCountedUntil ? o.messages.map((d) => int(d.count)) : [];
  const waiting = o?.openReports.value ?? 0;
  return (
    <Figures className="mb-5">
      <Figure icon={Flag} label={t("overview.open")} value={atLeast(o?.openReports)} tone={waiting ? "alert" : undefined} loading={!o} />
      <Figure icon={Users} label={t("overview.groups")} value={atLeast(o?.groups)} loading={!o} />
      <Figure icon={MessagesSquare} label={t("overview.today")} value={values.length ? count(values.at(-1)!) : "—"} sub={t("overview.utc")} loading={!o} />
      <Figure icon={CalendarDays} label={t("overview.month")} value={values.length ? count(values.reduce((a, b) => a + b, 0)) : "—"} sub={values.length > 0 && t("overview.perDay", { number: count(Math.round(values.reduce((a, b) => a + b, 0) / values.length)) })} loading={!o} />
    </Figures>
  );
}
