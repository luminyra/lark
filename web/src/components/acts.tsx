import { zodResolver } from "@hookform/resolvers/zod";
import { DateTimePicker } from "@luminyra/console/date-picker";
import { FormField } from "@luminyra/console/form-field";
import { Segmented } from "@luminyra/console/segmented";
import { Textarea } from "@luminyra/console/ui/textarea";
import { cn } from "cn";
import type { LucideIcon } from "lucide-react";
import { type ReactElement, type ReactNode, useState } from "react";
import { type Control, type FieldPath, type FieldValues, useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { FormDialog } from "@/components/form-dialog";
import { moment, toDay } from "@/lib/format";
import { addUntil, type Length, lengths, reason, silenceFields, untilOf } from "@/lib/schemas";

// The parts of the dialogs in which an operator changes something: what will
// happen, for how long, and why.

export interface Effect {
  icon: LucideIcon;
  text: ReactNode;
  // bad marks what cannot be undone.
  bad?: boolean;
}

// Effects lists what an action does, before it is done; plain where it stands
// in a box already.
export function Effects({ items, plain }: { items: Effect[]; plain?: boolean }) {
  return (
    <ul className={cn("flex flex-col gap-2.5 text-sm", !plain && "rounded-xl bg-muted p-4")}>
      {items.map(({ icon: Icon, text, bad }, i) => (
        <li key={i} className="flex items-start gap-3">
          <Icon className={cn("mt-0.5 size-4 shrink-0", bad ? "text-destructive" : "text-muted-foreground")} aria-hidden="true" />
          <span className="min-w-0 text-pretty break-words">{text}</span>
        </li>
      ))}
    </ul>
  );
}

// ReasonField asks why, which the audit log keeps.
export function ReasonField<T extends FieldValues, R>({ control }: { control: Control<T, unknown, R> }) {
  const { t } = useTranslation();
  return (
    <FormField control={control} name={"reason" as FieldPath<T>} label={t("common.reason")} description={t("common.reasonHint")}>
      {(field) => <Textarea {...field} rows={3} maxLength={500} />}
    </FormField>
  );
}

// LengthField asks for how long someone is silenced, and says until when that
// is.
export function LengthField<T extends FieldValues, R>({ control }: { control: Control<T, unknown, R> }) {
  const { t } = useTranslation();
  const [length, at] = useWatch({ control, name: ["length", "at"] as FieldPath<T>[] }) as unknown as [Length, string];
  const until = untilOf({ length, at });
  return (
    <div className="flex flex-col gap-3">
      <FormField control={control} name={"length" as FieldPath<T>} label={t("silence.length")} description={length !== "other" && until ? t("silence.until", { time: moment(until) }) : undefined}>
        {(field) => <Segmented className="w-full [&>button]:min-w-0 [&>button]:flex-1 [&>button]:px-1" label={t("silence.length")} value={field.value} onChange={field.onChange} items={lengths.map((value) => ({ value, label: value === "other" ? t("silence.other") : t("silence.days", { count: Number(value) }) }))} />}
      </FormField>
      {length === "other" && (
        <FormField control={control} name={"at" as FieldPath<T>} label={t("silence.end")}>
          {(field) => <DateTimePicker id={field.id} value={field.value} onChange={field.onChange} onBlur={field.onBlur} aria-invalid={field["aria-invalid"]} aria-describedby={field["aria-describedby"]} aria-label={t("silence.end")} min={toDay(new Date())} />}
        </FormField>
      )}
    </div>
  );
}

interface ActProps {
  trigger?: ReactElement;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  title: string;
  effects: Effect[];
  confirm: string;
  done: string;
  destructive?: boolean;
}

const why = z.object({ reason });

// ReasonDialog does one thing, for a reason: it says what will happen, and its
// button is named after it.
export function ReasonDialog({ trigger, open: controlled, onOpenChange, title, effects, confirm, done, destructive, onSubmit }: ActProps & { onSubmit: (reason: string) => Promise<unknown> }) {
  const [own, setOwn] = useState(false);
  const form = useForm({ resolver: zodResolver(why), defaultValues: { reason: "" } });
  return (
    <FormDialog
      form={form}
      trigger={trigger}
      open={controlled ?? own}
      onOpenChange={(next) => {
        if (next) form.reset();
        setOwn(next);
        onOpenChange?.(next);
      }}
      title={title}
      submitLabel={confirm}
      done={done}
      destructive={destructive}
      onSubmit={(v) => onSubmit(v.reason)}
    >
      <Effects items={effects} />
      <ReasonField control={form.control} />
    </FormDialog>
  );
}

const until = z.object({ ...silenceFields, reason }).transform(addUntil);

// SilenceDialog silences someone until a time, for a reason.
export function SilenceDialog({ open, onOpenChange, title, effects, confirm, done, onSubmit }: Omit<ActProps, "trigger" | "destructive"> & { onSubmit: (v: { until: string; reason: string }) => Promise<unknown> }) {
  const form = useForm({ resolver: zodResolver(until), defaultValues: { length: "7" as Length, at: "", reason: "" } });
  return (
    <FormDialog form={form} open={!!open} onOpenChange={(next) => onOpenChange?.(next)} title={title} submitLabel={confirm} done={done} onSubmit={(v) => onSubmit({ until: v.until, reason: v.reason })}>
      <Effects items={effects} />
      <LengthField control={form.control} />
      <ReasonField control={form.control} />
    </FormDialog>
  );
}
