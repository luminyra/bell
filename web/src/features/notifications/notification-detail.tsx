import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { EmptyState } from "@luminyra/console/empty-state";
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
import { Bell, CornerDownRight, RotateCw } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ChannelName, DeliveryState, NotificationState, useChannelName, useReason, useRecipient } from "@/components/labels";
import { useSession } from "@/context/session";
import { api, type Delivery, enc, type NotificationView } from "@/lib/api";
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
          <Section title={t("notifications.deliveries")} description={t("notifications.deliveriesHint")}>
            <Deliveries view={q.data} />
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

function Deliveries({ view }: { view: NotificationView }) {
  const { t } = useTranslation();
  const list = view.notification.deliveries ?? [];
  if (list.length === 0) return <EmptyState>{t(view.notification.state === "NOTIFICATION_STATE_FAILED" ? "notifications.unplanned" : "notifications.unplannedYet")}</EmptyState>;
  return (
    <ol className="flex flex-col divide-y">
      {list.map((d) => (
        <Row key={d.id} delivery={d} all={list} resendable={view.resendable?.includes(d.id) ?? false} />
      ))}
    </ol>
  );
}

function Row({ delivery: d, all, resendable }: { delivery: Delivery; all: Delivery[]; resendable: boolean }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const reason = useReason();
  const channelName = useChannelName();
  const from = all.find((x) => x.id === (d.resendOf || d.fallbackOf));
  const next = all.find((x) => x.resendOf === d.id);
  const facts: [string, ReactNode][] = [
    ...(d.reason ? [[t("fields.reason"), reason(d.reason)] as [string, ReactNode]] : []),
    [t("notifications.attempts"), d.attempts ?? 0],
    ...(d.deliverTime && d.state === "DELIVERY_STATE_PENDING" ? [[t("notifications.due"), time(d.deliverTime)] as [string, ReactNode]] : []),
    ...(d.providerId ? [[t("notifications.providerId"), <code key="provider" className="font-mono text-[13px] break-all">{d.providerId}</code>] as [string, ReactNode]] : []),
    [t("notifications.updated"), time(d.updateTime)],
  ];
  return (
    <li className="flex flex-col gap-3 py-5 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <ChannelName channel={d.channel} className="font-medium" />
        <DeliveryState state={d.state} />
        {d.resendOf && <Badge variant="outline">{t("notifications.sentAgain")}</Badge>}
        {me.admin && resendable && <Resend delivery={d} />}
      </div>
      {(d.address || from) && (
        <p className="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground">
          {d.address && <span className="break-all">{d.address}</span>}
          {from && (
            <span className="inline-flex items-center gap-1">
              <CornerDownRight className="size-3.5" aria-hidden="true" />
              {t(d.resendOf ? "notifications.resendOf" : "notifications.fallbackOf", { channel: channelName(from.channel) })}
            </span>
          )}
          {next && <span>{t("notifications.resentLater")}</span>}
        </p>
      )}
      {d.error && <pre className={cn("max-h-48 overflow-y-auto rounded-lg px-3 py-2 font-mono text-xs break-words whitespace-pre-wrap", d.state === "DELIVERY_STATE_FAILED" ? "bg-destructive/8 text-destructive" : "bg-muted text-muted-foreground")}>{d.error}</pre>}
      <dl className="flex flex-wrap gap-x-8 gap-y-2 text-sm">
        {facts.map(([label, value]) => (
          <div key={label} className="flex min-w-0 flex-col">
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd className="tabular-nums">{value}</dd>
          </div>
        ))}
      </dl>
    </li>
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
        <Button size="sm" variant="outline" className="ml-auto">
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
