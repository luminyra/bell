import type { Channel, DeliveryState, NotificationState } from "./api";
import { span } from "./format.ts";

// NotificationFilter is a search as the page holds it: days where the API
// has moments, and empty for what is not asked. A type, not an interface,
// so that it can be a page's search in the URL.
export type NotificationFilter = {
  template?: string;
  state?: NotificationState;
  channel?: Channel;
  delivery?: DeliveryState;
  from?: string;
  to?: string;
  recipient?: string;
};

export const notificationSearch = (app: string, f: NotificationFilter) => ({
  appId: app,
  ...(f.recipient ? { recipient: f.recipient } : {}),
  ...(f.template ? { template: f.template } : {}),
  ...(f.state ? { state: `NOTIFICATION_STATE_${f.state}` } : {}),
  ...(f.channel ? { channel: f.channel } : {}),
  ...(f.delivery ? { deliveryState: `DELIVERY_STATE_${f.delivery}` } : {}),
  ...span(f.from, f.to),
});

export type AuditFilter = {
  app?: string;
  actor?: string;
  action?: string;
  resource?: string;
  from?: string;
  to?: string;
};

export const auditSearch = (f: AuditFilter) => ({ appId: f.app, actorId: f.actor, action: f.action, resourceId: f.resource, ...span(f.from, f.to) });

export const active = (f: object) => Object.values(f).some(Boolean);
