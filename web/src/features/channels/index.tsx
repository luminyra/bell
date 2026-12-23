import { StatusPill, type Tone } from "@luminyra/console/cells";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { PageHeader } from "@luminyra/console/page-header";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { cn } from "cn";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { ChannelName, useChannelName, useReason } from "@/components/labels";
import type { ChannelStatus } from "@/lib/api";
import { count, duration, int, toDay } from "@/lib/format";
import { channelsQuery } from "@/lib/queries";

const page = getRouteApi("/apps/$app/channels");

const setups: Record<ChannelStatus["setup"], Tone> = { CHANNEL_SETUP_ON: "ok", CHANNEL_SETUP_DISABLED: "warn", CHANNEL_SETUP_ABSENT: "off" };
const order = Object.keys(setups);

// Channels shows how each channel of an app is set up and how it did in the
// last week. The configuration is a file: nothing changes here.
export function Channels() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const q = useQuery({ ...channelsQuery(app), refetchInterval: 60_000 });
  const name = useChannelName();
  const list = [...(q.data ?? [])].sort((a, b) => order.indexOf(a.setup) - order.indexOf(b.setup));
  const [on, off] = [list.filter((c) => c.setup !== "CHANNEL_SETUP_ABSENT"), list.filter((c) => c.setup === "CHANNEL_SETUP_ABSENT")];
  return (
    <>
      <PageHeader title={t("nav.pages.channels")} description={t("channels.description")} />
      <ErrorAlert error={q.error} className="mb-4" />
      {q.isPending && (
        <div className="grid gap-5 lg:grid-cols-2" role="status" aria-label={t("common.loading")}>
          {Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-56 rounded-xl" />)}
        </div>
      )}
      {on.length > 0 && (
        <ul className="grid items-start gap-5 lg:grid-cols-2">
          {on.map((c) => (
            <Status key={c.channel} app={app} status={c} />
          ))}
        </ul>
      )}
      {off.length > 0 && <p className="mt-6 text-sm text-pretty text-muted-foreground">{t("channels.absent", { names: off.map((c) => name(c.channel)).join(t("common.listComma")) })}</p>}
    </>
  );
}

function Status({ app, status: c }: { app: string; status: ChannelStatus }) {
  const { t } = useTranslation();
  const reason = useReason();
  const facts: [string, ReactNode][] = [];
  if (c.providers?.length) facts.push([t("channels.providers"), c.providers.join(", ")]);
  if (c.sender) facts.push([t(c.channel === "CHANNEL_WEBHOOK" ? "channels.endpoint" : "channels.sender"), <span key="sender" className="break-all">{c.sender}</span>]);
  if (c.people) facts.push([t("channels.people"), t("channels.yes")]);
  if (c.groups?.length) facts.push([t("channels.groups"), c.groups.join(", ")]);
  if (c.countries?.length) facts.push([t("channels.countries"), c.countries.join(", ")]);
  for (const l of c.limits ?? []) facts.push([t(l.per === "app" ? "channels.limitApp" : "channels.limitRecipient"), t("channels.limit", { count: l.limit, window: duration(int(l.windowSeconds)) })]);
  facts.push([t("channels.lastSent"), <When key="sent" value={c.lastSentTime} ago />]);
  if (c.lastFailedTime) facts.push([t("channels.lastFailed"), <span key="failed" className="flex flex-wrap justify-end gap-x-2">{c.lastFailure && <span>{reason(c.lastFailure)}</span>}<When value={c.lastFailedTime} ago /></span>]);
  const from = toDay(new Date(Date.now() - 7 * 86_400_000));
  return (
    <li className="min-w-0 rounded-xl border bg-card p-5">
      <div className="mb-5 flex items-center justify-between gap-3">
        <h2 className="text-section">
          <ChannelName channel={c.channel} />
        </h2>
        <StatusPill tone={setups[c.setup] ?? "off"}>{t(`channels.setup.${c.setup}`)}</StatusPill>
      </div>
      <dl className="mb-5 grid grid-cols-3 gap-3 border-y py-4">
        {([["sent", c.sent, undefined], ["failed", c.failed, "FAILED"], ["pending", c.pending, "PENDING"]] as const).map(([k, v, delivery]) => {
          const n = int(v);
          return (
            <div key={k} className="min-w-0">
              <dt className="truncate text-xs text-muted-foreground">{t(`counts.${k}`)}</dt>
              <dd className={cn("mt-1 text-xl font-medium tabular-nums", n === 0 && "text-muted-foreground")}>
                {n > 0 ? (
                  <Link to="/apps/$app/notifications" params={{ app }} search={{ channel: c.channel, delivery, from }} className={cn("text-link", k === "failed" && "text-destructive!")}>
                    {count(n)}
                  </Link>
                ) : (
                  0
                )}
              </dd>
            </div>
          );
        })}
      </dl>
      <Facts align="end" items={facts} />
    </li>
  );
}
