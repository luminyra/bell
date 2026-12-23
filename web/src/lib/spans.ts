import type { Overview } from "./api";
import { int } from "./format.ts";

// bell counts deliveries from a moment on, not between two. What happened in
// a slot of time is the difference between the counts from its start and from
// its end.

export const ends = ["sent", "pending", "failed", "notSent"] as const;
export type End = (typeof ends)[number];
export type Sums = Record<End, number>;

// slotsOf are the hours to ask for, the shortest first, so that a range is
// eight, seven or ten slots.
export function slotsOf(hours: number): number[] {
  const [n, each] = hours === 24 ? [8, 3] : hours === 168 ? [7, 24] : [10, 72];
  return Array.from({ length: n }, (_, i) => (i + 1) * each);
}

export function sums(o: Overview | undefined): Sums {
  const out: Sums = { sent: 0, pending: 0, failed: 0, notSent: 0 };
  for (const c of o?.channels ?? []) for (const k of ends) out[k] += int(c[k]);
  return out;
}

// A count may have changed between two answers: what is not positive is none.
export const minus = (a: Sums, b: Sums): Sums => Object.fromEntries(ends.map((k) => [k, Math.max(0, a[k] - b[k])])) as Sums;

export interface Slot extends Sums {
  since: string;
}

// slots are the counts of each slot, the oldest first, of answers that each
// reach further back than the one before.
export function slots(answers: Overview[]): Slot[] {
  return answers.map((o, i) => ({ since: o.since, ...minus(sums(o), sums(answers[i - 1])) })).reverse();
}

// rate is the share of the deliveries that were tried and came to an end that
// were sent; undefined when there were none.
export const rate = (s: Pick<Sums, "sent" | "failed">) => (s.sent + s.failed ? s.sent / (s.sent + s.failed) : undefined);
