import { useHost } from "@luminyra/console/embed";
import { useLocation } from "@tanstack/react-router";

import { useApps } from "@/hooks/use-apps";
import type { App } from "@/lib/api";

const storageKey = "bell.app";

// useCurrentApp is the app whose pages the sidebar lists: the one whose
// page is open, else the one opened last in this browser, else the first. In a
// unified console it is the one picked there, or none.
export function useCurrentApp(): App | undefined {
  const host = useHost();
  const pathname = useLocation({ select: (l) => l.pathname });
  const apps = useApps().data ?? [];
  if (host) return apps.find((a) => a.appId === host.app);
  const open = /^\/apps\/([^/]+)/.exec(pathname)?.[1];
  const current = open === undefined ? undefined : apps.find((a) => a.appId === decodeURIComponent(open));
  if (current) localStorage.setItem(storageKey, current.appId);
  return current ?? apps.find((a) => a.appId === localStorage.getItem(storageKey)) ?? apps[0];
}
