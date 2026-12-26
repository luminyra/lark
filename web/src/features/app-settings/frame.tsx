import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { useBlocker } from "@tanstack/react-router";
import { Lock } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { type OpenSettings, OpenSettingsContext } from "@/context/open-settings";
import { useMaySet } from "@/context/session";

// Frame is around what a page of settings shows: it says who may change them,
// and asks before somebody leaves what they typed.
export function Frame({ open, unsaved, round, children }: { open: OpenSettings; unsaved: boolean; round: number; children: ReactNode }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const leaving = useBlocker({ shouldBlockFn: ({ current, next }) => unsaved && current.pathname !== next.pathname, enableBeforeUnload: () => unsaved, withResolver: true });
  return (
    <OpenSettingsContext value={open}>
      <div key={round} className="flex flex-col gap-5">
        {!maySet && (
          <p className="flex items-start gap-2 text-sm text-pretty text-muted-foreground">
            <Lock className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            {t("settings.needsRole")}
          </p>
        )}
        {children}
      </div>
      <ConfirmDialog
        open={leaving.status === "blocked"}
        onOpenChange={(next) => !next && leaving.reset?.()}
        title={t("settings.leaveTitle")}
        description={t("settings.leaveHint")}
        confirmLabel={t("settings.leave")}
        done={null}
        onConfirm={async () => leaving.proceed?.()}
      />
    </OpenSettingsContext>
  );
}
