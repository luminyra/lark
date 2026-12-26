import { EmptyState } from "@luminyra/console/empty-state";
import { PageHeader } from "@luminyra/console/page-header";
import { Card } from "@luminyra/console/ui/card";
import { Navigate, useLocation } from "@tanstack/react-router";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { useMaySet } from "@/context/session";
import { AddApp } from "@/features/app-settings/add-app";
import { useCurrentApp } from "@/hooks/use-current-app";

// Start leads to the overview of the app looked at last: every page but the
// audit log is of one app.
export function Start() {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const app = useCurrentApp();
  // While somebody adds the first app, its settings come next, not its overview,
  // also where this is drawn once more on the way there.
  const [adding, setAdding] = useState(false);
  const here = useLocation({ select: (l) => l.pathname === "/" });
  if (app && here && !adding) return <Navigate to="/apps/$app" params={{ app: app.appId }} replace />;
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} />
      <Card className="py-0">
        <EmptyState>{t("overview.noApps")} {t(maySet ? "settings.add.none" : "settings.add.noneRole")}</EmptyState>
        <AddApp primary onOpenChange={setAdding} className="mx-auto mb-10 flex" />
      </Card>
    </>
  );
}
