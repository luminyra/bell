import { useQuery } from "@tanstack/react-query";
import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import { Check, ChevronsUpDown } from "lucide-react";
import { motion } from "motion/react";
import { useTranslation } from "react-i18next";

import { AppMark } from "@/components/app-mark";
import { nav, within } from "@/components/layout/nav";
import { Logo } from "@/components/logo";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Sidebar, SidebarContent, SidebarGroup, SidebarGroupLabel, SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarRail, useSidebar } from "@/components/ui/sidebar";
import { useCurrentApp } from "@/hooks/use-current-app";
import type { App } from "@/lib/api";
import { appsQuery } from "@/lib/queries";

// Brand is bell's mark and name, linking home; compact drops the line
// under the name.
export function Brand({ compact }: { compact?: boolean }) {
  const { t } = useTranslation();
  return (
    <Link to="/" className="flex items-center gap-2.5 rounded-md outline-ring focus-visible:outline-2">
      <Logo className={compact ? "size-7 shrink-0" : "size-8 shrink-0"} />
      <span className="flex flex-col leading-none group-data-[collapsible=icon]:hidden">
        <span className="text-[17px] font-semibold tracking-tight">bell</span>
        {!compact && <span className="mt-1 text-xs text-muted-foreground">{t("nav.tagline")}</span>}
      </span>
    </Link>
  );
}

// AppSwitcher picks the app whose pages follow it. It stays on the same
// page of the other app, or on its list when an item of it is open.
function AppSwitcher({ current }: { current: App }) {
  const { t } = useTranslation();
  const { setOpenMobile } = useSidebar();
  const apps = useQuery(appsQuery).data ?? [];
  const navigate = useNavigate();
  const pathname = useLocation({ select: (l) => l.pathname });
  const page = /^\/apps\/[^/]+\/([^/]+)/.exec(pathname)?.[1] ?? "notifications";
  const open = (path: string) => {
    setOpenMobile(false);
    void navigate({ to: path as "/" });
  };
  return (
    <DropdownMenu>
      <DropdownMenuTrigger aria-label={t("nav.switchApp", { name: current.name })} className="mb-1.5 flex h-12 w-full items-center gap-3 rounded-xl bg-card px-2.5 shadow-soft text-left text-sm outline-ring transition-colors focus-visible:outline-2 group-data-[collapsible=icon]:mx-auto group-data-[collapsible=icon]:size-10 group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:px-0">
        <AppMark app={current} size="sm" />
        <span className="min-w-0 flex-1 truncate font-medium group-data-[collapsible=icon]:hidden">{current.name}</span>
        <ChevronsUpDown className="size-4 shrink-0 text-muted-foreground group-data-[collapsible=icon]:hidden" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="max-h-96 min-w-56">
        <DropdownMenuGroup>
          <DropdownMenuLabel>{t("nav.apps")}</DropdownMenuLabel>
          {apps.map((a) => (
            <DropdownMenuItem key={a.appId} onClick={() => open(`/apps/${encodeURIComponent(a.appId)}/${page}`)}>
              <AppMark app={a} size="xs" />
              <span className="truncate">{a.name}</span>
              {a.appId === current.appId && <Check className="ml-auto" />}
            </DropdownMenuItem>
          ))}
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function AppSidebar() {
  const { t } = useTranslation();
  const { setOpenMobile } = useSidebar();
  const app = useCurrentApp();
  const pathname = useLocation({ select: (l) => l.pathname });
  return (
    <Sidebar collapsible="icon">
      <SidebarHeader className="h-16 justify-center px-7 group-data-[collapsible=icon]:items-center group-data-[collapsible=icon]:px-0">
        <Brand />
      </SidebarHeader>
      <SidebarContent>
        {nav(app?.appId).map((group, i) => (
          <SidebarGroup key={group.title ?? i} className="px-4 py-1 group-data-[collapsible=icon]:px-0">
            {group.title && <SidebarGroupLabel className="mb-1 text-xs font-medium text-muted-foreground">{t(`nav.groups.${group.title}`)}</SidebarGroupLabel>}
            {group.title === "app" && app && <AppSwitcher current={app} />}
            <SidebarMenu className="gap-0.5 group-data-[collapsible=icon]:items-center">
              {group.items.map((item) => {
                const active = within(pathname, item.path);
                return (
                  <SidebarMenuItem key={item.label}>
                    {/* The selected page's tab slides to it from the last one. It sits
                        behind the button, which clips what overflows it. */}
                    {active && <motion.span layoutId="nav-active" className="absolute inset-0 rounded-lg bg-card shadow-soft group-data-[collapsible=icon]:inset-x-auto group-data-[collapsible=icon]:left-1/2 group-data-[collapsible=icon]:size-10 group-data-[collapsible=icon]:-translate-x-1/2" transition={{ type: "spring", bounce: 0.18, duration: 0.45 }} aria-hidden="true" />}
                    <SidebarMenuButton
                      isActive={active}
                      tooltip={t(`nav.pages.${item.label}`)}
                      className="h-9 gap-3 rounded-lg px-3 font-medium text-foreground/80 group-data-[collapsible=icon]:size-10! group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:p-0! relative z-1 transition-colors duration-200 hover:bg-card/60 hover:text-foreground data-active:bg-transparent data-active:font-medium data-active:text-brand-ink data-active:hover:bg-transparent [&_svg]:size-[1.125rem]! [&_svg]:transition-transform [&_svg]:duration-300 [&_svg]:ease-spring [&_svg]:text-muted-foreground hover:[&_svg]:text-foreground data-active:[&_svg]:text-brand-ink"
                      render={<Link to={item.path as "/"} onClick={() => setOpenMobile(false)} />}
                    >
                      <item.icon />
                      <span className="group-data-[collapsible=icon]:hidden">{t(`nav.pages.${item.label}`)}</span>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                );
              })}
            </SidebarMenu>
          </SidebarGroup>
        ))}
      </SidebarContent>
      <SidebarRail />
    </Sidebar>
  );
}
