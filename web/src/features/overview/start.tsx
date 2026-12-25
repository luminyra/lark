import { EmptyState } from "@luminyra/console/empty-state";
import { PageHeader } from "@luminyra/console/page-header";
import { Card } from "@luminyra/console/ui/card";
import { Navigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { useCurrentApp } from "@/hooks/use-current-app";

// Start leads to the overview of the app looked at last: every page but the
// audit log is of one app.
export function Start() {
  const { t } = useTranslation();
  const app = useCurrentApp();
  if (app) return <Navigate to="/apps/$app" params={{ app: app.appId }} replace />;
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} />
      <Card className="py-0">
        <EmptyState>{t("overview.noApps")}</EmptyState>
      </Card>
    </>
  );
}
