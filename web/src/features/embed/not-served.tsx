import { Unserved, useHost } from "@luminyra/console/embed";

import { AddApp } from "@/features/app-settings/add-app";

// NotServed is what a page shows for an app that lark does not serve, such as
// the one picked in a unified console. Who may change settings can add it on the
// spot.
export function NotServed() {
  const app = useHost()?.app ?? undefined;
  return (
    <>
      <Unserved />
      <AddApp appId={app} primary className="mx-auto mt-5 flex" />
    </>
  );
}
