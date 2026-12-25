import { cn } from "cn";
import { EyeOff, FlagOff } from "lucide-react";
import { useTranslation } from "react-i18next";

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

// NoReports says that the members of an app cannot report messages.
export function NoReports() {
  const { t } = useTranslation();
  return (
    <aside aria-labelledby="no-reports" className="mb-5 flex items-start gap-3 rounded-xl border border-warning/50 bg-warning/10 px-4 py-3 text-sm sm:px-5">
      <FlagOff className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
      <p className="text-pretty">
        <strong id="no-reports" className="font-medium">{t("reports.off")}</strong>
        <span className="text-muted-foreground"> {t("reports.offHint")}</span>
      </p>
    </aside>
  );
}
