import { StatusPill, type Tone } from "@luminyra/console/cells";
import { StateBar } from "@luminyra/console/charts/state-bar";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { ArrowRight, CirclePower, FlaskConical, MailWarning, Plus, Settings2 } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

import { ChannelTile, useChannelName, useReason } from "@/components/labels";
import { Raw } from "@/components/raw";
import { useSession } from "@/context/session";
import { useApp } from "@/hooks/use-apps";
import type { App, ChannelStatus, DeliveryState } from "@/lib/api";
import { slugOf } from "@/lib/channel-form";
import { duration, int, share, toDay } from "@/lib/format";
import { channelsQuery } from "@/lib/queries";
import { rate } from "@/lib/spans";

import { Broken } from "./broken";
import { TestDialog } from "./test-dialog";

const page = getRouteApi("/apps/$app/channels");

export const tones: Record<ChannelStatus["setup"], Tone> = { CHANNEL_SETUP_ON: "ok", CHANNEL_SETUP_DISABLED: "warn", CHANNEL_SETUP_ABSENT: "off" };
const order = Object.keys(tones);

// Channels shows how each channel of an app is set up and how it did in the
// last week, a card each, and those that may be added.
export function Channels() {
  const { t } = useTranslation();
  const { app: id } = page.useParams();
  const app = useApp(id);
  const q = useQuery({ ...channelsQuery(id), refetchInterval: 60_000 });
  const [tested, setTested] = useState<ChannelStatus>();
  const list = [...(q.data ?? [])].sort((a, b) => order.indexOf(a.setup) - order.indexOf(b.setup));
  const [on, off] = [list.filter((c) => c.setup !== "CHANNEL_SETUP_ABSENT"), list.filter((c) => c.setup === "CHANNEL_SETUP_ABSENT")];
  const email = list.find((c) => c.channel === "CHANNEL_EMAIL");
  return (
    <>
      <PageHeader title={t("nav.pages.channels")} description={t("channels.description")} />
      <ErrorAlert error={q.error} className="mb-4" />
      {q.isPending && (
        <div className="grid gap-5 lg:grid-cols-2" role="status" aria-label={t("common.loading")}>
          {Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-64 rounded-xl" />)}
        </div>
      )}
      <div className="flex flex-col gap-5">
        {app && <AppOff app={app} />}
        {email && email.setup !== "CHANNEL_SETUP_ON" && <NoEmail app={id} disabled={email.setup === "CHANNEL_SETUP_DISABLED"} />}
        {on.length > 0 && (
          <ul className="grid gap-5 lg:grid-cols-2">
            {on.map((c) => (
              <Status key={c.channel} app={id} status={c} onTest={() => setTested(c)} />
            ))}
          </ul>
        )}
        {off.length > 0 && (
          <Section title={t("channels.off")} description={t("channels.offHint")}>
            <ul className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
              {off.map((c) => (
                <Absent key={c.channel} app={id} status={c} />
              ))}
            </ul>
          </Section>
        )}
      </div>
      {app && tested && <TestDialog key={tested.channel} app={app} channel={tested.channel} providers={tested.providers} groups={tested.groups} people={tested.people} onClose={() => setTested(undefined)} />}
    </>
  );
}

// AppOff says why nothing goes out although the channels are on.
export function AppOff({ app }: { app: App }) {
  const { t } = useTranslation();
  if (app.enabled && !app.problem) return null;
  return (
    <p className="flex flex-wrap items-center gap-x-2.5 gap-y-1 rounded-xl border border-warning/40 bg-warning/5 px-4 py-3 text-sm sm:px-5">
      <CirclePower className="size-4 shrink-0 text-warning" aria-hidden="true" />
      {t(!app.enabled ? "channels.appOff" : app.stopped ? "appSettings.stopped" : "appSettings.kept")}
      <Link to="/apps/$app/settings" params={{ app: app.appId }} className="text-link">{t("channels.appSettings")}</Link>
    </p>
  );
}

// NoEmail says before anything else that no email goes out and what that
// means.
function NoEmail({ app, disabled }: { app: string; disabled: boolean }) {
  const { t } = useTranslation();
  const { me } = useSession();
  return (
    <section aria-labelledby="no-email" className="flex gap-4 rounded-xl border border-warning/40 bg-warning/5 p-4 sm:items-center sm:p-5">
      <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-warning/10 text-warning max-sm:hidden" aria-hidden="true">
        <MailWarning className="size-5" />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-3 sm:flex-row sm:items-center">
        <div className="min-w-0 flex-1">
          <h2 id="no-email" className="text-section">{t(disabled ? "channels.email.disabled" : "channels.email.title")}</h2>
          <p className="mt-0.5 text-sm text-pretty text-muted-foreground">{t("channels.email.means")}</p>
        </div>
        {(me.admin || disabled) && (
          <Button size="sm" variant="outline" className="self-start sm:self-center" nativeButton={false} render={<Link to="/apps/$app/channels/$channel" params={{ app, channel: "email" }} />}>
            {t(disabled ? "channels.email.see" : "channels.email.start")}
            <ArrowRight />
          </Button>
        )}
      </div>
    </section>
  );
}

// Absent is a channel that is not set up, and what it is for.
function Absent({ app, status: { channel } }: { app: string; status: ChannelStatus }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const name = useChannelName();
  return (
    <li className="flex min-w-0 flex-col rounded-lg border border-dashed p-4">
      <div className="flex items-center gap-3">
        <ChannelTile channel={channel} off />
        <h3 className="min-w-0 flex-1 truncate text-sm font-medium">{name(channel)}</h3>
        {me.admin ? (
          <Button size="sm" variant="outline" nativeButton={false} aria-label={`${t("channels.setUp")} ${name(channel)}`} render={<Link to="/apps/$app/channels/$channel" params={{ app, channel: slugOf(channel) }} />}>
            <Plus />
            {t("channels.setUp")}
          </Button>
        ) : (
          <StatusPill tone="off">{t("channels.setup.CHANNEL_SETUP_ABSENT")}</StatusPill>
        )}
      </div>
      <p className="mt-2 text-xs text-pretty text-muted-foreground">{t(`channels.about.${channel}`)}</p>
    </li>
  );
}

// Status is the card of a channel that is set up: whether it sends, how much
// of the last week's arrived, what went wrong last, and through whom it sends.
function Status({ app, status: c, onTest }: { app: string; status: ChannelStatus; onTest: () => void }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const name = useChannelName();
  const reason = useReason();
  const navigate = page.useNavigate();
  const facts = useSetup(c);
  facts.push([t("channels.lastSent"), <When key="sent" value={c.lastSentTime} ago />]);
  const see = (delivery?: DeliveryState) => () => void navigate({ to: "/apps/$app/notifications", params: { app }, search: { channel: c.channel, delivery, from: toDay(new Date(Date.now() - 7 * 86_400_000)) } });
  const [sent, failed, pending] = [int(c.sent), int(c.failed), int(c.pending)];
  const good = rate({ sent, failed });
  return (
    <li className="flex min-w-0 flex-col overflow-hidden rounded-xl border bg-card">
      <div className="flex items-center gap-3 px-4 pt-4 sm:px-5">
        <ChannelTile channel={c.channel} off={c.setup !== "CHANNEL_SETUP_ON"} className="size-9 rounded-lg [&_svg]:size-4.5" />
        <h2 className="min-w-0 flex-1 truncate text-section">
          <Link to="/apps/$app/channels/$channel" params={{ app, channel: slugOf(c.channel) }} className="text-link">{name(c.channel)}</Link>
        </h2>
        <StatusPill tone={c.problem ? "bad" : (tones[c.setup] ?? "off")}>{t(c.problem ? "channels.attention" : `channels.setup.${c.setup}`)}</StatusPill>
      </div>
      <div className="flex flex-1 flex-col gap-4 px-4 py-4 sm:px-5">
        <Broken problem={c.problem} version={c.version} inUse={c.versionInUse} />
        {sent + failed + pending === 0 ? (
          <p className="text-sm text-muted-foreground">{t(c.setup === "CHANNEL_SETUP_DISABLED" ? "channels.disabledHint" : "channels.quiet")}</p>
        ) : (
          <StateBar
            label={t("channels.lastWeek")}
            parts={[
              { key: "sent", label: t("counts.sent"), count: sent, tone: "ok", onOpen: see() },
              { key: "pending", label: t("counts.pending"), count: pending, tone: "warn", onOpen: see("PENDING") },
              { key: "failed", label: t("counts.failed"), count: failed, tone: "bad", onOpen: see("FAILED") },
            ]}
          >
            <p className="flex items-baseline justify-between gap-3">
              <span className="text-sm text-muted-foreground">{t("channels.rate")}</span>
              <span className="text-xl font-semibold tabular-nums">{share(good)}</span>
            </p>
          </StateBar>
        )}
        {c.lastFailedTime && (
          <div className="rounded-lg bg-muted/60 px-3 py-2.5 text-sm">
            <p className="flex flex-wrap items-baseline justify-between gap-x-3">
              <span className="min-w-0">
                <span className="text-muted-foreground">{t("channels.lastError")}</span> {c.lastFailure && reason(c.lastFailure)}
              </span>
              <span className="text-xs text-muted-foreground"><When value={c.lastFailedTime} ago /></span>
            </p>
            {c.lastError && <Raw className="mt-1">{c.lastError}</Raw>}
          </div>
        )}
        <Facts align="end" items={facts} />
      </div>
      <div className="flex items-center gap-2 border-t px-3 py-2 sm:px-4">
        <Button size="sm" variant="ghost" nativeButton={false} aria-label={`${t("channels.settings")} ${name(c.channel)}`} render={<Link to="/apps/$app/channels/$channel" params={{ app, channel: slugOf(c.channel) }} />}>
          <Settings2 />
          {t("channels.settings")}
        </Button>
        {me.admin && (
          <Button size="sm" variant="ghost" aria-label={`${t("channels.test")} ${name(c.channel)}`} onClick={onTest}>
            <FlaskConical />
            {t("channels.test")}
          </Button>
        )}
      </div>
    </li>
  );
}

// useSetup says how a channel is set up, in a few facts.
export function useSetup(c: ChannelStatus): [string, ReactNode][] {
  const { t, i18n } = useTranslation();
  const part = (p: string) => (i18n.exists(`part.${p}`) ? t(`part.${p}` as "part.smtp") : p);
  const facts: [string, ReactNode][] = [];
  if (c.providers?.length) facts.push([t("channels.providers"), c.providers.map(part).join(t("common.listComma"))]);
  if (c.sender) facts.push([t(c.channel === "CHANNEL_WEBHOOK" ? "channels.endpoint" : "channels.sender"), <span key="sender" className="break-all">{c.sender}</span>]);
  if (c.people) facts.push([t("channels.people"), t("channels.yes")]);
  if (c.groups?.length) facts.push([t("channels.groups"), c.groups.join(t("common.listComma"))]);
  if (c.countries?.length) facts.push([t("channels.countries"), c.countries.join(t("common.listComma"))]);
  for (const l of c.limits ?? []) facts.push([t(l.per === "app" ? "channels.limitApp" : "channels.limitRecipient"), t("channels.limit", { count: l.limit, window: duration(int(l.windowSeconds)) })]);
  return facts;
}
