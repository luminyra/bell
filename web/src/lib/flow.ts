import type { Channel, Delivery, NotificationView } from "./api";

// Where notifications went, for the overview's flow: from what happened,
// through the template that words it and the channel it took, to how that
// ended. It counts deliveries, so that the bands are as wide on one side of a
// node as on the other; a notification that no channel was chosen for counts
// once.

// Result is how a way ended: "sent", "pending", or "notSent:" and "failed:"
// with bell's reason.
export type Result = "sent" | "pending" | `notSent:${string}` | `failed:${string}`;

export interface Way {
  app: string;
  event: string;
  template: string;
  // channel is empty when none was chosen.
  channel: Channel | "";
  result: Result;
  count: number;
}

// What ward, till, coffer, lark and murmur report to bell themselves, each with
// a template of its own; those of coffer.todo, lark.todo and murmur.todo reword
// the inbox items of a request or a report once it is settled. The rest an app's backend asks for.
export const events = ["till.payment.receipt", "till.refund.succeeded", "till.invoice.payment_failed", "till.subscription.trial_ending", "till.subscription.canceled", "coffer.approval.requested", "coffer.approval.approved", "coffer.approval.denied", "coffer.approval.expired", "coffer.approval.unused", "coffer.todo.approved", "coffer.todo.denied", "coffer.todo.expired", "coffer.todo.superseded", "coffer.todo.canceled", "coffer.todo.withdrawn", "lark.report.created", "lark.todo.dismissed", "lark.todo.upheld", "lark.todo.withdrawn", "murmur.report.post", "murmur.report.comment", "murmur.todo.dismissed", "murmur.todo.upheld", "murmur.todo.canceled", "murmur.todo.withdrawn", "ward.sms.code", "ward.sms.notice"] as const;
export type BuiltIn = (typeof events)[number];
export const isBuiltIn = (name: string): name is BuiltIn => (events as readonly string[]).includes(name);

// eventOf names what a notification came of: one of events, or "app:" and the
// app whose backend asked for it.
export const eventOf = (app: string, template: string) => (isBuiltIn(template) ? template : `app:${app}`);

export function resultOf(d: Pick<Delivery, "state" | "reason">): Result {
  switch (d.state) {
    case "DELIVERY_STATE_SENT":
    case "DELIVERY_STATE_DELIVERED":
      return "sent";
    case "DELIVERY_STATE_PENDING":
      return "pending";
    case "DELIVERY_STATE_FAILED":
      return `failed:${d.reason ?? ""}`;
    case "DELIVERY_STATE_THROTTLED":
      return `notSent:${d.reason || "rate_limited"}`;
    case "DELIVERY_STATE_EXPIRED":
      return `notSent:${d.reason || "expired"}`;
    default:
      return `notSent:${d.reason ?? ""}`;
  }
}

// ways adds up the deliveries that went the same way, the most first.
export function ways(views: NotificationView[]): Way[] {
  const out = new Map<string, Way>();
  const add = (app: string, template: string, channel: Way["channel"], result: Result) => {
    const key = [app, template, channel, result].join("\n");
    const at = out.get(key);
    if (at) at.count++;
    else out.set(key, { app, event: eventOf(app, template), template, channel, result, count: 1 });
  };
  for (const { appId, notification: n } of views) {
    if (n.deliveries?.length) for (const d of n.deliveries) add(appId, n.template, d.channel, resultOf(d));
    else add(appId, n.template, "", n.state === "NOTIFICATION_STATE_FAILED" ? "failed:unplanned" : "pending");
  }
  return [...out.values()].sort((a, b) => b.count - a.count);
}

export type Column = "event" | "template" | "channel" | "result";
export const flowColumns = ["event", "template", "channel", "result"] as const satisfies Column[];

export interface Place {
  id: string;
  column: number;
  // key is what the column calls it; rest marks the templates that are too
  // few of each to draw.
  key: string;
  count: number;
  failed: number;
  notSent: number;
  // apps are those it belongs to, with how many of its deliveries are theirs.
  apps: Map<string, number>;
}

export interface Band {
  from: string;
  to: string;
  channel: Way["channel"] | null;
  count: number;
  failed: number;
}

export const rest = "\u0000rest";

const failed = (r: Result) => r.startsWith("failed:");

// graph is the flow's nodes and bands. Beyond max templates the smallest are
// one node, and so are the events of those that an app asked for anyway.
export function graph(all: Way[], max = 10): { places: Place[]; bands: Band[]; total: number } {
  const size = new Map<string, number>();
  for (const w of all) size.set(w.template, (size.get(w.template) ?? 0) + w.count);
  const ranked = [...size].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([k]) => k);
  const kept = new Set(ranked.length > max + 1 ? ranked.slice(0, max) : ranked);
  const places = new Map<string, Place>();
  const bands = new Map<string, Band>();
  for (const w of all) {
    const keys = [w.event, kept.has(w.template) ? w.template : rest, w.channel, w.result];
    const ids = keys.map((k, i) => `${flowColumns[i]} ${k}`);
    ids.forEach((id, column) => {
      const p = places.get(id) ?? { id, column, key: keys[column], count: 0, failed: 0, notSent: 0, apps: new Map() };
      p.count += w.count;
      if (failed(w.result)) p.failed += w.count;
      if (w.result.startsWith("notSent:")) p.notSent += w.count;
      p.apps.set(w.app, (p.apps.get(w.app) ?? 0) + w.count);
      places.set(id, p);
      if (!column) return;
      const from = ids[column - 1];
      const b = bands.get(`${from}\n${id}`) ?? { from, to: id, channel: column === 1 ? null : w.channel, count: 0, failed: 0 };
      b.count += w.count;
      if (failed(w.result)) b.failed += w.count;
      bands.set(`${from}\n${id}`, b);
    });
  }
  return { places: ordered([...places.values()], all), bands: [...bands.values()], total: all.reduce((n, w) => n + w.count, 0) };
}

const ends = (r: string) => (r === "sent" ? 0 : r === "pending" ? 1 : r.startsWith("notSent:") ? 2 : 3);

// ordered puts the busiest first, templates beside the events they are of,
// and results from sent to failed.
function ordered(places: Place[], all: Way[]): Place[] {
  const event = new Map(all.map((w) => [w.template, w.event]));
  const at = new Map(places.filter((p) => p.column === 0).sort((a, b) => b.count - a.count).map((p, i) => [p.key, i]));
  const rank = (p: Place) => (p.column === 0 ? at.get(p.key)! : p.column === 1 ? (p.key === rest ? places.length : (at.get(event.get(p.key)!) ?? 0)) : p.column === 3 ? ends(p.key) : p.key ? 0 : 1);
  return places.sort((a, b) => a.column - b.column || rank(a) - rank(b) || b.count - a.count);
}

// A band or a node is worth a look when a tenth of it failed, and more than
// once: one failure among a few says little of the way.
export const isFailing = (x: { count: number; failed: number }) => x.failed > 1 && x.failed / x.count >= 0.1;
