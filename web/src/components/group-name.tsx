import { TitleCell } from "@luminyra/console/cells";
import { MemberAvatar } from "@luminyra/console/member-avatar";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { count } from "@/lib/format";

// GroupName is a group in a list, leading to its page.
export function GroupName({ app, id, name, members }: { app: string; id: string; name: string; members?: number }) {
  const { t } = useTranslation();
  return (
    <Link to="/apps/$app/groups/$group" params={{ app, group: id }} className="group block max-w-64 rounded-sm text-left outline-ring focus-visible:outline-2">
      <TitleCell mark={<span aria-hidden="true"><MemberAvatar name={name.trim().split(/\s+/)[0] || id} size="sm" className="rounded-lg" /></span>} title={<span className="group-hover:text-brand-ink">{name || t("groups.unnamed")}</span>} sub={members !== undefined && t("groups.memberCount", { count: members, number: count(members) })} />
    </Link>
  );
}
