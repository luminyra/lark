import { z } from "zod";

import { i18n } from "./text.ts";

// The forms' schemas check what was typed and turn it into what the API
// takes. Their messages follow the console's language.

// reason is why an operator does something, for the audit log.
export const reason = z
  .string()
  .trim()
  .min(1, { error: () => i18n.t("forms.reason") })
  .max(500, { error: () => i18n.t("forms.tooLong", { max: 500 }) });

// required is text that may not be blank.
export const required = z.string().trim().min(1, { error: () => i18n.t("forms.required") });

// name is what an operator calls a key.
export const name = required.max(64, { error: () => i18n.t("forms.tooLong", { max: 64 }) });

// The usual lengths of a silence, in days; other is a time of one's own.
export const lengths = ["1", "7", "30", "other"] as const;
export type Length = (typeof lengths)[number];

// Silence is for how long someone is silenced, as a form holds it: at is a
// time where the operator is, YYYY-MM-DDTHH:MM, for other.
export interface Silence {
  length: Length;
  at: string;
}

export const silenceFields = { length: z.enum(lengths), at: z.string() };

// untilOf is when a silence that starts now ends, or null when that is no time
// to come.
export function untilOf({ length, at }: Silence, now = Date.now()): string | null {
  const end = length === "other" ? new Date(at || Number.NaN).getTime() : now + Number(length) * 86_400_000;
  return Number.isNaN(end) || end <= now ? null : new Date(end).toISOString();
}

// addUntil puts when the silence ends beside what else a form holds, once: what
// the operator is told is what is sent.
export function addUntil<T extends Silence>(v: T, ctx: z.RefinementCtx): T & { until: string } {
  const until = untilOf(v);
  if (!until) ctx.addIssue({ code: "custom", path: ["at"], message: i18n.t("forms.later") });
  return { ...v, until: until ?? "" };
}

// Settlement is what an operator decided about a report, as the API takes it.
export interface Settlement {
  dismiss?: boolean;
  recall?: boolean;
  silenceUserIds?: string[];
  silenceUntil?: string;
  reason: string;
}

// settle is what an operator decides about a report: to dismiss it, or to act
// on it by recalling its messages, silencing some of those it is against, or
// both.
export const settle = z
  .object({ act: z.boolean(), recall: z.boolean(), silence: z.array(z.string()), ...silenceFields, reason })
  .transform((v, ctx): Settlement => {
    if (!v.act) return { dismiss: true, reason: v.reason };
    if (!v.recall && !v.silence.length) {
      ctx.addIssue({ code: "custom", path: ["recall"], message: i18n.t("forms.act") });
      return z.NEVER;
    }
    const until = v.silence.length ? addUntil(v, ctx).until : "";
    return { ...(v.recall && { recall: true }), ...(until && { silenceUserIds: v.silence, silenceUntil: until }), reason: v.reason };
  });
