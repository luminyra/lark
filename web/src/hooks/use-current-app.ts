import { useHost } from "@luminyra/console/embed";
import { useParams } from "@tanstack/react-router";

import { useApps } from "@/hooks/use-apps";
import type { App } from "@/lib/api";

const storageKey = "lark.app";

// useCurrentApp is the app whose pages the sidebar lists: the one whose page is
// open or that is picked in the host, which may be none of lark's, else the
// one opened last in this browser, else the first.
export function useCurrentApp(): App | undefined {
  const apps = useApps();
  const picked = useHost()?.app;
  const { app: open } = useParams({ strict: false });
  const of = (id: string | null | undefined) => apps.find((a) => a.appId === id);
  const current = of(open);
  if (current) localStorage.setItem(storageKey, current.appId);
  if (current || !picked) return current ?? of(localStorage.getItem(storageKey)) ?? apps[0];
  return of(picked) ?? { appId: picked, name: picked };
}
