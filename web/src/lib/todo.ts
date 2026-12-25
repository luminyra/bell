import type { InboxItem } from "./api";

export type TodoState = "open" | "closed" | "expired";

// todoState is whether an item still waits. bell closes one whose time is over
// within a minute; until then the time itself says so.
export function todoState(i: Pick<InboxItem, "closeTime" | "expireTime">, now = Date.now()): TodoState {
  if (i.closeTime) return "closed";
  return i.expireTime && Date.parse(i.expireTime) <= now ? "expired" : "open";
}

// linkOf is the page where an item is dealt with, when it names one. Anything
// but a web address is none.
export function linkOf(i: Pick<InboxItem, "data">): string | undefined {
  const url = URL.parse(i.data?.url ?? "");
  return url && (url.protocol === "https:" || url.protocol === "http:") ? url.href : undefined;
}
