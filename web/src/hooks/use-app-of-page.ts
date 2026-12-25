import { useHost, useHostApp } from "@luminyra/console/embed";
import { useLocation, useNavigate, useParams, useSearch } from "@tanstack/react-router";

import { useApps } from "@/hooks/use-apps";

// The pages that show one app or every app, by app in their address.
const byApp = ["/", "/audit"];

// useAppOfPage ties the app of the open page to the one picked in the page
// this console is embedded in. The page is shown once they agree, and when bell
// serves that app. Where the console stands alone, always. As the switcher
// does, it stays on the same page of another app, or on its list when an item
// of it is open; with every app picked, there is the overview.
export function useAppOfPage(): { agreed: boolean; served: boolean } {
  const host = useHost();
  const apps = useApps().data;
  const pathname = useLocation({ select: (l) => l.pathname });
  const { app: of } = useParams({ strict: false });
  const { app: only } = useSearch({ strict: false });
  const navigate = useNavigate();
  const page = of ?? (byApp.includes(pathname) ? (only ?? "") : null);
  const agreed = useHostApp(page, (next) => {
    if (of && next) void navigate({ to: `/apps/${encodeURIComponent(next)}/${pathname.split("/")[3] ?? "notifications"}` as "/", replace: true });
    else void navigate({ to: of ? "/" : ".", search: (was: object) => ({ ...(of ? {} : was), app: next || undefined }), replace: true });
  });
  return { agreed, served: !host?.app || page === null || !apps || apps.some((a) => a.appId === host.app) };
}

// useHostSearch is what a link to a page takes along of the app picked in the
// host.
export function useHostSearch(): (path: string) => { app: string } | undefined {
  const app = useHost()?.app;
  return (path) => (app && byApp.includes(path) ? { app } : undefined);
}
