import { AppMark } from "@luminyra/console/app-mark";
import { useHost } from "@luminyra/console/embed";
import { Sidebar, switcherTrigger } from "@luminyra/console/sidebar";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@luminyra/console/ui/dropdown-menu";
import { useSidebar } from "@luminyra/console/ui/sidebar";
import { useQuery } from "@tanstack/react-query";
import { useLocation, useNavigate } from "@tanstack/react-router";
import { Check, ChevronsUpDown, Plus } from "lucide-react";
import { lazy, Suspense, useState } from "react";
import { useTranslation } from "react-i18next";

import { nav, type Page, within } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { markOf, useApps } from "@/hooks/use-apps";
import { useHostSearch } from "@/hooks/use-app-of-page";
import { useCurrentApp } from "@/hooks/use-current-app";
import type { App } from "@/lib/api";
import { unreadQuery } from "@/lib/queries";

const AddApp = lazy(() => import("@/features/app-settings/add-app").then((m) => ({ default: m.AddApp })));

// AppSwitcher picks the app whose pages follow it. It stays on the same
// page of the other app, or on its list when an item of it is open.
function AppSwitcher({ current }: { current: App }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const { setOpenMobile } = useSidebar();
  const [adding, setAdding] = useState(false);
  const apps = useApps().data ?? [];
  const navigate = useNavigate();
  const pathname = useLocation({ select: (l) => l.pathname });
  const page = /^\/apps\/[^/]+\/([^/]+)/.exec(pathname)?.[1] ?? "notifications";
  const open = (path: string) => {
    setOpenMobile(false);
    void navigate({ to: path as "/" });
  };
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger aria-label={t("nav.switchApp", { name: current.name })} className={switcherTrigger}>
          <AppMark {...markOf(current)} size="sm" beside />
          <span className="min-w-0 flex-1 truncate font-medium group-data-[collapsible=icon]:hidden">{current.name}</span>
          <ChevronsUpDown className="size-4 shrink-0 text-sidebar-muted group-data-[collapsible=icon]:hidden" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="max-h-96 min-w-56">
          <DropdownMenuGroup>
            <DropdownMenuLabel>{t("nav.apps")}</DropdownMenuLabel>
            {apps.map((a) => (
              <DropdownMenuItem key={a.appId} onClick={() => open(`/apps/${encodeURIComponent(a.appId)}/${page}`)}>
                <AppMark {...markOf(a)} size="xs" beside />
                <span className="truncate">{a.name}</span>
                {a.appId === current.appId && <Check className="ml-auto" />}
              </DropdownMenuItem>
            ))}
          </DropdownMenuGroup>
          {me.admin && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem onClick={() => setAdding(true)}>
                <Plus />
                {t("appSettings.add")}
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {adding && (
        <Suspense>
          <AddApp onClose={() => setAdding(false)} />
        </Suspense>
      )}
    </>
  );
}

export function AppSidebar() {
  const { t } = useTranslation();
  const hosted = !!useHost();
  const search = useHostSearch();
  const app = useCurrentApp();
  const pathname = useLocation({ select: (l) => l.pathname });
  const unread = useQuery(unreadQuery).data ?? 0;
  const label = (page: Page) => (page === "todos" && unread > 0 ? `${t("nav.pages.todos")} (${unread})` : t(`nav.pages.${page}`));
  const groups = nav(app?.appId).map((group) => ({
    title: group.title && t(`nav.groups.${group.title}`),
    head: group.title === "app" && app && !hosted && <AppSwitcher current={app} />,
    items: group.items.map((item) => ({ to: item.path, search: search(item.path), label: label(item.label), icon: item.icon, active: within(pathname, item.path) })),
  }));
  return <Sidebar tagline={t("nav.tagline")} groups={groups} />;
}
