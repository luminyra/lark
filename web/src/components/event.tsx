import { EntityIcon } from "@luminyra/console/entity-icon";
import { ArchiveX, Eye, Filter, FolderX, Gavel, History, KeyRound, type LucideIcon, Mic, MicOff, Plus, Send, SlidersHorizontal, Trash2, Undo2, UserMinus } from "lucide-react";
import { Fragment, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { PersonName } from "@/components/person";
import { useKind, useLabel } from "@/hooks/use-label";
import type { AuditEvent } from "@/lib/api";
import { moment } from "@/lib/format";
import { labelOf } from "@/lib/push-form";

// What operators do to groups, members and reports, and then to the settings
// of apps, by lark's names for it.
export const actions = ["report.open", "report.settle", "message.recall", "member.silence", "member.unsilence", "member.remove", "group.silence", "group.unsilence", "group.disband", "app.create", "app.update", "app.ward_key", "app.delete", "key.create", "key.revoke", "push.save", "push.delete", "filter.save"];

const marks: Record<string, LucideIcon> = {
  "report.open": Eye, "report.settle": Gavel, "message.recall": Undo2, "member.silence": MicOff, "member.unsilence": Mic, "member.remove": UserMinus, "group.silence": MicOff, "group.unsilence": Mic, "group.disband": FolderX,
  "app.create": Plus, "app.update": SlidersHorizontal, "app.ward_key": KeyRound, "app.delete": Trash2, "key.create": KeyRound, "key.revoke": KeyRound, "push.save": Send, "push.delete": Send, "filter.save": Filter,
};

export function ActionTile({ event: e }: { event: AuditEvent }) {
  const Icon = e.attributes?.outcome === "dismissed" ? ArchiveX : (marks[e.action] ?? History);
  return <EntityIcon kind="flag" mark={<Icon />} />;
}

export function useAction(): (action: string) => string {
  const label = useLabel();
  return (action) => {
    const word = label("audit.actions", action.replace(".", "_"));
    return word === action.replace(".", "_") ? action : word;
  };
}

// useDid says in words what an event holds besides its action: whom it was
// done to, until when, and what came of a report. What the console does not
// know, as from a newer lark, shows as it is.
export function useDid(): (e: AuditEvent) => ReactNode[] {
  const { t, i18n } = useTranslation();
  const kind = useKind();
  const label = useLabel();
  // A setting of push goes with its service, as in apns.topic.
  const field = (name: string) => {
    const [service, setting] = labelOf(name) ?? [];
    return service ? `${t(`settings.push.services.${name.slice(0, name.indexOf("."))}` as "settings.push.services.apns")}: ${label(`settings.push.names.${service}`, setting)}` : label("audit.fields", name);
  };
  return (e) => {
    const { user, until, name, owner: _, members, conversation: __, seq: ___, messages, kind: of, recalled, silenced, outcome, fields, enabled, mode, set, ...rest } = e.attributes ?? {};
    const people = (ids: string[]) => ids.map((id, i) => <Fragment key={id}>{i > 0 && t("common.and")}<PersonName app={e.appId} person={{ userId: id }} className="max-w-40" /></Fragment>);
    const parts: ReactNode[] = [];
    if (outcome) parts.push(label("reports.states", outcome));
    if (of) parts.push(kind(of));
    if (name) parts.push(name);
    if (members) parts.push(t("groups.memberCount", { count: Number(members) }));
    if (user) parts.push(people([user]));
    if (messages) parts.push(t("reports.messages", { count: Number(messages) }));
    if (Number(recalled) > 0) parts.push(t("reports.recalled", { count: Number(recalled) }));
    if (silenced) parts.push(<>{t("audit.silenced")} {people(silenced.split(" "))}</>);
    if (until) parts.push(<span className="whitespace-nowrap">{t("audit.until", { time: moment(until) })}</span>);
    if (fields) parts.push(new Intl.ListFormat(i18n.language).format(fields.split(", ").map(field)));
    if (enabled) parts.push(t(enabled === "true" ? "audit.on" : "audit.off"));
    if (set) parts.push(t(set === "true" ? "audit.set" : "audit.removed"));
    if (mode) parts.push(label("audit.modes", mode));
    for (const [k, v] of Object.entries(rest)) if (v) parts.push(`${k}: ${v}`);
    return parts;
  };
}

// Did is what useDid says, on a line.
export function Did({ event }: { event: AuditEvent }) {
  const parts = useDid()(event);
  if (!parts.length) return <span className="text-muted-foreground">—</span>;
  return (
    <span className="[overflow-wrap:anywhere]">
      {parts.map((p, i) => (
        <Fragment key={i}>
          {i > 0 && <span className="text-muted-foreground"> · </span>}
          {p}
        </Fragment>
      ))}
    </span>
  );
}
