import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Copyable, Facts } from "@luminyra/console/facts";
import { DetailHeader, DetailHeaderSkeleton } from "@luminyra/console/detail-header";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { getRouteApi, Link, Navigate } from "@tanstack/react-router";
import { cn } from "cn";
import { Ban, Bell, Check, CheckCheck, Clock, CornerDownRight, Gauge, Hourglass, type LucideIcon, RotateCw, X, Zap } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ChannelName, DeliveryState, NotificationState, useChannelName, useEvent, useReason, useRecipient } from "@/components/labels";
import { Raw } from "@/components/raw";
import { Missing } from "@/components/missing";
import { useSession } from "@/context/session";
import { useApp } from "@/hooks/use-apps";
import { api, ApiError, type Delivery, enc, type NotificationView } from "@/lib/api";
import { languageName, time } from "@/lib/format";
import { notificationQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

const page = getRouteApi("/apps/$app/notifications/$id");

// NotificationDetail is one notification: whom it is for, what it says and
// what became of it on each channel.
export function NotificationDetail() {
  const { t } = useTranslation();
  const { app, id } = page.useParams();
  // What is still on its way changes while one looks.
  const q = useQuery({
    ...notificationQuery(id),
    refetchInterval: ({ state: { data } }) => (data && (data.notification.state === "NOTIFICATION_STATE_ACCEPTED" || data.notification.deliveries?.some((d) => d.state === "DELIVERY_STATE_PENDING")) ? 5_000 : false),
  });
  const recipientOf = useRecipient();
  if (q.error instanceof ApiError && q.error.status === 404) {
    return <Missing title={t("missing.notification")} link={<Link to="/apps/$app/notifications" params={{ app }} />} to={t("missing.toNotifications")}>{t("missing.notificationHint", { id })}</Missing>;
  }
  if (q.isError) {
    return (
      <>
        <PageHeader title={id} />
        <ErrorAlert error={q.error} />
      </>
    );
  }
  if (!q.data) return <DetailHeaderSkeleton name={id} />;
  if (q.data.appId !== app) return <Navigate to="/apps/$app/notifications/$id" params={{ app: q.data.appId, id }} replace />;
  const n = q.data.notification;
  const data = Object.entries(n.data ?? {});
  return (
    <>
      <DetailHeader
        name={n.template}
        icon={Bell}
        status={<NotificationState state={n.state} />}
        description={time(n.createTime)}
        label={t("notifications.about")}
        facts={[
                [t("fields.template"), <Link key="template" to="/apps/$app/templates/$name" params={{ app, name: n.template }} className="text-link font-medium break-all">{n.template}</Link>],
                [t("fields.version"), n.templateVersion ? `v${n.templateVersion}` : t("templates.configured")],
                [t("fields.category"), n.category],
                [t("fields.locale"), n.locale && languageName(n.locale)],
                ...(n.expireTime ? [[t("fields.expires"), time(n.expireTime)] as [string, ReactNode]] : []),
                ...(n.idempotencyKey ? [[t("fields.idempotencyKey"), <Copyable key="key" value={n.idempotencyKey} />] as [string, ReactNode]] : []),
                ["ID", <Copyable key="id" value={n.id} />],
              ]}
      />
      <div className="grid gap-5 lg:grid-cols-12">
        <div className="flex min-w-0 flex-col gap-5 lg:col-span-7">
          <Section title={t("notifications.timeline")} description={t("notifications.timelineHint")}>
            <Timeline view={q.data} />
          </Section>
        </div>
        <div className="flex min-w-0 flex-col gap-5 lg:col-span-5">
          <Section title={t("fields.recipient")}>
            <Facts
              align="end"
              items={recipientOf(n.recipient).map(([label, value]) => [
                label,
                value === n.recipient?.userId ? (
                  <Link key="user" to="/apps/$app/preferences" params={{ app }} search={{ user: value }} className="text-link font-mono text-[13px] break-all" title={t("notifications.seePreferences")}>
                    {value}
                  </Link>
                ) : (
                  value
                ),
              ])}
            />
          </Section>
          <Section title={t("fields.data")} description={q.data.dataHidden ? t("notifications.dataHidden") : undefined}>
            {data.length > 0 ? <Facts align="end" items={data.map(([k, v]) => [k, q.data.dataHidden ? <span key={k} className="text-muted-foreground">{t("notifications.hidden")}</span> : <span key={k} className="whitespace-pre-wrap break-all">{v}</span>])} /> : <p className="text-sm text-muted-foreground">{t("notifications.noData")}</p>}
          </Section>
        </div>
      </div>
    </>
  );
}

type Tint = "ok" | "warn" | "bad" | "off" | "info";
const tints: Record<Tint, string> = { ok: "bg-success/10 text-success", warn: "bg-warning/10 text-warning", bad: "bg-destructive/10 text-destructive", off: "bg-muted text-muted-foreground", info: "bg-info/10 text-info" };

const looks: Record<Delivery["state"], [LucideIcon, Tint]> = {
  DELIVERY_STATE_PENDING: [Clock, "info"],
  DELIVERY_STATE_SENT: [Check, "ok"],
  DELIVERY_STATE_DELIVERED: [CheckCheck, "ok"],
  DELIVERY_STATE_FAILED: [X, "bad"],
  DELIVERY_STATE_SKIPPED: [Ban, "off"],
  DELIVERY_STATE_THROTTLED: [Gauge, "warn"],
  DELIVERY_STATE_EXPIRED: [Hourglass, "off"],
};

// Step is a moment of the timeline: a mark on the line, what happened, when,
// and more on it as children.
function Step({ icon: Icon, tint, title, at, action, children }: { icon: LucideIcon; tint: Tint; title: ReactNode; at?: string; action?: ReactNode; children?: ReactNode }) {
  return (
    <li className="group/step relative flex gap-3.5 pb-6 last:pb-0">
      <span className="absolute top-8 bottom-0 left-4 w-px bg-border group-last/step:hidden" aria-hidden="true" />
      <span className={cn("relative grid size-8 shrink-0 place-items-center rounded-full", tints[tint])} aria-hidden="true">
        <Icon className="size-4" />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-1.5 pt-1">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 font-medium">{title}</span>
          <span className="ml-auto flex items-center gap-3">
            {at && <time dateTime={at} className="text-xs whitespace-nowrap text-muted-foreground tabular-nums">{time(at)}</time>}
            {action}
          </span>
        </div>
        {children}
      </div>
    </li>
  );
}

// Timeline is what became of a notification: that it was asked for, then
// each delivery, a fallback or one sent again after the one it is for.
function Timeline({ view }: { view: NotificationView }) {
  const { t } = useTranslation();
  const event = useEvent();
  const n = view.notification;
  const list = n.deliveries ?? [];
  const app = useApp(view.appId)?.name ?? view.appId;
  return (
    <ol>
      <Step icon={Zap} tint="info" at={n.createTime} title={t("notifications.received")}>
        <p className="text-sm text-pretty text-muted-foreground">{event(n.template) ? t(n.template.startsWith("till.") ? "notifications.fromTill" : n.template.startsWith("coffer.") ? "notifications.fromCoffer" : n.template.startsWith("lark.") ? "notifications.fromLark" : n.template.startsWith("murmur.") ? "notifications.fromMurmur" : "notifications.fromWard", { event: event(n.template) }) : t("notifications.fromApp", { name: app })}</p>
      </Step>
      {list.length === 0 && (n.state === "NOTIFICATION_STATE_FAILED" ? <Step icon={X} tint="bad" title={t("notification.NOTIFICATION_STATE_FAILED")}><p className="text-sm text-pretty text-muted-foreground">{t("notifications.unplanned")}</p></Step> : <Step icon={Clock} tint="info" title={t("notification.NOTIFICATION_STATE_ACCEPTED")}><p className="text-sm text-pretty text-muted-foreground">{t("notifications.unplannedYet")}</p></Step>)}
      {list.map((d) => (
        <Row key={d.id} app={view.appId} delivery={d} all={list} resendable={view.resendable?.includes(d.id) ?? false} />
      ))}
    </ol>
  );
}

function Row({ app, delivery: d, all, resendable }: { app: string; delivery: Delivery; all: Delivery[]; resendable: boolean }) {
  const { t, i18n } = useTranslation();
  const { me } = useSession();
  const reason = useReason();
  const channelName = useChannelName();
  const from = all.find((x) => x.id === (d.resendOf || d.fallbackOf));
  const next = all.find((x) => x.resendOf === d.id);
  const [icon, tint] = looks[d.state] ?? [Clock, "off"];
  const fix = d.reason && i18n.exists(`fix.${d.reason}`) ? t(`fix.${d.reason}` as "fix.refused") : "";
  return (
    <Step
      icon={icon}
      tint={tint}
      at={d.updateTime}
      title={
        <>
          <ChannelName channel={d.channel} />
          <DeliveryState state={d.state} />
          {d.resendOf && <Badge variant="outline">{t("notifications.sentAgain")}</Badge>}
        </>
      }
      action={me.admin && resendable && <Resend delivery={d} />}
    >
      {from && (
        <p className="inline-flex items-center gap-1 text-sm text-muted-foreground">
          <CornerDownRight className="size-3.5 shrink-0" aria-hidden="true" />
          {t(d.resendOf ? "notifications.resendOf" : "notifications.fallbackOf", { channel: channelName(from.channel) })}
        </p>
      )}
      {d.reason && (
        <p className="text-sm text-pretty">
          <span className={cn("font-medium", d.state === "DELIVERY_STATE_FAILED" && "text-destructive")}>{reason(d.reason)}</span>
          {fix && <span className="text-muted-foreground"> {fix}</span>}
          {d.reason === "not_configured" && <Link to="/apps/$app/channels" params={{ app }} className="text-link ml-2">{t("flow.setUp")}</Link>}
        </p>
      )}
      <p className="flex flex-wrap gap-x-4 gap-y-0.5 text-xs text-muted-foreground">
        {d.address && <span className="break-all">{t("notifications.sentTo", { address: d.address })}</span>}
        {!!d.attempts && <span className="tabular-nums">{t("notifications.tried", { count: d.attempts })}</span>}
        {d.deliverTime && d.state === "DELIVERY_STATE_PENDING" && <span className="tabular-nums">{`${t("notifications.due")} ${time(d.deliverTime)}`}</span>}
        {d.providerId && <span className="break-all">{`${t("notifications.providerId")} `}<code className="font-mono">{d.providerId}</code></span>}
        {next && <span>{t("notifications.resentLater")}</span>}
      </p>
      {d.error && <Raw>{d.error}</Raw>}
    </Step>
  );
}

// Resend sends a failed delivery again, after a question. bell does so once
// for each delivery, however often it is asked.
function Resend({ delivery: d }: { delivery: Delivery }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const channelName = useChannelName();
  const [open, setOpen] = useState(false);
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={setOpen}
      trigger={
        <Button size="sm" variant="outline" className="shrink-0">
          <RotateCw />
          {t("notifications.resend")}
        </Button>
      }
      tone="default"
      title={t("notifications.resendTitle")}
      description={t("notifications.resendConfirm", { channel: channelName(d.channel) })}
      confirmLabel={t("notifications.resend")}
      done={null}
      onConfirm={async () => {
        const r = await api.post<{ notification: NotificationView; duplicate?: boolean }>(`deliveries/${enc(d.id)}:resend`);
        client.setQueryData(qk.notification(r.notification.notification.id), r.notification);
        toast.success(t(r.duplicate ? "notifications.resentBefore" : "notifications.resent"));
      }}
    />
  );
}
