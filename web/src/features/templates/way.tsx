import { EntityIcon } from "@luminyra/console/entity-icon";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowRight, CornerDownRight, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { ChannelTile, TemplateTile, useChannelName, useEvent } from "@/components/labels";
import type { App, Channel, TemplateContent } from "@/lib/api";
import { channelsQuery } from "@/lib/queries";
import { reachable } from "@/lib/template";

// useUnready says of an app's channels which bell cannot send on, as they are
// not set up or turned off. Until that is known none is.
export function useUnready(app: string) {
  const { data } = useQuery({ ...channelsQuery(app), staleTime: 60_000 });
  const off = new Set(data?.filter((c) => c.setup !== "CHANNEL_SETUP_ON").map((c) => c.channel));
  return (c: Channel) => off.has(c);
}

// Way is a template at a glance: what it is sent for, the channels it goes to
// at once, each with the ones it falls back to, and which of them cannot send.
export function Way({ app, name, content }: { app: App; name: string; content: TemplateContent }) {
  const { t } = useTranslation();
  const event = useEvent();
  const channelName = useChannelName();
  const unready = useUnready(app.appId);
  const next = new Map((content.fallbacks ?? []).map((f) => [f.channel, f.fallback]));
  const off = reachable(content).filter(unready);
  // Whoever loops back ends the chain: such a draft cannot be published.
  const chain = (first: Channel) => {
    const out = [first];
    for (let c = next.get(first); c && !out.includes(c); c = next.get(c)) out.push(c);
    return out;
  };
  return (
    <section aria-label={t("templates.way")} className="mb-6 rounded-xl border bg-card px-4 py-4 sm:px-5">
      <div className="flex items-center gap-4 max-sm:flex-col max-sm:items-start">
        <Box icon={event(name) ? <TemplateTile name={name} /> : <EntityIcon kind="application" />} title={event(name) || t("flow.fromApp")} sub={event(name) ? name.split(".")[0] : app.name} />
        <ArrowRight className="size-4 shrink-0 text-muted-foreground max-sm:ml-1.5 max-sm:rotate-90" aria-hidden="true" />
        {content.channels?.length ? (
          <ul className="flex min-w-0 flex-wrap gap-2">
            {content.channels.map((first) => (
              <li key={first} className="flex flex-wrap items-center gap-2">
                {chain(first).map((c, i) => (
                  <span key={c} className="flex items-center gap-2">
                    {i > 0 && (
                      <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
                        <CornerDownRight className="size-3.5" aria-hidden="true" />
                        {t("templates.otherwise")}
                      </span>
                    )}
                    <Box dashed={unready(c)} icon={<ChannelTile channel={c} off={unready(c)} />} title={channelName(c)} sub={unready(c) ? t("templates.unready") : i ? t("templates.asFallback") : t("templates.ready")} />
                  </span>
                ))}
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-sm text-muted-foreground">{t("templates.noChannels")}</p>
        )}
      </div>
      {off.length > 0 && (
        <p className="mt-3 flex flex-wrap items-center gap-x-2 gap-y-1 border-t pt-3 text-sm">
          <TriangleAlert className="size-4 shrink-0 text-warning" aria-hidden="true" />
          {t("templates.unreadyHint", { names: off.map(channelName).join(t("common.listComma")) })}
          <Link to="/apps/$app/channels" params={{ app: app.appId }} className="text-link">{t("flow.setUp")}</Link>
        </p>
      )}
    </section>
  );
}

function Box({ icon, title, sub, dashed }: { icon: ReactNode; title: string; sub: string; dashed?: boolean }) {
  return (
    <span className={cn("flex min-w-0 items-center gap-2.5 rounded-lg border py-1.5 pr-3 pl-1.5", dashed && "border-dashed")}>
      {icon}
      <span className="flex min-w-0 flex-col leading-tight">
        <span className="truncate text-sm font-medium">{title}</span>
        <span className="truncate text-xs text-muted-foreground">{sub}</span>
      </span>
    </span>
  );
}
