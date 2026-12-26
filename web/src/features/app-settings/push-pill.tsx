import { StatusPill } from "@luminyra/console/cells";
import { useTranslation } from "react-i18next";

import type { PushSettings } from "@/lib/api";

// PushPill is whether the app's users get notifications.
export function PushPill({ push }: { push: PushSettings }) {
  const { t } = useTranslation();
  if (!Number(push.revision ?? 0)) return <StatusPill tone="off">{t("settings.push.unset")}</StatusPill>;
  if (push.waiting) return <StatusPill tone="bad">{t("settings.push.waiting")}</StatusPill>;
  if (push.problem) return <StatusPill tone="bad">{t("settings.attention")}</StatusPill>;
  return <StatusPill tone={push.enabled ? "ok" : "off"}>{t(push.enabled ? "settings.on" : "settings.off")}</StatusPill>;
}
