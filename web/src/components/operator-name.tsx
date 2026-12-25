import { cn } from "cn";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { short } from "@/lib/format";

// OperatorName is who did something. lark knows operators by their ID at ward
// alone; the one who is signed in is "you".
export function OperatorName({ id, className }: { id: string | undefined; className?: string }) {
  const { t } = useTranslation();
  const { me } = useSession();
  if (!id) return <span className="text-muted-foreground">—</span>;
  if (id === me.userId) return <span title={id} className={className}>{t("audit.you")}</span>;
  return (
    <span title={id} className={cn("font-mono text-[13px] whitespace-nowrap", className)}>
      {short(id)}
    </span>
  );
}
