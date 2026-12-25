import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@luminyra/console/ui/dropdown-menu";
import { When } from "@luminyra/console/when";
import { Crown, DoorOpen, Ellipsis, Mic, MicOff, ScrollText, UserMinus, UserPlus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ReasonDialog, SilenceDialog } from "@/components/acts";
import { nameOf, PersonCell } from "@/components/person";
import { RoleName, Silenced } from "@/components/state";
import { useMayChange } from "@/context/session";
import { useDialog } from "@/hooks/use-dialog";
import { api, type Group, type GroupMember, memberPath } from "@/lib/api";
import { membersQuery, pageSize, usePages } from "@/lib/queries";

type Act = { act: "silence" | "speak" | "remove"; member: GroupMember };

// Members lists who is in a group, in the order they joined, and has what an
// admin can do about each.
export function Members({ group: g }: { group: Group }) {
  const { t } = useTranslation();
  const mayChange = useMayChange();
  const dialog = useDialog<Act>();
  const list = usePages(membersQuery(g.appId, g.conversationId));
  const col = columns<GroupMember>();
  const cols = col.columns([
    col.display({ id: "member", header: t("members.member"), cell: ({ row }) => <PersonCell app={g.appId} person={row.original.user} full /> }),
    col.display({ id: "role", header: t("members.role"), cell: ({ row }) => <RoleName role={row.original.role} /> }),
    col.display({ id: "silence", header: t("members.speaking"), cell: ({ row }) => <Silenced until={row.original.silenceUntil} /> }),
    col.display({ id: "joined", header: t("members.joined"), cell: ({ row }) => <When value={row.original.joinTime} /> }),
    ...(mayChange ? [col.display({ id: "actions", cell: ({ row }) => <Menu member={row.original} last={g.memberCount <= 1} onPick={(act) => dialog.show({ act, member: row.original })} /> })] : []),
  ]);
  return (
    <Section flush title={t("groups.members")} description={t("members.description")}>
      <DataTable columns={cols} rowId={(m) => m.user.userId} loading={list.loading} error={list.error} pageSize={pageSize} cursor={list.cursor} />
      {dialog.what && <ActDialog key={dialog.key} group={g} {...dialog.what} open={dialog.open} onOpenChange={dialog.onOpenChange} />}
    </Section>
  );
}

function Menu({ member: m, last, onPick }: { member: GroupMember; last: boolean; onPick: (act: Act["act"]) => void }) {
  const { t } = useTranslation();
  return (
    <DropdownMenu>
      <DropdownMenuTrigger render={<Button size="icon-sm" variant="ghost" aria-label={t("common.actionsFor", { name: nameOf(m.user) })} />}>
        <Ellipsis />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-auto min-w-44">
        <DropdownMenuItem onClick={() => onPick("silence")}><MicOff />{t(m.silenceUntil ? "members.silence.again" : "members.silence.open")}</DropdownMenuItem>
        {m.silenceUntil && <DropdownMenuItem onClick={() => onPick("speak")}><Mic />{t("members.speak.open")}</DropdownMenuItem>}
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" disabled={last} onClick={() => onPick("remove")}><UserMinus />{t(last ? "members.remove.last" : "members.remove.open")}</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function ActDialog({ group: g, member: m, act, open, onOpenChange }: Act & { group: Group; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  const name = nameOf(m.user);
  const at = (rest: string) => memberPath(g.appId, g.conversationId, m.user.userId, rest);
  const common = { open, onOpenChange, title: t(`members.${act}.title`, { name }), confirm: t(`members.${act}.confirm`), done: t(`members.${act}.done`, { name }) };
  if (act === "silence") {
    return <SilenceDialog {...common} effects={[{ icon: MicOff, text: t("members.silence.effect", { group: g.name }) }, { icon: ScrollText, text: t("members.silence.told") }]} onSubmit={(v) => api.post(at(":silence"), v)} />;
  }
  if (act === "speak") {
    return <ReasonDialog {...common} effects={[{ icon: Mic, text: t("members.speak.effect", { group: g.name }) }]} onSubmit={(reason) => api.post(at(":silence"), { clear: true, reason })} />;
  }
  return (
    <ReasonDialog
      {...common}
      effects={[
        { icon: DoorOpen, bad: true, text: t("members.remove.effect", { group: g.name }) },
        ...(m.role === "ROLE_OWNER" ? [{ icon: Crown, bad: true, text: t("members.remove.owner") }] : []),
        { icon: UserPlus, text: t("members.remove.back") },
      ]}
      destructive
      onSubmit={(reason) => api.post(at(":remove"), { reason })}
    />
  );
}
