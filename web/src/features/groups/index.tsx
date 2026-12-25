import { DataTable } from "@luminyra/console/data-table/data-table";
import { Filters, PickFilter, TextFilter } from "@luminyra/console/filters";
import { columns } from "@luminyra/console/lib/table";
import { useFilters } from "@luminyra/console/lib/use-filters";
import { PageHeader } from "@luminyra/console/page-header";
import { Card } from "@luminyra/console/ui/card";
import { When } from "@luminyra/console/when";
import { getRouteApi } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { GroupName } from "@/components/group-name";
import { Privacy } from "@/components/notes";
import { PersonCell } from "@/components/person";
import { GroupPill } from "@/components/state";
import type { Group } from "@/lib/api";
import { count, int } from "@/lib/format";
import { groupsQuery, pageSize, usePages } from "@/lib/queries";

const route = getRouteApi("/apps/$app/groups");

const states = { open: "GROUP_STATE_OPEN", silenced: "GROUP_STATE_SILENCED" } as const;

// Groups lists an app's groups, the newest first.
export function Groups() {
  const { t } = useTranslation();
  const { app } = route.useParams();
  const search = route.useSearch();
  const { set, clear, active, key } = useFilters(search);
  const list = usePages(groupsQuery(app, { namePrefix: search.name, ownerId: search.owner, memberId: search.member, state: states[search.state as keyof typeof states] }));
  const col = columns<Group>();
  const cols = col.columns([
    col.display({ id: "name", header: t("groups.group"), cell: ({ row: { original: g } }) => <GroupName app={app} id={g.conversationId} name={g.name} /> }),
    col.display({ id: "state", header: t("groups.state"), meta: { aside: true }, cell: ({ row }) => <GroupPill state={row.original.state} /> }),
    col.display({ id: "owner", header: t("groups.owner"), cell: ({ row }) => <PersonCell app={app} person={row.original.owner} /> }),
    col.display({ id: "members", header: t("groups.members"), meta: { align: "right" }, cell: ({ row }) => count(row.original.memberCount) }),
    col.display({ id: "messages", header: t("groups.messages"), meta: { align: "right" }, cell: ({ row }) => count(int(row.original.messageCount)) }),
    col.display({ id: "active", header: t("groups.active"), cell: ({ row }) => <When value={row.original.updateTime} ago /> }),
    col.display({ id: "created", header: t("groups.created"), cell: ({ row }) => <When value={row.original.createTime} /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.groups")} description={t("groups.description")} />
      <Card className="gap-0 py-0">
        <Filters active={active} onClear={clear} search={<TextFilter search label={t("groups.search")} value={search.name} onChange={set("name")} />}>
          <PickFilter label={t("groups.state")} value={search.state} items={(["open", "silenced"] as const).map((value) => ({ value, label: t(`groups.states.${value}`) }))} onChange={set("state")} />
          <TextFilter label={t("groups.ownerId")} value={search.owner} onChange={set("owner")} className="sm:[&_input]:w-44" />
          <TextFilter label={t("groups.memberId")} value={search.member} onChange={set("member")} className="sm:[&_input]:w-44" />
        </Filters>
        <DataTable error={list.error} key={key} columns={cols} rowId={(g) => g.conversationId} loading={list.loading} empty={active ? t("common.noMatches") : t("groups.empty")} pageSize={pageSize} cursor={list.cursor} />
      </Card>
      <Privacy className="mt-3 px-1" />
    </>
  );
}
