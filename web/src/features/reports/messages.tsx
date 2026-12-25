import { ErrorAlert } from "@luminyra/console/error-alert";
import { MemberAvatar } from "@luminyra/console/member-avatar";
import { useAction } from "@luminyra/console/lib/use-action";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Eye, FileText, Film, ImageOff, Lock, MessageSquareDashed, Mic, Quote, Undo2, UserX } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { ReasonDialog } from "@/components/acts";
import { nameOf, PersonName } from "@/components/person";
import { useMayChange } from "@/context/session";
import { api, type OpenedReport, type Report, type ReportedMessage, reportPath } from "@/lib/api";
import { bytes, length, moment } from "@/lib/format";

// Messages are what a report is about. Nothing of them is read until an admin
// asks, which lark records; until then the page says only how many they are.
export function Messages({ report: r, opened, onOpened, onRecalled }: { report: Report; opened: OpenedReport | null; onOpened: (o: OpenedReport) => void; onRecalled: (seq: string) => void }) {
  const { t } = useTranslation();
  const mayOpen = useMayChange();
  const open = useAction({
    mutationFn: () => api.post<OpenedReport>(reportPath(r.appId, r.reportId, ":openMessages")),
    // What people wrote is kept by the open page alone.
    gcTime: 0,
    meta: { inline: true, invalidates: [["audit"], ["trail"]] },
    onSuccess: onOpened,
  });
  const count = r.seqs?.length ?? 0;
  if (opened) return <Opened report={r} opened={opened} onRecalled={onRecalled} />;
  if (!r.messagesAvailable) return <Closed icon={<MessageSquareDashed />} title={t("messages.gone")}>{t("messages.goneHint")}</Closed>;
  if (!mayOpen) return <Closed icon={<Lock />} title={t("messages.closed", { count })}>{t("messages.adminsOnly")}</Closed>;
  return (
    <Closed icon={<Lock />} title={t("messages.closed", { count })} error={open.error} action={
      <Button disabled={open.isPending} onClick={() => open.mutate()}>
        {open.isPending ? <Spinner /> : <Eye />}
        {t("messages.open")}
      </Button>
    }>
      {t("messages.recorded")}
    </Closed>
  );
}

function Closed({ icon, title, children, action, error }: { icon: ReactNode; title: string; children: ReactNode; action?: ReactNode; error?: Error | null }) {
  const { t } = useTranslation();
  return (
    <Section title={t("messages.title")}>
      <div className="flex flex-col items-center gap-4 py-6 text-center">
        <span className="grid size-11 place-items-center rounded-full bg-brand-wash text-brand-ink [&_svg]:size-5" aria-hidden="true">{icon}</span>
        <div className="flex max-w-lg flex-col gap-1">
          <p className="font-medium">{title}</p>
          <p className="text-sm text-pretty text-muted-foreground">{children}</p>
        </div>
        {action}
        <ErrorAlert error={error} className="max-w-md text-left" />
      </div>
    </Section>
  );
}

function Opened({ report: r, opened, onRecalled }: { report: Report; opened: OpenedReport; onRecalled: (seq: string) => void }) {
  const { t } = useTranslation();
  const messages = opened.messages ?? [];
  // The addresses of the attachments leave the page once they stop working.
  const ends = messages.flatMap((m) => m.urlExpireTime ?? [])[0];
  const [over, setOver] = useState(false);
  useEffect(() => {
    if (!ends) return;
    const timer = setTimeout(() => setOver(true), Math.max(0, Date.parse(ends) - Date.now()));
    return () => clearTimeout(timer);
  }, [ends]);
  return (
    <Section flush title={t("messages.title")} description={t("messages.asReported")}>
      {opened.note && (
        <div className="flex items-start gap-3 border-b bg-muted/50 px-4 py-3.5 text-sm sm:px-5">
          <Quote className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div className="min-w-0">
            <p className="text-xs text-muted-foreground">{t("messages.note")}</p>
            <p className="mt-0.5 text-pretty [overflow-wrap:anywhere] whitespace-pre-wrap">{opened.note}</p>
          </div>
        </div>
      )}
      {messages.length === 0 ? (
        <p className="px-4 pb-4 text-sm text-muted-foreground sm:px-5">{t("messages.none")}</p>
      ) : (
        <ol className={opened.note ? "-mt-4 divide-y" : "divide-y"}>
          {messages.map((m) => <Message key={m.seq} report={r} message={m} over={over} onRecalled={() => onRecalled(m.seq)} />)}
        </ol>
      )}
    </Section>
  );
}

function Message({ report: r, message: m, over, onRecalled }: { report: Report; message: ReportedMessage; over: boolean; onRecalled: () => void }) {
  const { t } = useTranslation();
  return (
    <li className="flex gap-3 px-4 py-4 sm:px-5">
      {m.sender ? <span aria-hidden="true"><MemberAvatar name={nameOf(m.sender)} size="sm" /></span> : <span className="grid size-7 shrink-0 place-items-center rounded-full bg-muted text-muted-foreground" aria-hidden="true"><UserX className="size-3.5" /></span>}
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div className="flex min-h-7 items-start justify-between gap-3 text-sm">
          <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-0.5 sm:min-h-7">
            <PersonName app={r.appId} person={m.sender} className="font-medium" />
            <span className="text-xs text-muted-foreground tabular-nums">{moment(m.createTime)}</span>
            {m.editTime && <span className="text-xs text-muted-foreground" title={moment(m.editTime)}>{t("messages.edited")}</span>}
          </div>
          {m.recalled ? (
            <Badge variant="outline" className="mt-1">{t("messages.recalled")}</Badge>
          ) : (
            <ReasonDialog
              trigger={<Button size="sm" variant="ghost" className="-mt-0.5 -mr-2.5"><Undo2 />{t("messages.recall")}</Button>}
              title={t("messages.recallTitle")}
              effects={[{ icon: Undo2, bad: true, text: t("messages.recallEffect") }, ...(r.state === "REPORT_STATE_OPEN" ? [{ icon: Eye, text: t("messages.recallStays") }] : [])]}
              confirm={t("messages.recall")}
              done={t("messages.recallDone")}
              destructive
              onSubmit={async (reason) => {
                await api.post(reportPath(r.appId, r.reportId, `/messages/${m.seq}:recall`), { reason });
                onRecalled();
              }}
            />
          )}
        </div>
        {m.text && <p className="text-sm text-pretty [overflow-wrap:anywhere] whitespace-pre-wrap">{m.text}</p>}
        {m.attachment && <Attached message={m} over={over} />}
        {m.custom && (
          <p className="text-sm">
            {m.custom.fallbackText || t("messages.noFallback")} <span className="text-xs text-muted-foreground">{t("messages.custom", { type: m.custom.type })}</span>
          </p>
        )}
      </div>
    </li>
  );
}

const marks: Record<string, typeof FileText> = { MESSAGE_KIND_VIDEO: Film, MESSAGE_KIND_AUDIO: Mic };

// Attached is a file of a message: a picture as it is, anything else by its
// name, opened in a tab of its own from the storage.
function Attached({ message: { attachment: a, kind, attachmentUrl, thumbnailUrl }, over }: { message: ReportedMessage; over: boolean }) {
  const { t } = useTranslation();
  const [broken, setBroken] = useState(false);
  if (!a) return null;
  const image = kind === "MESSAGE_KIND_IMAGE";
  const picture = !over && !broken && (thumbnailUrl || (image && attachmentUrl));
  const Mark = image ? ImageOff : (marks[kind] ?? FileText);
  const facts = [bytes(a.size), a.durationMs ? length(a.durationMs) : ""].filter(Boolean).join(" · ");
  const name = a.name || t(image ? "messages.image" : "messages.file");
  const link = !over && attachmentUrl;
  return (
    <div className="flex flex-col items-start gap-1.5">
      {picture && (
        <a href={attachmentUrl || picture} target="_blank" rel="noreferrer" className="rounded-lg outline-ring focus-visible:outline-2 focus-visible:outline-offset-2">
          <img src={picture} alt={t("messages.picture", { name })} onError={() => setBroken(true)} className="max-h-72 max-w-full rounded-lg border bg-muted sm:max-w-sm" />
        </a>
      )}
      <span className="inline-flex max-w-full items-center gap-2 text-sm">
        {!picture && <Mark className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
        {link ? <a href={link} target="_blank" rel="noreferrer" className="truncate text-link">{name}</a> : <span className="truncate">{name}</span>}
        <span className="shrink-0 text-xs text-muted-foreground">{facts}</span>
      </span>
      {!link && <span className="text-xs text-muted-foreground">{t(over ? "messages.over" : "messages.noStorage")}</span>}
      {broken && link && <span className="text-xs text-muted-foreground">{t("messages.broken")}</span>}
      {a.caption && <p className="text-sm text-pretty [overflow-wrap:anywhere] whitespace-pre-wrap">{a.caption}</p>}
    </div>
  );
}
