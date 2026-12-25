import { DataTable } from "@luminyra/console/data-table/data-table";
import type { Person as Of } from "@luminyra/console/embed";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { moreLink } from "@luminyra/console/overview";
import { List, Section } from "@luminyra/console/section";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { Against, LatestReports, Silences, useGroupColumns } from "@/features/users/parts";
import { atLeast } from "@/lib/format";
import { latestUserGroupsQuery, userQuery } from "@/lib/queries";

// Person is what lark knows of one user of one app, for the page about them in
// a unified console: reports, groups and silences, and only how many direct
// conversations they have.
export function Person({ app, user }: Of) {
  const { t } = useTranslation();
  const { me } = useSession();
  const served = me.apps.some((a) => a.appId === app);
  const q = useQuery({ ...userQuery(app, user), enabled: served });
  const groups = useQuery({ ...latestUserGroupsQuery(app, user), enabled: served });
  const cols = useGroupColumns(app);
  if (!served) return <p className="text-sm text-muted-foreground">{t("embed.unserved", { name: "lark" })}</p>;
  const u = q.data;
  const all = <Link to="/apps/$app/users/$user" params={{ app, user }} className={moreLink}>{t("users.all")}</Link>;
  return (
    <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-[minmax(0,1fr)_22rem]">
      <div className="flex min-w-0 flex-col gap-5">
        <LatestReports app={app} user={user} by="reported" />
        <LatestReports app={app} user={user} by="reporter" />
        <Section flush title={t("users.groups")} action={!!groups.data?.length && all}>
          <DataTable columns={cols} rowId={(g) => g.group.conversationId} data={groups.data} loading={groups.isPending} error={groups.error} empty={t("users.noGroups")} />
        </Section>
      </div>
      <div className="grid min-w-0 grid-cols-1 gap-5 md:max-xl:grid-cols-2">
        <Section flush={!u} title={t("users.inChat")} action={u && all}>
          {u ? (
            <Facts
              align="end"
              items={[
                [t("users.groups"), atLeast(u.groups)],
                [t("users.direct"), atLeast(u.directConversations)],
                [t("users.reported"), <Against key="against" user={u} />],
                [t("users.reporter"), atLeast(u.reportsMade)],
              ]}
            />
          ) : q.error ? (
            <ErrorAlert error={q.error} className="m-4 w-auto" />
          ) : (
            <List loading />
          )}
        </Section>
        {!q.error && <Silences app={app} user={u} />}
      </div>
    </div>
  );
}
