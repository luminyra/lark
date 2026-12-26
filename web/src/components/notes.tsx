import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { EyeOff, FlagOff } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useMaySet } from "@/context/session";
import type { App } from "@/lib/api";

// Privacy says what an operator sees of what people write, where somebody may
// look for more.
export function Privacy({ className }: { className?: string }) {
  const { t } = useTranslation();
  return (
    <p className={cn("flex items-start gap-2 text-xs text-pretty text-muted-foreground", className)}>
      <EyeOff className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
      {t("privacy")}
    </p>
  );
}

// NoReports says why the members of an app cannot report messages now, if they
// cannot, and leads to where that is changed.
export function NoReports({ app }: { app: App }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  if (app.reports && !app.stopped) return null;
  const why = app.stopped ? "appStopped" : app.enabled === false ? "appOff" : "off";
  return (
    <aside aria-labelledby="no-reports" className="mb-5 flex items-start gap-3 rounded-xl border border-warning/50 bg-warning/10 px-4 py-3 text-sm sm:px-5">
      <FlagOff className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
      <p className="text-pretty">
        <strong id="no-reports" className="font-medium">{t(`reports.${why}`)}</strong>
        <span className="text-muted-foreground"> {t(`reports.${why}Hint`)}</span>
        {" "}
        <Link to="/apps/$app/settings" params={{ app: app.appId }} className="font-medium text-link underline underline-offset-2">{t(maySet && why === "off" ? "reports.turnOn" : "reports.toSettings")}</Link>
      </p>
    </aside>
  );
}
