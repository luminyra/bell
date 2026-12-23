import { StatusPill, type Tone } from "@luminyra/console/cells";
import { cn } from "cn";
import { Bell, Inbox, type LucideIcon, Mail, MessageCircle, MessageSquareText, MessagesSquare, Send, Smartphone, Webhook } from "lucide-react";
import { useTranslation } from "react-i18next";

import type { Channel, Delivery, NotificationView, Recipient } from "@/lib/api";

// How the console names and marks what bell knows by a code.

const icons: Record<Channel, LucideIcon> = {
  CHANNEL_EMAIL: Mail,
  CHANNEL_SMS: MessageSquareText,
  CHANNEL_PUSH: Smartphone,
  CHANNEL_INBOX: Inbox,
  CHANNEL_WEBHOOK: Webhook,
  CHANNEL_WECOM: MessagesSquare,
  CHANNEL_DINGTALK: Bell,
  CHANNEL_FEISHU: Send,
  CHANNEL_WECHAT: MessageCircle,
};

export function ChannelIcon({ channel, className }: { channel: Channel; className?: string }) {
  const Icon = icons[channel] ?? Bell;
  return <Icon className={cn("size-4 shrink-0 text-muted-foreground", className)} aria-hidden="true" />;
}

export function useChannelName() {
  const { t, i18n } = useTranslation();
  return (channel: Channel) => (i18n.exists(`channel.${channel}`) ? t(`channel.${channel}`) : channel);
}

export function ChannelName({ channel, className }: { channel: Channel; className?: string }) {
  const name = useChannelName();
  return (
    <span className={cn("inline-flex min-w-0 items-center gap-2 align-middle", className)}>
      <ChannelIcon channel={channel} />
      <span className="truncate">{name(channel)}</span>
    </span>
  );
}

// useReason words why a delivery was not sent; a reason that the console
// does not know shows as it is.
export function useReason() {
  const { t, i18n } = useTranslation();
  return (reason: string) => (i18n.exists(`reason.${reason}`) ? t(`reason.${reason}` as "reason.refused") : reason);
}

const deliveryTones: Record<Delivery["state"], Tone> = {
  DELIVERY_STATE_PENDING: "info",
  DELIVERY_STATE_SENT: "ok",
  DELIVERY_STATE_DELIVERED: "ok",
  DELIVERY_STATE_FAILED: "bad",
  DELIVERY_STATE_SKIPPED: "off",
  DELIVERY_STATE_THROTTLED: "warn",
  DELIVERY_STATE_EXPIRED: "off",
};

export function DeliveryState({ state }: { state: Delivery["state"] }) {
  const { t } = useTranslation();
  return (
    <StatusPill tone={deliveryTones[state] ?? "off"} pulse={state === "DELIVERY_STATE_PENDING"}>
      {t(`delivery.${state}`)}
    </StatusPill>
  );
}

const notificationTones: Record<NotificationView["notification"]["state"], Tone> = {
  NOTIFICATION_STATE_ACCEPTED: "info",
  NOTIFICATION_STATE_PLANNED: "ok",
  NOTIFICATION_STATE_FAILED: "bad",
};

export function NotificationState({ state }: { state: NotificationView["notification"]["state"] }) {
  const { t } = useTranslation();
  return <StatusPill tone={notificationTones[state] ?? "off"}>{t(`notification.${state}`)}</StatusPill>;
}

// useRecipient lists what a notification says of its recipient, a user's ID
// first: a label and a value each.
export function useRecipient() {
  const { t } = useTranslation();
  return (r: Recipient | undefined): [label: string, value: string][] => {
    const all: [string, string | undefined][] = [
      [t("recipient.userId"), r?.userId],
      [t("channel.CHANNEL_EMAIL"), r?.email],
      [t("recipient.phone"), r?.phone],
      [t("channel.CHANNEL_WECOM"), r?.wecomUserId],
      [t("channel.CHANNEL_DINGTALK"), r?.dingtalkUserId],
      [t("channel.CHANNEL_FEISHU"), r?.feishuOpenId],
      [t("channel.CHANNEL_WECHAT"), r?.wechatOpenid],
      [t("recipient.group", { channel: t("channel.CHANNEL_WECOM") }), r?.wecomGroup],
      [t("recipient.group", { channel: t("channel.CHANNEL_DINGTALK") }), r?.dingtalkGroup],
      [t("recipient.group", { channel: t("channel.CHANNEL_FEISHU") }), r?.feishuGroup],
    ];
    return all.filter((x): x is [string, string] => !!x[1]);
  };
}
