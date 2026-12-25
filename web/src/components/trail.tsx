import { ErrorAlert } from "@luminyra/console/error-alert";
import { moreLink } from "@luminyra/console/overview";
import { List, Section } from "@luminyra/console/section";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { ActionTile, Did, useAction } from "@/components/event";
import { OperatorName } from "@/components/operator-name";
import { trailQuery } from "@/lib/queries";

// Trail is what operators did to one report or group, the last first: who
// opened its messages too.
export function Trail({ app, type, id }: { app: string; type: "report" | "group"; id: string }) {
  const { t } = useTranslation();
  const action = useAction();
  const q = useQuery(trailQuery(app, type, id));
  const events = q.data ?? [];
  return (
    <Section flush title={t("audit.trail")} action={events.length > 0 && <Link to="/audit" search={type === "report" ? { app, report: id } : { app, group: id }} className={moreLink}>{t("nav.pages.audit")}</Link>}>
      {q.error ? (
        <ErrorAlert error={q.error} className="m-4 w-auto sm:m-5" />
      ) : (
        <List loading={q.isPending} empty={!events.length && t("audit.untouched")}>
          {events.map((e) => (
            <li key={e.id} className="flex items-start gap-3 px-4 py-3 text-sm sm:px-5">
              <ActionTile event={e} />
              <div className="min-w-0 flex-1 leading-snug">
                <p className="flex flex-wrap items-baseline justify-between gap-x-4">
                  <span>
                    <span className="font-medium">{action(e.action)}</span>
                    <span className="text-muted-foreground"> · </span>
                    <OperatorName id={e.actorId} />
                  </span>
                  <span className="text-xs"><When value={e.time} /></span>
                </p>
                <p className="mt-0.5 text-xs text-muted-foreground"><Did event={e} /></p>
                {e.reason && <p className="mt-1 text-pretty [overflow-wrap:anywhere]">{e.reason}</p>}
              </div>
            </li>
          ))}
        </List>
      )}
    </Section>
  );
}
