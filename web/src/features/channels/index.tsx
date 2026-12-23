import { StatusPill, type Tone } from "@luminyra/console/cells";
import { StateBar } from "@luminyra/console/charts/state-bar";
import { CopyButton } from "@luminyra/console/copy-button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { MailWarning } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { ChannelTile, useChannelName, useReason } from "@/components/labels";
import type { ChannelStatus, DeliveryState } from "@/lib/api";
import { duration, int, toDay } from "@/lib/format";
import { channelsQuery } from "@/lib/queries";
import { setups } from "@/lib/setup";

const page = getRouteApi("/apps/$app/channels");

const tones: Record<ChannelStatus["setup"], Tone> = { CHANNEL_SETUP_ON: "ok", CHANNEL_SETUP_DISABLED: "warn", CHANNEL_SETUP_ABSENT: "off" };
const order = Object.keys(tones);

// Channels shows how each channel of an app is set up and how it did in the
// last week, and what one that is not set up needs. The configuration is a
// file: nothing changes here.
export function Channels() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const q = useQuery({ ...channelsQuery(app), refetchInterval: 60_000 });
  const list = [...(q.data ?? [])].sort((a, b) => order.indexOf(a.setup) - order.indexOf(b.setup));
  const [on, off] = [list.filter((c) => c.setup !== "CHANNEL_SETUP_ABSENT"), list.filter((c) => c.setup === "CHANNEL_SETUP_ABSENT" && c.channel !== "CHANNEL_EMAIL")];
  const email = list.find((c) => c.channel === "CHANNEL_EMAIL");
  return (
    <>
      <PageHeader title={t("nav.pages.channels")} description={t("channels.description")} />
      <ErrorAlert error={q.error} className="mb-4" />
      {q.isPending && (
        <div className="grid gap-5 lg:grid-cols-2" role="status" aria-label={t("common.loading")}>
          {Array.from({ length: 4 }, (_, i) => <Skeleton key={i} className="h-56 rounded-xl" />)}
        </div>
      )}
      <div className="flex flex-col gap-5">
        {email && email.setup !== "CHANNEL_SETUP_ON" && <NoEmail disabled={email.setup === "CHANNEL_SETUP_DISABLED"} />}
        {on.length > 0 && (
          <ul className="grid items-start gap-5 lg:grid-cols-2">
            {on.map((c) => (
              <Status key={c.channel} app={app} status={c} />
            ))}
          </ul>
        )}
        {off.length > 0 && (
          <Section title={t("channels.off")} description={t("channels.offHint")}>
            <ul className="grid items-start gap-3 md:grid-cols-2">
              {off.map((c) => (
                <Absent key={c.channel} status={c} />
              ))}
            </ul>
          </Section>
        )}
      </div>
    </>
  );
}

// NoEmail says before anything else that no email goes out, what that means
// and the steps to change it.
function NoEmail({ disabled }: { disabled: boolean }) {
  const { t } = useTranslation();
  return (
    <section aria-labelledby="no-email" className="flex gap-4 rounded-xl border border-warning/40 bg-warning/5 p-4 sm:p-5">
      <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-warning/10 text-warning max-sm:hidden" aria-hidden="true">
        <MailWarning className="size-5" />
      </span>
      <div className="min-w-0 flex-1">
        <h2 id="no-email" className="text-section">{t(disabled ? "channels.email.disabled" : "channels.email.title")}</h2>
        <p className="mt-0.5 text-sm text-pretty text-muted-foreground">{t("channels.email.means")}</p>
        <ol className="mt-3 flex list-decimal flex-col gap-1.5 pl-5 text-sm marker:text-muted-foreground">
          <li>{t("channels.email.server")}</li>
          <li>
            {t("channels.email.write")}
            <Snippet text={setups.CHANNEL_EMAIL!} />
          </li>
          <li>{t("channels.email.restart")}</li>
        </ol>
      </div>
    </section>
  );
}

function Snippet({ text }: { text: string }) {
  return (
    <span className="mt-1.5 flex items-start gap-1 rounded-lg border bg-muted/60 py-1 pr-1 pl-3">
      <code className="min-w-0 flex-1 py-1.5 font-mono text-xs break-words whitespace-pre-wrap">{text}</code>
      <CopyButton value={text} compact />
    </span>
  );
}

// Absent is a channel that is not set up: what it is for and what it needs.
function Absent({ status: { channel } }: { status: ChannelStatus }) {
  const { t } = useTranslation();
  const name = useChannelName();
  const text = setups[channel];
  return (
    <li className="min-w-0 rounded-lg border border-dashed p-4">
      <div className="flex items-center gap-3">
        <ChannelTile channel={channel} off />
        <h3 className="min-w-0 flex-1 truncate text-sm font-medium">{name(channel)}</h3>
        <StatusPill tone="off">{t("channels.setup.CHANNEL_SETUP_ABSENT")}</StatusPill>
      </div>
      <p className="mt-2 text-xs text-pretty text-muted-foreground">{t(`channels.about.${channel}`)}</p>
      {text && (
        <details className="mt-2 text-sm">
          <summary className="text-link w-fit cursor-pointer rounded-sm outline-ring focus-visible:outline-2">{t("channels.how")}</summary>
          <p className="mt-1.5 text-xs text-muted-foreground">{t("channels.howHint")}</p>
          <Snippet text={text} />
        </details>
      )}
    </li>
  );
}

function Status({ app, status: c }: { app: string; status: ChannelStatus }) {
  const { t } = useTranslation();
  const name = useChannelName();
  const reason = useReason();
  const navigate = page.useNavigate();
  const facts: [string, ReactNode][] = [];
  if (c.providers?.length) facts.push([t("channels.providers"), c.providers.join(", ")]);
  if (c.sender) facts.push([t(c.channel === "CHANNEL_WEBHOOK" ? "channels.endpoint" : "channels.sender"), <span key="sender" className="break-all">{c.sender}</span>]);
  if (c.people) facts.push([t("channels.people"), t("channels.yes")]);
  if (c.groups?.length) facts.push([t("channels.groups"), c.groups.join(", ")]);
  if (c.countries?.length) facts.push([t("channels.countries"), c.countries.join(", ")]);
  for (const l of c.limits ?? []) facts.push([t(l.per === "app" ? "channels.limitApp" : "channels.limitRecipient"), t("channels.limit", { count: l.limit, window: duration(int(l.windowSeconds)) })]);
  facts.push([t("channels.lastSent"), <When key="sent" value={c.lastSentTime} ago />]);
  if (c.lastFailedTime) facts.push([t("channels.lastFailed"), <span key="failed" className="flex flex-wrap justify-end gap-x-2">{c.lastFailure && <span>{reason(c.lastFailure)}</span>}<When value={c.lastFailedTime} ago /></span>]);
  const see = (delivery?: DeliveryState) => () => void navigate({ to: "/apps/$app/notifications", params: { app }, search: { channel: c.channel, delivery, from: toDay(new Date(Date.now() - 7 * 86_400_000)) } });
  return (
    <li className="min-w-0 rounded-xl border bg-card p-5">
      <div className="mb-4 flex items-center gap-3">
        <ChannelTile channel={c.channel} off={c.setup !== "CHANNEL_SETUP_ON"} className="size-9 rounded-lg [&_svg]:size-4.5" />
        <h2 className="min-w-0 flex-1 truncate text-section">{name(c.channel)}</h2>
        <StatusPill tone={tones[c.setup] ?? "off"}>{t(`channels.setup.${c.setup}`)}</StatusPill>
      </div>
      <div className="mb-4 border-y py-4">
        {int(c.sent) + int(c.failed) + int(c.pending) === 0 ? (
          <p className="text-sm text-muted-foreground">{t(c.setup === "CHANNEL_SETUP_DISABLED" ? "channels.disabledHint" : "channels.quiet")}</p>
        ) : (
          <StateBar
            label={t("channels.lastWeek")}
            parts={[
              { key: "sent", label: t("counts.sent"), count: int(c.sent), tone: "ok", onOpen: see() },
              { key: "pending", label: t("counts.pending"), count: int(c.pending), tone: "warn", onOpen: see("PENDING") },
              { key: "failed", label: t("counts.failed"), count: int(c.failed), tone: "bad", onOpen: see("FAILED") },
            ]}
          />
        )}
      </div>
      <Facts align="end" items={facts} />
    </li>
  );
}
