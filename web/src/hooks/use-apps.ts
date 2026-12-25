import { useAppProfiles } from "@luminyra/console/lib/apps";
import { useMemo } from "react";

import { useSession } from "@/context/session";
import type { App } from "@/lib/api";

// useApps is lark's apps under the names, and with the icons, that they have
// at ward. An app that ward does not know, or while ward is out of reach, has
// what lark last heard of it, which is its ID at worst.
export function useApps(): App[] {
  const { config, me } = useSession();
  const ids = useMemo(() => me.apps.map((a) => a.appId), [me.apps]);
  const profiles = useAppProfiles(config.issuer, ids);
  return useMemo(
    () =>
      me.apps.map((a) => {
        const known = profiles.get(a.appId);
        return known ? { ...a, name: known.name || a.name, iconUrl: known.icon_url || a.iconUrl } : a;
      }),
    [me.apps, profiles],
  );
}

// useApp is one of the apps, by its ID.
export function useApp(id: string): App {
  return useApps().find((a) => a.appId === id) ?? { appId: id, name: id };
}

// markOf is how AppMark draws an app.
export const markOf = (a: App) => ({ id: a.appId, name: a.name, icon: a.iconUrl });
