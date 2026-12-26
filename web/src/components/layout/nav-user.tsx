import { UserMenu } from "@luminyra/console/user-menu";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";

// NavUser is the header's user menu: who is signed in, at which ward and as
// what.
export function NavUser() {
  const { t } = useTranslation();
  const { me, config, signOut } = useSession();
  const role = t(me.admin ? (me.settings ? "roles.both" : "roles.admin") : me.settings ? "roles.settings" : "roles.viewer");
  return <UserMenu who={{ name: me.name || me.userId, line: role, details: [role, new URL(config.issuer).host] }} onSignOut={signOut} />;
}
