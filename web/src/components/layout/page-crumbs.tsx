import { Crumbs } from "@luminyra/console/crumbs";
import { useLocation } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { useChannelName } from "@/components/labels";
import { nav } from "@/components/layout/nav";
import { useApp } from "@/hooks/use-apps";
import { channelOf } from "@/lib/channel-form";

// PageCrumbs names the app, the page and, on a detail page, the item. Pages
// outside an app are named by their title alone.
export function PageCrumbs() {
  const { t } = useTranslation();
  const channelName = useChannelName();
  const pathname = useLocation({ select: (l) => l.pathname });
  const [, , rawID = "", slug = "", item = ""] = pathname.split("/");
  const id = decodeURIComponent(rawID);
  const app = useApp(id);
  const page = nav(id).flatMap((g) => g.items).find((i) => i.path === `/apps/${rawID}/${slug}`);
  if (!app || !page) return null;
  const here = { label: t(`nav.pages.${page.label}`), to: page.path };
  return <Crumbs items={[{ label: app.name }, here, ...(item ? [{ label: slug === "channels" ? channelName(channelOf(item)) : decodeURIComponent(item) }] : [])]} back={item ? here : undefined} />;
}
