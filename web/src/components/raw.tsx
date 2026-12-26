import { Button } from "@luminyra/console/ui/button";
import { type Query, useQueryClient } from "@tanstack/react-query";
import { RotateCw } from "lucide-react";
import { type ReactNode, useContext } from "react";
import { useTranslation } from "react-i18next";
import { cn } from "cn";

import { OpenSettingsContext } from "@/context/open-settings";
import { ApiError } from "@/lib/api";

// Raw keeps the exact words of lark, which are in English, under
// what the console says of them.
export function Raw({ children, className }: { children: ReactNode; className?: string }) {
  const { t } = useTranslation();
  return (
    <details className={cn("group/raw w-full min-w-0 text-xs", className)}>
      <summary className="w-fit cursor-pointer rounded-sm text-muted-foreground outline-ring hover:text-foreground focus-visible:outline-2">{t("common.raw")}</summary>
      <pre className="mt-1.5 max-h-48 overflow-y-auto rounded-md bg-muted px-2.5 py-2 font-mono break-words whitespace-pre-wrap text-foreground">{children}</pre>
    </details>
  );
}

// Again reads once more what of the page failed as error says. A change that
// failed has its own button to press again, in its form.
function Again({ error }: { error: Error }) {
  const { t } = useTranslation();
  const queries = useQueryClient();
  const failed = { type: "active", predicate: (q: Query) => q.state.error === error } as const;
  if (!queries.getQueryCache().findAll(failed).length) return null;
  return (
    <Button size="sm" variant="outline" className="mt-2.5 text-foreground" onClick={() => void queries.refetchQueries({ type: "active", predicate: (q) => q.state.status === "error" })}>
      <RotateCw aria-hidden="true" />
      {t("common.again")}
    </Button>
  );
}

// Newest loads what somebody else saved while a page of settings was open, over
// what is typed there.
function Newest({ error, onDone }: { error: Error; onDone?: () => void }) {
  const { t } = useTranslation();
  const open = useContext(OpenSettingsContext);
  if (!open || !(error instanceof ApiError) || error.reason !== "LARK_SETTINGS_CHANGED") return null;
  return (
    <Button type="button" size="sm" variant="outline" className="mt-2.5 text-foreground" onClick={() => { onDone?.(); open.loadNewest(); }}>
      <RotateCw aria-hidden="true" />
      {t("settings.loadNewest")}
    </Button>
  );
}

// errorAction is what an error offers beneath its message: the exact words the
// message stands for, if any, to read again what did not load, and to load
// settings that somebody else changed. onDone puts away the form it is in.
export const errorAction = (error: Error, onDone?: () => void) => (
  <>
    {error instanceof ApiError && error.detail && error.detail !== error.message && <Raw className="mt-1.5">{error.detail}</Raw>}
    <Again error={error} />
    <Newest error={error} onDone={onDone} />
  </>
);
