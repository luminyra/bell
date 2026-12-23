// Quiet hours are times of the day, HH:MM, in the user's time zone, and may
// run past midnight. minute is one as minutes of the day.
export function minute(time: string): number {
  const [h, m] = time.split(":").map(Number);
  return h * 60 + (m || 0);
}

// spansOf are the parts of a day, in minutes, that quiet hours cover: two when
// they run past midnight.
export function spansOf(start: string, end: string): [number, number][] {
  const [a, b] = [minute(start), minute(end)];
  if (a === b) return [];
  return a < b ? [[a, b]] : [[0, b], [a, 1440]].filter(([x, y]) => y > x) as [number, number][];
}

// nowIn is the time of the day at a moment in a time zone; UTC where the
// browser does not know the zone.
export function nowIn(zone: string, at = new Date()): string {
  const format = (timeZone: string) => new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).format(at);
  try {
    return format(zone || "UTC");
  } catch {
    return format("UTC");
  }
}

export const isQuiet = (start: string, end: string, now: string) => spansOf(start, end).some(([a, b]) => minute(now) >= a && minute(now) < b);
