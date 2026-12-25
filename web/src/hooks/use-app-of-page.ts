import { useHost, useHostApp } from "@luminyra/console/embed";
import { useLocation, useNavigate, useParams, useSearch } from "@tanstack/react-router";

import { useSession } from "@/context/session";

// useAppOfPage ties the app of the open page to the one picked in the page
// this console is embedded in. Every page is of one app, but the audit log,
// which is of one or of all. The page is shown once the two agree, and when
// lark serves that app.
export function useAppOfPage(): { agreed: boolean; served: boolean } {
  const { me } = useSession();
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
      // A report, a group or a user is one app's: another has its own.
      const list = /^\/apps\/[^/]+\/(reports|groups)/.exec(pathname)?.[1];
      void navigate({ to: list === "reports" ? "/apps/$app/reports" : list === "groups" ? "/apps/$app/groups" : "/apps/$app", params: { app: next }, replace: true });
    },
    !audit,
  );
  return { agreed, served: !of || me.apps.some((a) => a.appId === of) };
}

// useAuditSearch is what a link to the audit log takes along of the app picked
// in the host.
export function useAuditSearch(): { app: string } | undefined {
  const app = useHost()?.app;
  return app ? { app } : undefined;
}
