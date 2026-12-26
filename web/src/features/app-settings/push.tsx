import { CheckList } from "@luminyra/console/check-list";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { useAction } from "@luminyra/console/lib/use-action";
import { PageHeader } from "@luminyra/console/page-header";
import { Row, Section, Settings } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button, buttonVariants } from "@luminyra/console/ui/button";
import { Field, FieldError } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Textarea } from "@luminyra/console/ui/textarea";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { cn } from "cn";
import { ChevronRight, KeyRound, Trash2 } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { useUnsaved } from "@/context/open-settings";
import { useMaySet } from "@/context/session";
import { useShown } from "@/hooks/use-shown";
import { api, appPath, type PushSettings } from "@/lib/api";
import { duration } from "@/lib/format";
import { again, asIs, changed, type Draft, draftOf, dropped, labelOf, lost, minutesOf, mistakes, saveOf, type Service, services, type Setting, table } from "@/lib/push-form";
import { appSettingsQuery, pushQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { refusalOf } from "@/lib/refusal";

import { Labelled, Toggle } from "./fields";
import { FileButton } from "./file-button";
import { Frame } from "./frame";
import { Notice } from "./notice";
import { PushPill } from "./push-pill";

const page = getRouteApi("/apps/$app/settings/push");

// PushPage is with which push services the app's users get notifications.
export function PushPage() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const q = useQuery(pushQuery(app));
  return (
    <>
      <PageHeader title={t("settings.push.title")} description={t("settings.push.hint")} />
      <ErrorAlert error={q.error} className="mb-5" />
      {q.isPending && <Skeleton className="h-96 rounded-xl" role="status" aria-label={t("common.loading")} />}
      {q.data && <Shown key={app} app={app} latest={q.data} />}
    </>
  );
}

function Shown({ app, latest }: { app: string; latest: PushSettings }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const { shown: push, round, unsaved, open, take } = useShown(latest, pushQuery(app));
  const setUp = Number(push.revision ?? 0) > 0;
  const put = async (body: ReturnType<typeof saveOf>, enabled: boolean) => take(await api.put<PushSettings>(appPath(app, "/push"), { revision: push.revision ?? "0", enabled, ...body }));
  return (
    <Frame open={open} unsaved={unsaved} round={round}>
      <Trouble app={app} push={push} setUp={setUp} />
      {setUp && (
        <Settings>
          <Status push={push} onTurn={(on) => put(asIs(push), on)} />
        </Settings>
      )}
      {maySet ? <Form key={setUp ? "change" : "first"} app={app} push={push} setUp={setUp} onSave={(draft) => put(saveOf(draft), setUp ? !!push.enabled : true)} /> : <Read push={push} />}
      {maySet && setUp && (
        <Settings>
          <Row title={t("settings.push.delete")} description={t("settings.push.deleteHint")}>
            <ConfirmDialog
              trigger={<Button size="sm" variant="destructive"><Trash2 />{t("settings.push.delete")}</Button>}
              title={t("settings.push.deleteTitle")}
              description={t("settings.push.deleteConfirm")}
              done={t("settings.push.deleted")}
              onConfirm={async () => {
                await api.del(appPath(app, "/push"));
                open.loadNewest();
              }}
            />
          </Row>
        </Settings>
      )}
    </Frame>
  );
}

// Trouble says why the app's users get no notifications, or may soon get none,
// and what to do.
function Trouble({ app, push, setUp }: { app: string; push: PushSettings; setUp: boolean }) {
  const { t } = useTranslation();
  const { data: s } = useQuery(appSettingsQuery(app));
  const toKey = <Link to="/apps/$app/settings" params={{ app }} className={cn(buttonVariants({ size: "sm", variant: "outline" }))}>{t("settings.push.toWardKey")}</Link>;
  if (push.problem) {
    const ofKey = /key at ward/.test(push.problem);
    return (
      <Notice title={t(push.waiting ? "settings.push.waitingTitle" : "settings.push.problemTitle")} problem={push.problem} action={ofKey && toKey}>
        {push.waiting ? t("settings.push.waitingHint", { time: duration(push.maxWaitSeconds) }) : push.enabled && t("settings.push.keptHint")} {t(ofKey ? "settings.push.repairKey" : lost(push) ? "settings.push.repairSecrets" : "settings.push.repair")}
      </Notice>
    );
  }
  if (setUp && push.enabled && s && !s.wardKeyHint) return <Notice tone="warn" title={t("settings.push.noKeyTitle")} action={toKey}>{t("settings.push.noKeyHint")}</Notice>;
  return null;
}

function Status({ push, onTurn }: { push: PushSettings; onTurn: (on: boolean) => Promise<unknown> }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const start = useAction({ mutationFn: () => onTurn(true), meta: { inline: true }, onSuccess: () => toast.success(t("settings.push.turnedOn")) });
  // lark takes no settings whose secrets it cannot open: they are entered first.
  const mayTurn = maySet && !lost(push);
  return (
    <Row title={t("settings.push.status")} description={t(push.waiting ? "settings.push.waitingShort" : push.enabled ? "settings.push.onHint" : "settings.push.offHint")}>
      <div className="flex flex-col gap-3">
        <span className="flex flex-wrap items-center gap-3">
          <PushPill push={push} />
          {mayTurn && push.enabled && <ConfirmDialog trigger={<Button size="sm" variant="outline">{t("settings.turnOff")}</Button>} title={t("settings.push.offTitle")} description={t("settings.push.offConfirm")} confirmLabel={t("settings.turnOff")} done={t("settings.push.turnedOff")} onConfirm={() => onTurn(false)} />}
          {mayTurn && !push.enabled && <Button size="sm" variant="outline" disabled={start.isPending} onClick={() => start.mutate()}>{t("settings.turnOn")}</Button>}
        </span>
        <ErrorAlert error={start.error} />
      </div>
    </Row>
  );
}

// useSettingName names a setting, such as apns.topic, and says what it is.
function useSettingName() {
  const { t, i18n } = useTranslation();
  const word = (group: string, name: string) => {
    const [service, setting] = labelOf(name) ?? ["", name];
    const key = `settings.push.${group}.${service}.${setting}`;
    return i18n.exists(key) ? t(key as "settings.push.names.apns.topic") : "";
  };
  return { name: (name: string) => word("names", name) || name, hint: (name: string) => word("hints", name) };
}

// Read is what is set, for who may not change it.
function Read({ push }: { push: PushSettings }) {
  const { t } = useTranslation();
  const { name } = useSettingName();
  const on = draftOf(push).services;
  const value = (service: Service, s: Setting) => {
    const [key, text, hint] = [`${service}.${s.name}`, push.settings?.[`${service}.${s.name}`], push.secretHints?.[`${service}.${s.name}`]];
    if (hint) return [name(key), t("settings.saved", { hint })] as [string, string];
    return text ? ([name(key), s.kind === "minutes" ? duration(Number(minutesOf(text)) * 60) : s.kind === "switch" ? t(text === "true" ? "settings.yes" : "settings.no") : text] as [string, string]) : null;
  };
  return (
    <Section title={t("settings.push.which")}>
      {!on.length && <p className="text-sm text-muted-foreground">{t("settings.push.unsetHint")}</p>}
      {on.map((service) => (
        <Part key={service} title={t(`settings.push.services.${service}`)}>
          <Facts align="end" items={table[service].map((s) => value(service, s)).filter((f) => f !== null)} />
        </Part>
      ))}
    </Section>
  );
}

function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col gap-5 rounded-xl border p-4">
      <h3 className="text-sm font-semibold">{title}</h3>
      {children}
    </section>
  );
}

// Form sets push up or changes how it is. Secrets are written and never read:
// one that is saved shows how it ends, and stays until it is replaced, or would
// go to another server.
function Form({ app, push, setUp, onSave }: { app: string; push: PushSettings; setUp: boolean; onSave: (draft: Draft) => Promise<unknown> }) {
  const { t, i18n } = useTranslation();
  const box = useRef<HTMLFormElement>(null);
  const [own, setOwn] = useState<Draft | null>(null);
  const [tried, setTried] = useState(false);
  const [asking, setAsking] = useState(false);
  const draft = own ?? draftOf(push);
  const dirty = own !== null && changed(own, push);
  useUnsaved("push", dirty);
  const clear = () => {
    setOwn(null);
    setTried(false);
  };
  const saving = useAction({
    mutationFn: () => onSave(draft),
    // The keys that were typed are not kept once this is saved.
    gcTime: 0,
    meta: { inline: true, invalidates: [qk.push(app), ["audit"]] },
    onSuccess: () => {
      clear();
      toast.success(t("common.saved"));
    },
  });
  const wrong = mistakes(draft, push);
  const refusal = refusalOf(saving.error);
  const set = (change: Partial<Draft>) => {
    setOwn((was) => ({ ...(was ?? draft), ...change }));
    if (saving.error) saving.reset();
  };
  const gone = dropped(draft, push).map((s) => t(`settings.push.services.${s}`));
  const submit = () => {
    setTried(true);
    if (Object.keys(wrong).length) return void requestAnimationFrame(() => box.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus());
    if (gone.length) setAsking(true);
    else saving.mutate();
  };
  const said = (name: string) => {
    if (refusal?.field === name) return t(`settings.refusals.${refusal.key}` as "settings.refusals.other");
    const mistake = wrong[name];
    return mistake && (tried || mistake === "again") ? t(`settings.push.mistakes.${mistake}`) : "";
  };
  const field = (service: Service, s: Setting) => <SettingField key={s.name} name={`${service}.${s.name}`} setting={s} draft={draft} set={set} push={push} wrong={said(`${service}.${s.name}`)} />;
  // What was not read can be saved again as it is, which repairs it.
  const savable = dirty || (!!push.problem && !/key at ward/.test(push.problem));
  return (
    <Section title={t("settings.push.which")} description={t("settings.push.whichHint")}>
      <form ref={box} noValidate className="flex max-w-2xl flex-col gap-5" onSubmit={(e) => { e.preventDefault(); submit(); }}>
        <Field data-invalid={!!said("services")}>
          <CheckList value={draft.services} onChange={(v) => set({ services: v as Service[] })} items={services.map((s) => ({ value: s, label: t(`settings.push.services.${s}`), hint: t(`settings.push.serviceHints.${s}`) }))} />
          {said("services") && <FieldError>{said("services")}</FieldError>}
        </Field>
        {services.filter((s) => draft.services.includes(s)).map((service) => (
          <Part key={service} title={t(`settings.push.services.${service}`)}>
            {table[service].filter((s) => !s.more).map((s) => field(service, s))}
            <More open={table[service].some((s) => s.more && (draft.values[`${service}.${s.name}`] || said(`${service}.${s.name}`)))}>{table[service].filter((s) => s.more).map((s) => field(service, s))}</More>
          </Part>
        ))}
        {(!refusal || refusal.key === "other") && <ErrorAlert error={saving.error} />}
        {(savable || !setUp) && (
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" disabled={saving.isPending}>
              {saving.isPending && <Spinner />}
              {t(setUp ? "common.save" : "settings.push.first")}
            </Button>
            {dirty && <Button type="button" variant="ghost" disabled={saving.isPending} onClick={() => { clear(); saving.reset(); }}>{t("common.discard")}</Button>}
            {setUp && !push.enabled && <span className="text-sm text-muted-foreground">{t("settings.push.staysOff")}</span>}
          </div>
        )}
      </form>
      <ConfirmDialog open={asking} onOpenChange={setAsking} title={t("settings.push.dropTitle", { names: new Intl.ListFormat(i18n.language).format(gone) })} description={t("settings.push.dropConfirm")} confirmLabel={t("settings.push.drop")} done={t("common.saved")} onConfirm={() => onSave(draft)} onDone={clear} />
    </Section>
  );
}

function More({ open, children }: { open: boolean; children: ReactNode[] }) {
  const { t } = useTranslation();
  return (
    <details open={open || undefined} className="group/more">
      <summary className="flex w-fit cursor-pointer items-center gap-1 rounded-sm text-sm text-muted-foreground outline-ring hover:text-foreground focus-visible:outline-2 [&::-webkit-details-marker]:hidden">
        <ChevronRight className="size-4 transition-transform group-open/more:rotate-90" aria-hidden="true" />
        {t("settings.push.more")}
      </summary>
      <div className="mt-4 flex flex-col gap-5">{children}</div>
    </details>
  );
}

interface FieldProps {
  name: string;
  setting: Setting;
  draft: Draft;
  set: (change: Partial<Draft>) => void;
  push: PushSettings;
  wrong: string;
}

function SettingField(props: FieldProps) {
  const { name, setting: s, draft, set, wrong } = props;
  const { t } = useTranslation();
  const named = useSettingName();
  const [label, hint] = [named.name(name), named.hint(name)];
  const value = draft.values[name] ?? "";
  const change = (v: string) => set({ values: { ...draft.values, [name]: v } });
  if (s.kind === "switch") return <Toggle label={label} hint={hint} checked={value === "true"} onChange={(on) => change(on ? "true" : "")} />;
  return (
    <Labelled label={label} hint={hint} wrong={wrong} optional={!s.required && s.kind !== "choice"}>
      {(control) => {
        const text = { ...control, spellCheck: false, autoComplete: "off", placeholder: s.example };
        if (s.secret) return <Secret {...props} label={label} text={text} />;
        if (s.kind === "choice") return <SelectDropdown {...control} value={value || "automatic"} onChange={(v) => change(v === "automatic" ? "" : v)} items={[{ value: "automatic", label: t("settings.push.automatic") }, ...[...new Set([...s.choices!, ...(value ? [value] : [])])].map((c) => ({ value: c, label: s.choices!.includes(c) ? t(`settings.push.kinds.${c}` as "settings.push.kinds.alert") : c }))]} />;
        if (s.kind === "minutes") {
          return (
            <div className="flex items-center gap-2 text-sm">
              <Input {...text} inputMode="numeric" className="w-28 tabular-nums" value={minutesOf(value)} onChange={(e) => change(e.target.value.trim() && `${e.target.value.trim()}m`)} />
              {t("settings.units.minute")}
            </div>
          );
        }
        return <Input {...text} value={value} onChange={(e) => change(e.target.value)} />;
      }}
    </Labelled>
  );
}

// Secret takes a new secret, pasted or from its file, or says that there is one.
function Secret({ name, setting: s, draft, set, push, label, text }: FieldProps & { label: string; text: object & { id: string } }) {
  const { t } = useTranslation();
  const typed = draft.secrets[name];
  const hint = push.secretHints?.[name];
  const kept = draft.kept.includes(name) && !again(draft, push, name);
  const put = (v: string | undefined) => {
    const { [name]: _, ...rest } = draft.secrets;
    set({ secrets: v === undefined ? rest : { ...rest, [name]: v } });
  };
  if (kept && typed === undefined) {
    return (
      <div className="flex min-h-10 flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border bg-muted/40 px-3 py-1.5 text-sm">
        <KeyRound className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span className="min-w-0 flex-1 break-all">{t("settings.saved", { hint })}</span>
        <Button type="button" id={text.id} size="sm" variant="ghost" className="-mr-1.5" aria-label={t("settings.push.replaceOf", { label })} onClick={() => put("")}>{t("settings.push.replace")}</Button>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-2">
      {s.kind === "file" ? (
        <Textarea {...text} autoFocus={kept} rows={5} className="field-sizing-fixed h-32 font-mono text-xs" value={typed ?? ""} onChange={(e) => put(e.target.value)} />
      ) : (
        <Input {...text} autoFocus={kept} type="password" autoComplete="new-password" value={typed ?? ""} onChange={(e) => put(e.target.value)} />
      )}
      <div className="flex flex-wrap items-center gap-2 empty:hidden">
        {s.kind === "file" && <FileButton accept={s.files!} most={64 << 10} label={t("settings.push.file")} onText={put} />}
        {kept && <Button type="button" size="sm" variant="ghost" onClick={() => put(undefined)}>{t("settings.push.keep")}</Button>}
      </div>
    </div>
  );
}
