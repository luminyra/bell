import type { Cursor } from "@luminyra/console/data-table/data-table";
import { infiniteQueryOptions, type QueryClient, queryOptions, useInfiniteQuery } from "@tanstack/react-query";

import { api, ApiError, type App, type AppKey, appPath, type AppSettings, type AuditEvent, type Channel, channelPath, type ChannelSettings, type ChannelStatus, type ChannelVersion, type ConfiguredTemplate, enc, type InboxItem, type MyNotices, type NotificationView, type Operator, operator, type Overview, type Preferences, type Template, templatePath, type TemplateVersion } from "@/lib/api";
import { type AuditFilter, auditSearch, type NotificationFilter, notificationSearch } from "@/lib/filters";
import { qk } from "@/lib/query-keys";

export const appsQuery = queryOptions({
  queryKey: qk.apps(),
  queryFn: () => api.get<{ apps?: App[] }>("apps").then((r) => r.apps ?? []),
  staleTime: 60_000,
});

// signedIn asks bell who signed in, and for the apps, which every page needs.
export async function signedIn(client: QueryClient): Promise<Operator> {
  const who = await operator();
  await client.fetchQuery(appsQuery);
  return who;
}

// bell's lists come in pages, each with the token of the next.
function pages<T>(key: readonly unknown[], read: (pageToken: string) => Promise<Record<string, unknown>>, name: string) {
  return infiniteQueryOptions({
    queryKey: key,
    queryFn: async ({ pageParam }) => {
      const r = await read(pageParam);
      return { items: (r[name] ?? []) as T[], next: String(r.nextPageToken ?? "") };
    },
    initialPageParam: "",
    getNextPageParam: (last) => last.next || undefined,
  });
}

const pageSize = 20;

export const todosQuery = pages<InboxItem>(qk.todos(), (pageToken) => api.get("inbox", { pageSize, pageToken }), "items");
// unreadQuery counts the operator's unread items, once a minute.
export const unreadQuery = queryOptions({ queryKey: qk.unread(), queryFn: () => api.get<{ unreadCount?: string }>("inbox", { pageSize: 1 }).then((r) => Number(r.unreadCount ?? 0)), refetchInterval: 60_000 });
export const noticesQuery = queryOptions({ queryKey: qk.notices(), queryFn: () => api.get<MyNotices>("inbox/notices") });

export const notificationsQuery = (app: string, filter: NotificationFilter) =>
  pages<NotificationView>(qk.notifications(app, filter), (pageToken) => api.post("notifications:search", { ...notificationSearch(app, filter), pageSize, pageToken }), "notifications");
// latestQuery is the newest few of what went to one user, for a glance at them.
export const latestQuery = (app: string, user: string) =>
  queryOptions({ queryKey: [...qk.notifications(app, { recipient: user }), "latest"], queryFn: () => api.post<{ notifications?: NotificationView[] }>("notifications:search", { ...notificationSearch(app, { recipient: user }), pageSize: 5 }).then((r) => r.notifications ?? []) });
export const versionsQuery = (app: string, name: string) => pages<TemplateVersion>(qk.versions(app, name), (pageToken) => api.get(templatePath(app, name, "/versions"), { pageSize, pageToken }), "versions");
export const auditQuery = (filter: AuditFilter) => pages<AuditEvent>(qk.audit(filter), (pageToken) => api.get("audit", { ...auditSearch(filter), pageSize, pageToken }), "events");

// templatesQuery reads all of an app's templates, 500 at most, to list them
// with those that come with bell.
export const templatesQuery = (app: string) =>
  queryOptions({
    queryKey: qk.templates(app),
    queryFn: async () => {
      const out: Template[] = [];
      for (let pageToken = ""; ; ) {
        const r = await api.get<{ templates?: Template[]; nextPageToken?: string }>(appPath(app, "/templates"), { pageSize: 100, pageToken });
        out.push(...(r.templates ?? []));
        if (!r.nextPageToken) return out;
        pageToken = r.nextPageToken;
      }
    },
  });

export const configuredQuery = queryOptions({ queryKey: qk.configured(), queryFn: () => api.get<{ templates?: ConfiguredTemplate[] }>("builtinTemplates").then((r) => r.templates ?? []), staleTime: 60_000 });

export const templateQuery = (app: string, name: string) => queryOptions({ queryKey: qk.template(app, name), queryFn: () => api.get<Template>(templatePath(app, name)) });
export const versionQuery = (app: string, name: string, version: number) =>
  queryOptions({ queryKey: qk.version(app, name, version), queryFn: () => api.get<TemplateVersion>(templatePath(app, name, `/versions/${version}`)), enabled: version > 0 });
export const overviewQuery = (app: string, hours: number) => queryOptions({ queryKey: qk.overview(app, hours), queryFn: () => api.get<Overview>("overview", { appId: app, hours }) });
export const channelsQuery = (app: string) => queryOptions({ queryKey: qk.channels(app), queryFn: () => api.get<{ channels?: ChannelStatus[] }>(appPath(app, "/channels")).then((r) => r.channels ?? []) });
// channelQuery is null for a channel that is not set up.
export const channelQuery = (app: string, channel: Channel) =>
  queryOptions({
    queryKey: qk.channel(app, channel),
    queryFn: () =>
      api.get<ChannelSettings>(channelPath(app, channel)).catch((e: unknown) => {
        if (e instanceof ApiError && e.reason === "BELL_UNKNOWN_CHANNEL") return null;
        throw e;
      }),
  });
export const channelVersionsQuery = (app: string, channel: Channel) => queryOptions({ queryKey: qk.channelVersions(app, channel), queryFn: () => api.get<{ versions?: ChannelVersion[] }>(channelPath(app, channel, "/versions")).then((r) => r.versions ?? []) });
export const appSettingsQuery = (app: string) => queryOptions({ queryKey: qk.appSettings(app), queryFn: () => api.get<AppSettings>(appPath(app)) });
export const appKeysQuery = (app: string) => queryOptions({ queryKey: qk.appKeys(app), queryFn: () => api.get<{ keys?: AppKey[] }>(appPath(app, "/keys")).then((r) => r.keys ?? []) });
export const notificationQuery = (id: string) => queryOptions({ queryKey: qk.notification(id), queryFn: () => api.get<NotificationView>(`notifications/${enc(id)}`) });
export const preferencesQuery = (app: string, user: string) => queryOptions({ queryKey: qk.preferences(app, user), queryFn: () => api.get<Preferences>(appPath(app, `/users/${enc(user)}/preferences`)), enabled: user !== "" });

// How many notifications the overview's flow is drawn from at most: the newest.
export const sampled = 500;

// recentQuery reads the newest notifications of a range, sampled at most, and
// says whether there are more.
export const recentQuery = (app: string, hours: number) =>
  queryOptions({
    queryKey: qk.recent(app, hours),
    queryFn: async () => {
      const since = new Date(Date.now() - hours * 3_600_000).toISOString();
      const views: NotificationView[] = [];
      for (let pageToken = ""; ; ) {
        const r = await api.post<{ notifications?: NotificationView[]; nextPageToken?: string }>("notifications:search", { appId: app, since, pageSize: 100, pageToken });
        views.push(...(r.notifications ?? []));
        if (!r.nextPageToken || views.length >= sampled) return { views, more: !!r.nextPageToken };
        pageToken = r.nextPageToken;
      }
    },
    staleTime: 60_000,
  });

// usePages reads such a list as a table's cursor.
export function usePages<T>(options: ReturnType<typeof pages<T>>): { cursor: Cursor<T>; error: Error | null; loading: boolean; refetch: () => unknown } {
  const q = useInfiniteQuery(options);
  return {
    cursor: { pages: q.data?.pages.map((p) => p.items) ?? [], hasMore: q.hasNextPage, loading: q.isFetching, load: () => q.fetchNextPage() },
    error: q.error,
    loading: q.isPending,
    refetch: () => q.refetch(),
  };
}
