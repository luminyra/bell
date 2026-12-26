import { NotFound } from "@luminyra/console/not-found";
import type { RouterPlace } from "@luminyra/console/embed";
import { record, scrolls, withRecords } from "@luminyra/console/records";
import type { QueryClient } from "@tanstack/react-query";
import { type AnyRouter, createRootRouteWithContext, createRoute, createRouter, lazyRouteComponent, redirect } from "@tanstack/react-router";
import { z } from "zod";

import { AuthenticatedLayout } from "@/components/layout/authenticated-layout";
import type { Session } from "@/context/session";
import { channels, deliveryStates, notificationStates } from "@/lib/api";

interface RouterContext {
  session: Session;
  queryClient: QueryClient;
}

// What a page shows is in its URL, so that a reload, Back and a link keep
// it. The exception is the recipient searched for, which is personal.
const text = z.string().optional().catch(undefined);
const day = z.string().regex(/^\d{4}-\d{2}-\d{2}$/).optional().catch(undefined);

// Routes live in the URL's hash, so any static host serves one file for
// every page and a reload never reaches the API's paths. Each page is its
// own chunk, loaded when the page is first opened.
const root = createRootRouteWithContext<RouterContext>()({ component: AuthenticatedLayout, notFoundComponent: NotFound });
const getParentRoute = () => root;

const notifications = createRoute({
  getParentRoute,
  path: "/apps/$app/notifications",
  validateSearch: z.object({
    template: text,
    state: z.enum(notificationStates).optional().catch(undefined),
    channel: z.enum(channels).optional().catch(undefined),
    delivery: z.enum(deliveryStates).optional().catch(undefined),
    from: day,
    to: day,
  }),
  component: withRecords(lazyRouteComponent(() => import("@/features/notifications"), "Notifications")),
});

const templates = createRoute({ getParentRoute, path: "/apps/$app/templates", component: withRecords(lazyRouteComponent(() => import("@/features/templates"), "Templates")) });

const channelsRoute = createRoute({ getParentRoute, path: "/apps/$app/channels", component: withRecords(lazyRouteComponent(() => import("@/features/channels"), "Channels")) });

const routeTree = root.addChildren([
  createRoute({
    getParentRoute,
    path: "/",
    validateSearch: z.object({ app: text, hours: z.union([z.literal(168), z.literal(720)]).optional().catch(undefined) }),
    component: lazyRouteComponent(() => import("@/features/overview"), "Overview"),
  }),
  createRoute({ getParentRoute, path: "/todos", component: lazyRouteComponent(() => import("@/features/todos"), "Todos") }),
  createRoute({
    getParentRoute,
    path: "/audit",
    validateSearch: z.object({ app: text, actor: text, action: text, resource: text, from: day, to: day }),
    component: lazyRouteComponent(() => import("@/features/audit"), "Audit"),
  }),
  createRoute({
    getParentRoute,
    path: "/apps/$app",
    beforeLoad: ({ params }) => {
      throw redirect({ to: "/apps/$app/notifications", params, replace: true });
    },
  }),
  notifications.addChildren([
    createRoute({ getParentRoute: () => notifications, path: "$id", ...record(lazyRouteComponent(() => import("@/features/notifications/notification-detail"), "NotificationDetail")) }),
  ]),
  templates.addChildren([
    createRoute({
      getParentRoute: () => templates,
      path: "$name",
      validateSearch: z.object({ tab: z.literal("versions").optional().catch(undefined) }),
      ...record(lazyRouteComponent(() => import("@/features/templates/template-detail"), "TemplateDetail")),
    }),
  ]),
  channelsRoute.addChildren([
    createRoute({ getParentRoute: () => channelsRoute, path: "$channel", ...record(lazyRouteComponent(() => import("@/features/channels/channel-detail"), "ChannelDetail")) }),
  ]),
  createRoute({ getParentRoute, path: "/apps/$app/settings", component: lazyRouteComponent(() => import("@/features/app-settings"), "AppSettingsPage") }),
  createRoute({
    getParentRoute,
    path: "/apps/$app/preferences",
    validateSearch: z.object({ user: text }),
    component: lazyRouteComponent(() => import("@/features/preferences"), "Preferences"),
  }),
]);

// makeRouter makes the router of these pages, for a history and the part of the
// address before them.
export const makeRouter = (at: RouterPlace) => {
  const router = createRouter({
    routeTree,
    ...at,
    // Whoever renders the router passes the session and query client.
    context: { session: undefined!, queryClient: undefined! },
    defaultPreload: "intent",
    scrollRestoration: scrolls((): AnyRouter => router),
  });
  return router;
};

export type Router = ReturnType<typeof makeRouter>;

declare module "@tanstack/react-router" {
  interface Register {
    router: Router;
  }
}
