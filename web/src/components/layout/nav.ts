import { Bell, FileText, LayoutDashboard, ListTodo, type LucideIcon, RadioTower, ScrollText, Settings2, SlidersHorizontal } from "lucide-react";

export type Page = "overview" | "todos" | "audit" | "notifications" | "templates" | "channels" | "preferences" | "settings";

export interface NavItem {
  path: string;
  label: Page;
  icon: LucideIcon;
}

export interface NavGroup {
  title?: "app";
  items: NavItem[];
}

// The pages of one app, under /apps/<id>.
const appPages: [string, Page, LucideIcon][] = [
  ["notifications", "notifications", Bell],
  ["templates", "templates", FileText],
  ["channels", "channels", RadioTower],
  ["preferences", "preferences", SlidersHorizontal],
  ["settings", "settings", Settings2],
];

// nav lists the console's pages: those about every app, and those of the
// current app if there is one.
export function nav(app?: string): NavGroup[] {
  return [
    {
      items: [
        { path: "/", label: "overview", icon: LayoutDashboard },
        { path: "/todos", label: "todos", icon: ListTodo },
        { path: "/audit", label: "audit", icon: ScrollText },
      ],
    },
    ...(app ? [{ title: "app" as const, items: appPages.map(([path, label, icon]) => ({ path: `/apps/${encodeURIComponent(app)}/${path}`, label, icon })) }] : []),
  ];
}

// within says whether a page is an item's own or one below it.
export function within(pathname: string, path: string): boolean {
  if (path === "/") return pathname === path;
  return pathname === path || pathname.startsWith(`${path}/`);
}
