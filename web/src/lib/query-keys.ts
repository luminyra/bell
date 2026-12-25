import type { AuditFilter, NotificationFilter } from "./filters";

// qk names every query the console caches; each key starts with its own
// first segment and holds one shape of data.
export const qk = {
  config: () => ["config"] as const,
  wardCallback: () => ["ward-callback"] as const,
  me: (session: string) => ["me", session] as const,
  todos: () => ["todos"] as const,
  unread: () => ["todos-unread"] as const,
  notices: () => ["todos-notices"] as const,
  apps: () => ["apps"] as const,
  overview: (app: string, hours: number) => ["overview", app, hours] as const,
  recent: (app: string, hours: number) => ["recent", app, hours] as const,
  channels: (app: string) => ["channels", app] as const,
  channel: (app: string, channel: string) => ["channel", app, channel] as const,
  channelVersions: (app: string, channel: string) => ["channel-versions", app, channel] as const,
  appSettings: (app: string) => ["app-settings", app] as const,
  appKeys: (app: string) => ["app-keys", app] as const,
  notifications: (app: string, filter: NotificationFilter) => ["notifications", app, filter] as const,
  notification: (id: string) => ["notification", id] as const,
  configured: () => ["configured"] as const,
  templates: (app: string) => ["templates", app] as const,
  template: (app: string, name: string) => ["template", app, name] as const,
  versions: (app: string, name: string) => ["versions", app, name] as const,
  version: (app: string, name: string, version: number) => ["version", app, name, version] as const,
  preview: (app: string, name: string, body: unknown) => ["preview", app, name, body] as const,
  preferences: (app: string, user: string) => ["preferences", app, user] as const,
  audit: (filter: AuditFilter) => ["audit", filter] as const,
};
