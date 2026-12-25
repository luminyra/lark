import { StatusPill } from "@luminyra/console/cells";
import { useTranslation } from "react-i18next";

import type { GroupState, ReportState, Role } from "@/lib/api";
import { moment } from "@/lib/format";

// ReportPill is what became of a report.
export function ReportPill({ state }: { state: ReportState }) {
  const { t } = useTranslation();
  if (state === "REPORT_STATE_OPEN") return <StatusPill tone="warn">{t("reports.states.open")}</StatusPill>;
  if (state === "REPORT_STATE_UPHELD") return <StatusPill tone="ok">{t("reports.states.upheld")}</StatusPill>;
  return <StatusPill tone="off">{t("reports.states.dismissed")}</StatusPill>;
}

// GroupPill is who may speak in a group.
export function GroupPill({ state }: { state: GroupState }) {
  const { t } = useTranslation();
  return state === "GROUP_STATE_SILENCED" ? <StatusPill tone="warn">{t("groups.states.silenced")}</StatusPill> : <StatusPill tone="ok">{t("groups.states.open")}</StatusPill>;
}

export function RoleName({ role }: { role: Role }) {
  const { t } = useTranslation();
  if (role === "ROLE_MEMBER") return <span className="text-muted-foreground">{t("members.roles.member")}</span>;
  return <span className="font-medium">{t(role === "ROLE_OWNER" ? "members.roles.owner" : "members.roles.admin")}</span>;
}

// Silenced is until when someone may not speak in a group, if so.
export function Silenced({ until }: { until: string | null | undefined }) {
  const { t } = useTranslation();
  if (!until) return <span className="text-muted-foreground">{t("members.maySpeak")}</span>;
  return <StatusPill tone="warn">{t("silence.until", { time: moment(until) })}</StatusPill>;
}
