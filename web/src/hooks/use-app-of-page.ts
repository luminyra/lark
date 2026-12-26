import { useHost, useHostApp } from "@luminyra/console/embed";
import { useLocation, useNavigate, useParams, useSearch } from "@tanstack/react-router";

import { useApps } from "@/hooks/use-apps";

// samePage is the page of another app that stands for the open one: a report, a
// group or a user is one app's, and leads to the list or the overview.
export const samePage = (pathname: string) => /^\/apps\/[^/]+(\/(?:reports|groups|settings(?:\/\w+)?))/.exec(pathname)?.[1] ?? "";

// useAppOfPage ties the app of the open page to the one picked in the page
// this console is embedded in. Every page is of one app, but the audit log,
// which is of one or of all. The page is shown once the two agree, and when
// lark serves that app.
export function useAppOfPage(): { agreed: boolean; served: boolean } {
  const apps = useApps();
  const pathname = useLocation({ select: (l) => l.pathname });
  const { app: of } = useParams({ strict: false });
  const { app: only } = useSearch({ strict: false });
  const navigate = useNavigate();
  const audit = pathname === "/audit";
  const page = of ?? (audit ? (only ?? "") : pathname === "/" ? "" : null);
  const agreed = useHostApp(
    page,
    (next) => {
      if (audit) return void navigate({ to: "/audit", search: (was: object) => ({ ...was, app: next || undefined }), replace: true });
      void navigate({ to: `/apps/${encodeURIComponent(next)}${samePage(pathname)}` as "/", replace: true });
    },
    !audit,
  );
  return { agreed, served: !of || apps.some((a) => a.appId === of) };
}

// useAuditSearch is what a link to the audit log takes along of the app picked
// in the host.
export function useAuditSearch(): { app: string } | undefined {
  const app = useHost()?.app;
  return app ? { app } : undefined;
}
