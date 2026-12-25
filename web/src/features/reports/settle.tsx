import { zodResolver } from "@hookform/resolvers/zod";
import { CheckList } from "@luminyra/console/check-list";
import { FormField } from "@luminyra/console/form-field";
import { Button } from "@luminyra/console/ui/button";
import { Archive, ArchiveX, Ban, Gavel, Lock, MicOff, ScrollText, Undo2 } from "lucide-react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";

import { type Effect, Effects, LengthField, ReasonField } from "@/components/acts";
import { FormDialog } from "@/components/form-dialog";
import { nameOf } from "@/components/person";
import { isGroup } from "@/components/report-parts";
import { useDialog } from "@/hooks/use-dialog";
import { api, type Report, reportPath } from "@/lib/api";
import { moment } from "@/lib/format";
import { type Length, type Settlement, settle } from "@/lib/schemas";

// SettleButtons are the two ways to close an open report: there is nothing to
// do, or there is. The dialog outlives them: when somebody else was faster, the
// page behind it is read again, and the dialog still says so.
export function SettleButtons({ report, onSettled }: { report: Report; onSettled: (did: Settlement) => void }) {
  const { t } = useTranslation();
  const dialog = useDialog<"dismiss" | "act">();
  return (
    <>
      {report.state === "REPORT_STATE_OPEN" && (
        <>
          <Button variant="outline" onClick={() => dialog.show("dismiss")}>
            <ArchiveX />
            {t("settle.dismiss")}
          </Button>
          <Button onClick={() => dialog.show("act")}>
            <Gavel />
            {t("settle.act")}
          </Button>
        </>
      )}
      {dialog.what && <SettleDialog key={dialog.key} report={report} act={dialog.what === "act"} open={dialog.open} onOpenChange={dialog.onOpenChange} onSettled={onSettled} />}
    </>
  );
}

function SettleDialog({ report: r, act, open, onOpenChange, onSettled }: { report: Report; act: boolean; open: boolean; onOpenChange: (open: boolean) => void; onSettled: (did: Settlement) => void }) {
  const { t, i18n } = useTranslation();
  const group = isGroup(r);
  const users = (r.reportedUsers ?? []).map((u) => u.user);
  const messages = r.seqs?.length ?? 0;
  const form = useForm({ resolver: zodResolver(settle), defaultValues: { act, recall: act, silence: [] as string[], length: "7" as Length, at: "", reason: "" } });
  const silence = useWatch({ control: form.control, name: "silence" });
  const names = (ids: string[]) => new Intl.ListFormat(i18n.language).format(users.filter((u) => ids.includes(u.userId)).map(nameOf));
  // What the review says is what is sent: both read the form's own outcome.
  const effects = (v: Settlement): Effect[] => [
    ...(v.dismiss ? [{ icon: Ban, text: t("settle.effects.dismiss") }] : []),
    ...(v.recall ? [{ icon: Undo2, bad: true, text: t("settle.effects.recall", { count: messages }) }] : []),
    ...(v.silenceUserIds ? [{ icon: MicOff, text: t("settle.effects.silence", { names: names(v.silenceUserIds), group: r.groupName || r.conversationId, time: moment(v.silenceUntil) }) }] : []),
    { icon: Lock, text: t("settle.effects.once") },
    { icon: Archive, text: t("settle.effects.copy") },
    { icon: ScrollText, text: t("settle.effects.quiet") },
  ];
  const confirm = (v: Settlement) => t(v.dismiss ? "settle.dismiss" : v.recall && v.silenceUserIds ? "settle.confirmBoth" : v.recall ? "settle.confirmRecall" : "settle.confirmSilence");
  return (
    <FormDialog
      form={form}
      open={open}
      onOpenChange={onOpenChange}
      title={t(act ? "settle.actTitle" : "settle.dismissTitle")}
      description={t(act ? "settle.actHint" : "settle.dismissHint")}
      submitLabel={t("common.continue")}
      destructive={act}
      review={(v: Settlement) => ({ text: <Effects plain items={effects(v)} />, confirmLabel: confirm(v) })}
      done={t(act ? "settle.acted" : "settle.dismissed")}
      onSubmit={async (v: Settlement) => {
        await api.post<Report>(reportPath(r.appId, r.reportId, ":settle"), v);
        onSettled(v);
      }}
    >
      {act && (
        <>
          <FormField control={form.control} name="recall" label={t("settle.messages")}>
            {(field) => <CheckList items={[{ value: "recall", label: t("settle.recall", { count: messages }), hint: t("settle.recallHint") }]} value={field.value ? ["recall"] : []} onChange={(v) => field.onChange(v.length > 0)} />}
          </FormField>
          {group && users.length > 0 && (
            <FormField control={form.control} name="silence" label={t("settle.people")}>
              {(field) => <CheckList items={users.map((u) => ({ value: u.userId, label: t("settle.silence", { name: nameOf(u) }), hint: t("settle.silenceHint") }))} value={field.value} onChange={field.onChange} />}
            </FormField>
          )}
          {silence.length > 0 && <LengthField control={form.control} />}
        </>
      )}
      <ReasonField control={form.control} />
    </FormDialog>
  );
}
