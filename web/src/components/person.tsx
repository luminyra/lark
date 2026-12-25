import { MemberAvatar } from "@luminyra/console/member-avatar";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { UserX } from "lucide-react";
import { useTranslation } from "react-i18next";

import type { Person as Someone } from "@/lib/api";
import { short } from "@/lib/format";

// nameOf is what to call someone: lark knows no name of those of whom ward
// has told it nothing.
export const nameOf = (p: Someone) => p.name || short(p.userId);

// PersonName is someone in the middle of a text or a list, leading to what lark
// knows of them; nobody is a user whom ward deleted.
export function PersonName({ app, person: p, className }: { app: string; person: Someone | null | undefined; className?: string }) {
  const { t } = useTranslation();
  if (!p) return <span className={cn("text-muted-foreground", className)}>{t("users.deleted")}</span>;
  return (
    <Link to="/apps/$app/users/$user" params={{ app, user: p.userId }} title={p.userId} className={cn("inline-block max-w-full truncate align-bottom text-link", !p.name && "font-mono text-[13px]", className)}>
      {nameOf(p)}
    </Link>
  );
}

// PersonCell is someone as a cell of a table: their mark, their name and, with
// full, their ID under it, which tells two of one name apart.
export function PersonCell({ app, person: p, full }: { app: string; person: Someone | null | undefined; full?: boolean }) {
  const { t } = useTranslation();
  if (!p) {
    return (
      <span className="flex items-center gap-2.5 text-muted-foreground">
        <span className="grid size-7 shrink-0 place-items-center rounded-full bg-muted" aria-hidden="true"><UserX className="size-3.5" /></span>
        {t("users.deleted")}
      </span>
    );
  }
  return (
    <Link to="/apps/$app/users/$user" params={{ app, user: p.userId }} title={p.userId} className="group flex max-w-full min-w-0 items-center gap-2.5 rounded-sm text-left outline-ring focus-visible:outline-2">
      <span aria-hidden="true" className="contents"><MemberAvatar name={nameOf(p)} size="sm" /></span>
      <span className="flex min-w-0 flex-col leading-snug">
        <span className={cn("max-w-44 truncate group-hover:text-brand-ink", full && "font-medium", !p.name && "font-mono text-[13px]")}>{nameOf(p)}</span>
        {full && p.name && <span className="max-w-44 truncate font-mono text-xs text-muted-foreground">{short(p.userId)}</span>}
      </span>
    </Link>
  );
}
