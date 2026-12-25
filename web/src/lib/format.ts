import { localeOf } from "@luminyra/console/lib/format";

export { formatIn, relative, time, when } from "@luminyra/console/lib/format";

// fromDay is the start of a day, YYYY-MM-DD, where the operator is, and
// toDay the day of a moment.
export function fromDay(day: string): Date {
  const [y, m, d] = day.split("-").map(Number);
  return new Date(y, m - 1, d);
}

export function toDay(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

// span is the time from the start of one day to the end of another, as the
// API takes it: since and, not included, until.
export function span(from: string | undefined, to: string | undefined): { since?: string; until?: string } {
  const out: { since?: string; until?: string } = {};
  if (from) out.since = fromDay(from).toISOString();
  if (to) {
    const end = fromDay(to);
    end.setDate(end.getDate() + 1);
    out.until = end.toISOString();
  }
  return out;
}

// int reads a 64-bit number of the API, a string that is left out when zero.
export const int = (v: string | number | undefined) => Number(v ?? 0);

// share writes a part of a whole. Only all of it is 100%.
export const share = (v: number | undefined) => (v === undefined ? "—" : v === 1 ? "100%" : `${(Math.floor(v * 1000) / 10).toFixed(1)}%`);

export const count = (n: number) => n.toLocaleString(localeOf());

// languageName names a locale, such as zh-CN, in the console's language.
export function languageName(tag: string): string {
  try {
    return new Intl.DisplayNames(localeOf(), { type: "language" }).of(tag) ?? tag;
  } catch {
    return tag;
  }
}

// duration words a span of time in its largest whole unit, such as 1 hour.
export function duration(seconds: number): string {
  const [unit, size] = seconds % 86400 === 0 ? (["day", 86400] as const) : seconds % 3600 === 0 ? (["hour", 3600] as const) : seconds % 60 === 0 ? (["minute", 60] as const) : (["second", 1] as const);
  return new Intl.NumberFormat(localeOf(), { style: "unit", unit, unitDisplay: "long" }).format(seconds / size);
}

// slotTime writes when a slot of a chart starts: the time, with the day where
// the chart spans several.
export const slotTime = (since: string, day: boolean) => new Intl.DateTimeFormat(localeOf(), { ...(day && { month: "numeric", day: "numeric" }), hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(new Date(since));
