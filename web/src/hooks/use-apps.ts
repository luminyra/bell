import { useAppProfiles } from "@luminyra/console/lib/apps";
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";

import { useSession } from "@/context/session";
import type { App } from "@/lib/api";
import { appsQuery } from "@/lib/queries";

// useApps is bell's apps under the names, and with the icons, that they have
// at ward. An app that ward does not know, or while ward is out of reach, has
// the name that bell has of it, which is its ID at worst.
export function useApps() {
  const { config } = useSession();
  const { data, error, isPending } = useQuery(appsQuery);
  const ids = useMemo(() => (data ?? []).map((a) => a.appId), [data]);
  const profiles = useAppProfiles(config.issuer, ids);
  const apps = useMemo(
    () =>
      data?.map((a): App => {
        const known = profiles.get(a.appId);
        return known ? { ...a, name: known.name || a.name, iconUrl: known.icon_url } : a;
      }),
    [data, profiles],
  );
  return { data: apps, error, isPending };
}

// useApp is one of the apps, by its ID.
export function useApp(id: string): App | undefined {
  return useApps().data?.find((a) => a.appId === id);
}

// markOf is how AppMark draws an app.
export const markOf = (a: App) => ({ id: a.appId, name: a.name, icon: a.iconUrl });
