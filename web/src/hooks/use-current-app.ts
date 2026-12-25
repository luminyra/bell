import { useLocation } from "@tanstack/react-router";

import { useApps } from "@/hooks/use-apps";
import type { App } from "@/lib/api";

const storageKey = "bell.app";

// useCurrentApp is the app whose pages the sidebar lists: the one whose
// page is open, else the one opened last in this browser, else the first.
export function useCurrentApp(): App | undefined {
  const pathname = useLocation({ select: (l) => l.pathname });
  const apps = useApps().data ?? [];
  const open = /^\/apps\/([^/]+)/.exec(pathname)?.[1];
  const current = open === undefined ? undefined : apps.find((a) => a.appId === decodeURIComponent(open));
  if (current) localStorage.setItem(storageKey, current.appId);
  return current ?? apps.find((a) => a.appId === localStorage.getItem(storageKey)) ?? apps[0];
}
