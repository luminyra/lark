import { localeOf } from "@luminyra/console/lib/format";

import { spanOf } from "./span.ts";

export { relative, shortDay, time, when } from "@luminyra/console/lib/format";

// int reads a 64-bit number of the API that is counted with, never an ID.
export const int = (v: string | number | null | undefined) => Number(v ?? 0);

export const count = (n: number) => n.toLocaleString(localeOf());

// atLeast writes a number that lark counts only so far.
export const atLeast = (c: { value: number; more?: boolean } | null | undefined) => `${count(c?.value ?? 0)}${c?.more ? "+" : ""}`;

// fromDay is the start of a day, YYYY-MM-DD, where the operator is.
function fromDay(day: string, plus = 0): Date {
  const [y, m, d] = day.split("-").map(Number);
  return new Date(y, m - 1, d + plus);
}

export function toDay(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

// span is the time from the start of one day to the end of another, as the
// API takes it: since and, not included, until.
export function span(from: string | undefined, to: string | undefined): { since?: string; until?: string } {
  return { ...(from && { since: fromDay(from).toISOString() }), ...(to && { until: fromDay(to, 1).toISOString() }) };
}

// moment writes a time to the minute, with its day and year: until when
// someone is silenced is never told without its day.
export function moment(v: string | null | undefined): string {
  if (!v) return "—";
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? v : d.toLocaleString(localeOf(), { year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
}

// bytes writes the size of a file.
export function bytes(size: string | number | undefined): string {
  const n = int(size);
  const [unit, by] = n >= 1024 ** 2 ? (["megabyte", 1024 ** 2] as const) : n >= 1024 ? (["kilobyte", 1024] as const) : (["byte", 1] as const);
  return new Intl.NumberFormat(localeOf(), { style: "unit", unit, unitDisplay: unit === "byte" ? "long" : "short", maximumFractionDigits: n >= 1024 ** 2 ? 1 : 0 }).format(n / by);
}

// duration words a span of time in its largest whole unit, such as 2 minutes.
export function duration(seconds: string | number | undefined): string {
  const { n, unit } = spanOf(int(seconds));
  return new Intl.NumberFormat(localeOf(), { style: "unit", unit, unitDisplay: "long" }).format(Number(n));
}

// length writes how long a recording is, as 1:05.
export function length(ms: number | undefined): string {
  const s = Math.round((ms ?? 0) / 1000);
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

// short is an ID in little room, where the whole of it is a hint: its start and
// its end, as IDs made at about the same time start alike.
export const short = (id: string) => (id.length > 18 ? `${id.slice(0, 8)}…${id.slice(-6)}` : id);
