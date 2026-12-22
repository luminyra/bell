// The dates and numbers follow the console's language, which i18n.ts sets.
let locale: string | undefined;

export function setLocale(l: string) {
  locale = l;
}

export function time(v: string | undefined): string {
  if (!v) return "—";
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? v : d.toLocaleString(locale);
}

export function relative(v: string | undefined, now = Date.now()): string {
  if (!v) return "—";
  const s = Math.round((new Date(v).getTime() - now) / 1000);
  const abs = Math.abs(s);
  const fmt = new Intl.RelativeTimeFormat(locale, { numeric: "auto" });
  if (abs < 60) return fmt.format(s, "second");
  if (abs < 3600) return fmt.format(Math.round(s / 60), "minute");
  if (abs < 86400) return fmt.format(Math.round(s / 3600), "hour");
  return fmt.format(Math.round(s / 86400), "day");
}

// when writes a moment briefly: the time today, else the date and time,
// with the year only when it differs.
export function when(v: string | undefined, now = new Date()): string {
  if (!v) return "—";
  const d = new Date(v);
  if (Number.isNaN(d.getTime())) return v;
  const sameDay = d.toDateString() === now.toDateString();
  if (sameDay) return d.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  return d.toLocaleString(locale, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    ...(d.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }),
  });
}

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

export const count = (n: number) => n.toLocaleString(locale);

// languageName names a locale, such as zh-CN, in the console's language.
export function languageName(tag: string): string {
  try {
    return new Intl.DisplayNames(locale, { type: "language" }).of(tag) ?? tag;
  } catch {
    return tag;
  }
}

// duration words a span of time in its largest whole unit, such as 1 hour.
export function duration(seconds: number): string {
  const [unit, size] = seconds % 86400 === 0 ? (["day", 86400] as const) : seconds % 3600 === 0 ? (["hour", 3600] as const) : seconds % 60 === 0 ? (["minute", 60] as const) : (["second", 1] as const);
  return new Intl.NumberFormat(locale, { style: "unit", unit, unitDisplay: "long" }).format(seconds / size);
}
