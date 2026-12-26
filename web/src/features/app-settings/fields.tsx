import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Switch } from "@luminyra/console/ui/switch";
import { type ReactNode, useId } from "react";
import { useTranslation } from "react-i18next";

import type { Limit, Mistake } from "@/lib/rules";
import { type Span, type Unit, units } from "@/lib/span";

// The fields of the settings of an app. Each says what it does for the people
// who use the app, and what is wrong with what was typed.

interface Named {
  label: string;
  hint?: ReactNode;
}

interface Control {
  id: string;
  "aria-invalid": boolean;
  "aria-describedby": string | undefined;
}

// Labelled lays a field out as FormField does, for a form that keeps its own
// values.
export function Labelled({ label, hint, wrong, optional, children }: Named & { wrong?: ReactNode; optional?: boolean; children: (control: Control) => ReactNode }) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <Field data-invalid={!!wrong}>
      <FieldLabel htmlFor={id}>
        {label}
        {optional && <span className="font-normal text-muted-foreground">{t("settings.optional")}</span>}
      </FieldLabel>
      {children({ id, "aria-invalid": !!wrong, "aria-describedby": [wrong && `${id}-error`, hint && `${id}-hint`].filter(Boolean).join(" ") || undefined })}
      {wrong && <FieldError id={`${id}-error`}>{wrong}</FieldError>}
      {hint && <FieldDescription id={`${id}-hint`}>{hint}</FieldDescription>}
    </Field>
  );
}

export function Toggle({ label, hint, checked, onChange }: Named & { checked: boolean; onChange: (on: boolean) => void }) {
  const id = useId();
  return (
    <Field orientation="horizontal" className="justify-between gap-6">
      <FieldContent>
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        {hint && <FieldDescription id={`${id}-hint`}>{hint}</FieldDescription>}
      </FieldContent>
      <Switch id={id} className="mt-0.5" aria-describedby={hint ? `${id}-hint` : undefined} checked={checked} onCheckedChange={onChange} />
    </Field>
  );
}

// useMistake words what is wrong with a field.
export function useMistake() {
  const { t } = useTranslation();
  return (m: Mistake | undefined) => m && t(`settings.mistakes.${m[0]}`, m[1] ?? {});
}

// number is what an input of a whole number has in common.
const number = { inputMode: "numeric", autoComplete: "off", className: "w-28! tabular-nums" } as const;

export function NumberField({ value, onChange, mistake, ...named }: Named & { value: string; onChange: (v: string) => void; mistake?: Mistake }) {
  const wording = useMistake();
  return <Labelled {...named} wrong={wording(mistake)}>{(control) => <Input {...control} {...number} value={value} onChange={(e) => onChange(e.target.value)} />}</Labelled>;
}

// LimitField is a number, or no limit.
export function LimitField({ value, onChange, mistake, ...named }: Named & { value: Limit; onChange: (v: Limit) => void; mistake?: Mistake }) {
  const { t } = useTranslation();
  const wording = useMistake();
  return (
    <Labelled {...named} wrong={wording(mistake)}>
      {(control) => (
        <div className="flex gap-2">
          <SelectDropdown id={value.none ? control.id : undefined} aria-label={value.none ? undefined : t("settings.limitOf", { label: named.label })} className="w-36" value={value.none ? "none" : "limit"} onChange={(v) => onChange({ ...value, none: v === "none" })} items={[{ value: "limit", label: t("settings.atMost") }, { value: "none", label: t("settings.noLimit") }]} />
          {!value.none && <Input {...control} {...number} value={value.n} onChange={(e) => onChange({ ...value, n: e.target.value })} />}
        </div>
      )}
    </Labelled>
  );
}

// SpanField is a time in the unit that suits it, or, where always is given,
// without an end.
export function SpanField<S extends Span & { always?: boolean }>({ value, onChange, mistake, ...named }: Named & { value: S; onChange: (v: S) => void; mistake?: Mistake }) {
  const { t } = useTranslation();
  const wording = useMistake();
  const always = value.always;
  return (
    <Labelled {...named} wrong={wording(mistake)}>
      {(control) => (
        <div className="flex gap-2">
          {!always && <Input {...control} {...number} value={value.n} onChange={(e) => onChange({ ...value, n: e.target.value })} />}
          <SelectDropdown
            id={always ? control.id : undefined}
            aria-label={always ? undefined : t("settings.unitOf", { label: named.label })}
            className="w-36"
            value={always ? "always" : value.unit}
            onChange={(v) => onChange(v === "always" ? { ...value, always: true } : { ...value, unit: v as Unit, ...(always !== undefined && { always: false }) })}
            items={[...(Object.keys(units) as Unit[]).map((u) => ({ value: u as string, label: t(`settings.units.${u}`) })), ...(always === undefined ? [] : [{ value: "always", label: t("settings.always") }])]}
          />
        </div>
      )}
    </Labelled>
  );
}
