// A span of time as somebody types it: a number and its unit. lark counts them
// in seconds.

export const units = { second: 1, minute: 60, hour: 3600, day: 86_400 } as const;
export type Unit = keyof typeof units;

export interface Span {
  n: string;
  unit: Unit;
}

// longest is the longest time that lark takes: ten years.
export const longest = 3650 * units.day;

// spanOf writes seconds in the largest unit that is whole.
export function spanOf(seconds: number): Span {
  const unit = (["day", "hour", "minute"] as const).find((u) => seconds > 0 && seconds % units[u] === 0) ?? "second";
  return { n: String(seconds / units[unit]), unit };
}

// secondsOf reads what was typed, or is null when that is no time from one
// second to ten years.
export function secondsOf({ n, unit }: Span): number | null {
  const seconds = /^\d{1,9}$/.test(n.trim()) ? Number(n) * units[unit] : 0;
  return seconds > 0 && seconds <= longest ? seconds : null;
}
