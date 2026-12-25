import type { Count, Overview } from "./api";

// add sums numbers that lark counted only so far: with one of them cut short,
// so is the sum.
export const add = (counts: Count[]): Count => ({ value: counts.reduce((n, c) => n + c.value, 0), more: counts.some((c) => c.more) });

// today is how many messages were sent today, or undefined while an app's are
// not counted yet: a sum without them would be too low.
export function today(overviews: Overview[]): number | undefined {
  if (!overviews.length || overviews.some((o) => !o.messagesCountedUntil)) return undefined;
  return overviews.reduce((n, o) => n + Number(o.messages.at(-1)?.count ?? 0), 0);
}
