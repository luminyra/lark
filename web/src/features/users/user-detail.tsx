import { DataTable } from "@luminyra/console/data-table/data-table";
import { DetailHeader } from "@luminyra/console/detail-header";
import { Copyable } from "@luminyra/console/facts";
import { MemberAvatar } from "@luminyra/console/member-avatar";
import { overviewColumns } from "@luminyra/console/overview";
import { Section } from "@luminyra/console/section";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { Detail } from "@/components/detail";
import { nameOf } from "@/components/person";
import type { User } from "@/lib/api";
import { atLeast } from "@/lib/format";
import { pageSize, userGroupsQuery, usePages, userQuery } from "@/lib/queries";

import { Against, LatestReports, Silences, useGroupColumns } from "./parts";

const route = getRouteApi("/apps/$app/users/$user");

export function UserDetail() {
  const { app, user } = route.useParams();
  const q = useQuery(userQuery(app, user));
  return (
    <Detail query={q} title={user}>
      {(u) => <Page key={u.user.userId} app={app} user={u} />}
    </Detail>
  );
}

// Page is what lark knows of one user of an app. Of their direct
// conversations it tells the number, never with whom.
function Page({ app, user: u }: { app: string; user: User }) {
  const { t } = useTranslation();
  const id = u.user.userId;
  const groups = usePages(userGroupsQuery(app, id));
  const cols = useGroupColumns(app);
  return (
    <>
      <DetailHeader
        name={u.user.name || id}
        nameClassName={u.user.name ? undefined : "font-mono break-all"}
        avatar={<span aria-hidden="true"><MemberAvatar name={nameOf(u.user)} className="size-12" /></span>}
        description={u.user.name ? undefined : t("users.unnamed")}
        label={t("users.facts")}
        facts={[
          [t("users.reported"), <Against key="against" user={u} />],
          [t("users.reporter"), atLeast(u.reportsMade)],
          [t("users.groups"), atLeast(u.groups)],
          [t("users.direct"), atLeast(u.directConversations)],
          [t("users.id"), <Copyable key="id" value={id} />],
        ]}
        note={t("users.directHint")}
      />
      <div className={overviewColumns}>
        <div>
          <LatestReports app={app} user={id} by="reported" />
          <Section flush title={t("users.groups")}>
            <DataTable columns={cols} rowId={(g) => g.group.conversationId} loading={groups.loading} error={groups.error} empty={t("users.noGroups")} pageSize={pageSize} cursor={groups.cursor} />
          </Section>
          <LatestReports app={app} user={id} by="reporter" />
        </div>
        <div>
          <Silences app={app} user={u} />
        </div>
      </div>
    </>
  );
}
