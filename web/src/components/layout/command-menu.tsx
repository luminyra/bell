import { AppMark } from "@luminyra/console/app-mark";
import { CommandPalette, PaletteGroup, PaletteRow } from "@luminyra/console/command-palette";
import { useHost } from "@luminyra/console/embed";
import type { CommandMenuProps } from "@luminyra/console/shell";
import { useQuery } from "@tanstack/react-query";
import { FileText } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { markOf, useApps } from "@/hooks/use-apps";
import { useHostSearch } from "@/hooks/use-app-of-page";
import { useCurrentApp } from "@/hooks/use-current-app";
import { enc } from "@/lib/api";
import { configuredQuery, templatesQuery } from "@/lib/queries";

// CommandMenu finds a page, an app or a template of the current app, and
// changes the console's preferences. A unified console has the apps itself.
export default function CommandMenu({ open, onOpenChange }: CommandMenuProps) {
  const { t } = useTranslation();
  const { signOut } = useSession();
  const hosted = !!useHost();
  const search = useHostSearch();
  const app = useCurrentApp();
  const apps = useApps().data ?? [];
  const [query, setQuery] = useState("");
  const typed = query.trim();
  const own = useQuery({ ...templatesQuery(app?.appId ?? ""), enabled: open && !!app }).data ?? [];
  const configured = useQuery({ ...configuredQuery, enabled: open }).data ?? [];
  const templates = [...new Set([...own, ...configured].map((x) => x.name))].sort();
  return (
    <CommandPalette open={open} onOpenChange={onOpenChange} query={query} onQueryChange={setQuery} tip={t("finder.tip")} onSignOut={signOut}>
      {typed && app && templates.length > 0 && (
        <PaletteGroup heading={t("finder.templatesOf", { name: app.name })}>
          {templates.map((name) => (
            <PaletteRow key={name} value={`template ${name}`} keywords={[name]} icon={FileText} title={name} sub={app.name} opens={{ title: name, sub: app.name, path: `/apps/${enc(app.appId)}/templates/${enc(name)}` }} />
          ))}
        </PaletteGroup>
      )}

      <PaletteGroup heading={t("finder.pages")}>
        {nav(app?.appId).flatMap((g) => g.items.map((item) => (
          <PaletteRow key={item.path} value={`page ${item.path}`} keywords={[t(`nav.pages.${item.label}`), item.label]} icon={item.icon} title={t(`nav.pages.${item.label}`)} sub={g.title === "app" ? app?.name : undefined} opens={{ path: item.path, search: search(item.path) }} />
        )))}
      </PaletteGroup>

      {!hosted && (
        <PaletteGroup heading={t("nav.apps")}>
          {apps.map((a) => (
            <PaletteRow key={a.appId} value={`app ${a.appId}`} keywords={[a.name, a.appId]} mark={<AppMark {...markOf(a)} size="sm" beside />} title={a.name} sub={a.appId} opens={{ title: a.name, path: `/apps/${enc(a.appId)}/notifications` }} />
          ))}
        </PaletteGroup>
      )}
    </CommandPalette>
  );
}
