import { StatusPill } from "@luminyra/console/cells";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { CopyButton } from "@luminyra/console/copy-button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { useAction } from "@luminyra/console/lib/use-action";
import { PageHeader } from "@luminyra/console/page-header";
import { Row, Settings } from "@luminyra/console/section";
import { Button, buttonVariants } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { cn } from "cn";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { useMaySet } from "@/context/session";
import { useApp } from "@/hooks/use-apps";
import { useShown } from "@/hooks/use-shown";
import { api, appPath, type AppRules, type AppSettings } from "@/lib/api";
import { bytes, count } from "@/lib/format";
import { draftOf } from "@/lib/push-form";
import { appSettingsQuery, pushQuery, wordListQuery } from "@/lib/queries";
import { updateOf } from "@/lib/rules";
import { readWords } from "@/lib/words";

import { DeleteApp } from "./delete-app";
import { Frame } from "./frame";
import { Keys } from "./keys";
import { Notice } from "./notice";
import { PushPill } from "./push-pill";
import { Rules, useReplaces } from "./rules";
import { WardKey } from "./ward-key";

const page = getRouteApi("/apps/$app/settings");

// AppSettingsPage is how lark serves an app. The word list and the push
// services, which are long, have pages of their own that this one leads to.
export function AppSettingsPage() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const q = useQuery(appSettingsQuery(app));
  return (
    <>
      <PageHeader title={t("nav.pages.settings")} description={t("settings.description")} />
      <ErrorAlert error={q.error} className="mb-5" />
      {q.isPending && <Skeleton className="h-96 rounded-xl" role="status" aria-label={t("common.loading")} />}
      {q.data && <Shown key={app} latest={q.data} />}
    </>
  );
}

function Shown({ latest }: { latest: AppSettings }) {
  const id = latest.app.appId;
  const { shown: s, round, unsaved, open, take } = useShown(latest, appSettingsQuery(id));
  const maySet = useMaySet();
  const { t } = useTranslation();
  const save = async (change?: Partial<AppRules>, enabled?: boolean) => take(await api.put<AppSettings>(appPath(id), updateOf(s, change, enabled)));
  // The key at ward is set whatever the revision is. When somebody changed the
  // rules meanwhile, what is typed here is still of those from before.
  const follow = (next: AppSettings) => {
    if (!unsaved || JSON.stringify([next.rules, next.app.enabled]) === JSON.stringify([s.rules, s.app.enabled])) take(next);
  };
  return (
    <Frame open={open} unsaved={unsaved} round={round}>
      {s.app.problem && <Unusable settings={s} onSave={() => save()} />}
      <Settings>
        <Row title={t("settings.id")}>
          <span className="flex min-w-0 items-center gap-1 text-sm">
            <code className="min-w-0 break-all">{id}</code>
            <CopyButton value={id} compact />
          </span>
        </Row>
        <Status settings={s} onTurn={(on) => save(undefined, on)} />
      </Settings>
      <Settings>
        <Rules settings={s} save={save} />
      </Settings>
      <Settings>
        <WordListRow app={id} />
        <PushRow app={id} />
      </Settings>
      <Keys app={id} />
      <Settings>
        <WardKey settings={s} take={follow} />
      </Settings>
      {maySet && <DeleteApp id={id} />}
    </Frame>
  );
}

function Status({ settings: s, onTurn }: { settings: AppSettings; onTurn: (on: boolean) => Promise<unknown> }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const { name } = useApp(s.app.appId);
  const replaces = useReplaces(s)();
  const start = useAction({ mutationFn: () => onTurn(true), meta: { inline: true }, onSuccess: () => toast.success(t("settings.status.turnedOn")) });
  // An app that lark stopped is repaired first, as turning it on or off would
  // replace its rules without a word.
  const mayTurn = maySet && !replaces;
  return (
    <Row title={t("settings.status.title")} description={t(!s.app.enabled ? "settings.status.offHint" : s.app.stopped ? "settings.status.stoppedHint" : "settings.status.onHint")}>
      <div className="flex flex-col gap-3">
        <span className="flex flex-wrap items-center gap-3">
          <StatusPill tone={!s.app.enabled ? "off" : s.app.stopped ? "bad" : "ok"}>{t(!s.app.enabled ? "settings.off" : s.app.stopped ? "settings.status.stopped" : "settings.on")}</StatusPill>
          {mayTurn && s.app.enabled && <ConfirmDialog trigger={<Button size="sm" variant="outline">{t("settings.turnOff")}</Button>} title={t("settings.status.offTitle", { name })} description={t("settings.status.offConfirm")} confirmLabel={t("settings.turnOff")} done={t("settings.status.turnedOff")} onConfirm={() => onTurn(false)} />}
          {mayTurn && !s.app.enabled && <Button size="sm" variant="outline" disabled={start.isPending} onClick={() => start.mutate()}>{t("settings.turnOn")}</Button>}
        </span>
        <ErrorAlert error={start.error} />
      </div>
    </Row>
  );
}

// Unusable says that the database has rules that lark cannot use, and what it
// does meanwhile. Saving writes over them with those that are shown.
function Unusable({ settings: s, onSave }: { settings: AppSettings; onSave: () => Promise<unknown> }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const replaces = useReplaces(s)();
  return (
    <Notice
      title={t("settings.problem.title")}
      problem={s.app.problem}
      action={maySet && <ConfirmDialog trigger={<Button size="sm" variant="outline">{t("settings.problem.repair")}</Button>} tone={replaces ? "danger" : "default"} title={t("settings.problem.repairTitle")} description={replaces?.description ?? t("settings.problem.keep")} confirmLabel={t("common.save")} done={t("common.saved")} onConfirm={onSave} />}
    >
      {t(s.app.stopped ? "settings.problem.stopped" : "settings.problem.kept")}
      {s.app.stopped && ` ${t("settings.problem.fresh")}`}
    </Notice>
  );
}

// Leading is a row that says how something with a page of its own is set, and
// leads there.
function Leading({ title, description, to, app, label, error, children }: { title: string; description: string; to: "words" | "push"; app: string; label: string; error: Error | null; children?: ReactNode }) {
  return (
    <Row title={title} description={description}>
      <div className="flex flex-col items-start gap-3 text-sm">
        <ErrorAlert error={error} />
        {children}
        <Link to={`/apps/$app/settings/${to}`} params={{ app }} className={cn(buttonVariants({ size: "sm", variant: "outline" }))}>{label}</Link>
      </div>
    </Row>
  );
}

const Waiting = () => <Skeleton className="h-5 w-48" />;

function WordListRow({ app }: { app: string }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const { data: list, error } = useQuery(wordListQuery(app));
  const read = list && readWords(list.words ?? "");
  const mode = list?.mode ?? "WORD_LIST_MODE_UNSPECIFIED";
  return (
    <Leading title={t("settings.words.title")} description={t("settings.words.hint")} to="words" app={app} error={error} label={t(maySet ? "settings.words.open" : "settings.words.look")}>
      {read ? (
        <>
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <StatusPill tone={list.problem ? "bad" : mode === "WORD_LIST_MODE_MASK" || mode === "WORD_LIST_MODE_REJECT" ? "ok" : "off"}>{t(list.problem ? "settings.attention" : `settings.words.modes.${mode}`)}</StatusPill>
            <span className="text-muted-foreground">{read.words ? `${t("settings.words.count", { count: read.words, number: count(read.words) })}, ${bytes(read.bytes)}` : t("settings.words.none")}</span>
          </span>
          {list.problem && <p className="text-pretty text-destructive">{t("settings.words.problem")}</p>}
        </>
      ) : !error && <Waiting />}
    </Leading>
  );
}

function PushRow({ app }: { app: string }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const { data: push, error } = useQuery(pushQuery(app));
  const setUp = Number(push?.revision ?? 0) > 0;
  const names = push ? draftOf(push).services.map((s) => t(`settings.push.services.${s}`)) : [];
  return (
    <Leading title={t("settings.push.title")} description={t("settings.push.hint")} to="push" app={app} error={error} label={t(!maySet ? "settings.push.look" : setUp ? "settings.push.open" : "settings.push.setUp")}>
      {push ? (
        <>
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <PushPill push={push} />
            <span className="text-muted-foreground">{names.join(t("common.and"))}</span>
          </span>
          {push.waiting && <p className="text-pretty text-destructive">{t("settings.push.waitingShort")}</p>}
        </>
      ) : !error && <Waiting />}
    </Leading>
  );
}
