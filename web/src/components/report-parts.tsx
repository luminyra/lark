import { TitleCell } from "@luminyra/console/cells";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { moreLink, Todo } from "@luminyra/console/overview";
import { When } from "@luminyra/console/when";
import { Link } from "@tanstack/react-router";
import { Angry, Ban, Flag, Gavel, type LucideIcon, Megaphone, MessageCircle, ShieldAlert, Swords, Users } from "lucide-react";
import { cn } from "cn";
import { useTranslation } from "react-i18next";

import { nameOf } from "@/components/person";
import { ReportPill } from "@/components/state";
import { useKind } from "@/hooks/use-label";
import type { Report } from "@/lib/api";
import { relative } from "@/lib/format";

const kinds: Record<string, LucideIcon> = { spam: Megaphone, harassment: Angry, hate: Ban, violence: Swords, sexual: ShieldAlert, illegal: Gavel };

export const iconOf = (kind: string) => (Object.hasOwn(kinds, kind) ? kinds[kind] : Flag);

export const isGroup = (r: Report) => r.conversationType === "CONVERSATION_TYPE_GROUP";

// usePlace says in words where the reported messages are. Of a direct
// conversation it says no more than that it is one.
export function usePlace(): (r: Report) => string {
  const { t } = useTranslation();
  return (r) => (isGroup(r) ? r.groupName || r.conversationId : t("reports.direct"));
}

// ReportTitle is a report in a table: its kind and how many messages it is of,
// leading to its page.
export function ReportTitle({ report: r }: { report: Report }) {
  const { t } = useTranslation();
  const kind = useKind();
  const Icon = iconOf(r.kind);
  return (
    <Link to="/apps/$app/reports/$report" params={{ app: r.appId, report: r.reportId }} className="group block max-w-64 rounded-sm outline-ring focus-visible:outline-2">
      <TitleCell mark={<EntityIcon kind="flag" mark={<Icon />} className="size-8" />} title={<span className="group-hover:text-brand-ink">{kind(r.kind)}</span>} sub={t("reports.messages", { count: r.seqs?.length ?? 0 })} />
    </Link>
  );
}

// Place is where the reported messages are, leading to the group; whole where
// there is room for a long name.
export function Place({ report: r, whole }: { report: Report; whole?: boolean }) {
  const place = usePlace()(r);
  const Icon = isGroup(r) ? Users : MessageCircle;
  const inner = (
    <>
      <Icon className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span className="truncate">{place}</span>
    </>
  );
  if (!isGroup(r)) return <span className="inline-flex max-w-full items-center gap-1.5 text-muted-foreground">{inner}</span>;
  return (
    <Link to="/apps/$app/groups/$group" params={{ app: r.appId, group: r.conversationId }} title={place} className={cn("inline-flex items-center gap-1.5 rounded-sm outline-ring hover:text-brand-ink focus-visible:outline-2", whole ? "max-w-full" : "max-w-56")}>
      {inner}
    </Link>
  );
}

// useAccused names those a report is against: the first, and how many more.
export function useAccused(): (r: Report) => string {
  const { t } = useTranslation();
  return (r) => {
    const [first, ...rest] = r.reportedUsers ?? [];
    if (!first) return t("users.deleted");
    return rest.length ? t("reports.andMore", { name: nameOf(first.user), count: rest.length }) : nameOf(first.user);
  };
}

// Outcome is what an operator did about a settled report, in a few words.
export function Outcome({ report: r }: { report: Report }) {
  const { t } = useTranslation();
  const silenced = (r.reportedUsers ?? []).filter((u) => u.silenceUntil).length;
  const did = [r.recalledCount ? t("reports.recalled", { count: r.recalledCount }) : "", silenced ? t("reports.silenced", { count: silenced }) : ""].filter(Boolean);
  return (
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1 max-sm:justify-end">
      <ReportPill state={r.state} />
      {did.length > 0 && <span className="text-xs text-muted-foreground">{did.join(t("common.and"))}</span>}
    </span>
  );
}

// WaitingReport is an open report as something to do: against whom, where, and
// since when it waits. On the page of its group, here, it does not
// name that.
export function WaitingReport({ report: r, here }: { report: Report; here?: boolean }) {
  const { t } = useTranslation();
  const kind = useKind();
  const place = usePlace();
  const accused = useAccused();
  const Icon = iconOf(r.kind);
  return (
    <Todo
      icon={<Icon />}
      title={t("reports.against", { kind: kind(r.kind), name: accused(r) })}
      action={
        <Link to="/apps/$app/reports/$report" params={{ app: r.appId, report: r.reportId }} className={moreLink} aria-label={t("reports.lookAt", { kind: kind(r.kind), name: accused(r) })}>
          {t("reports.look")}
        </Link>
      }
    >
      {here ? t("reports.since", { time: relative(r.createTime) }) : t("reports.waits", { place: place(r), time: relative(r.createTime) })}
    </Todo>
  );
}

// ReportTime is when a report was made, and in the queue how long ago.
export const ReportTime = ({ report: r }: { report: Report }) => <When value={r.createTime} ago={r.state === "REPORT_STATE_OPEN"} />;
