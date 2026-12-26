import type { FieldPath, FieldValues, UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";

import { refusalOf } from "@/lib/refusal";

// useRefuse puts what lark does not take beside the field that it is about, and
// says whether that is all there is to say. fields names a form's fields by
// lark's names.
export function useRefuse<T extends FieldValues, R>(form: UseFormReturn<T, unknown, R>, fields: Record<string, FieldPath<T>>) {
  const { t } = useTranslation();
  return (error: Error): boolean => {
    const refusal = refusalOf(error);
    const name = refusal && fields[refusal.field];
    if (!name) return false;
    form.setError(name, { message: t(`settings.refusals.${refusal.key}` as "settings.refusals.other") });
    return refusal.key !== "other";
  };
}
