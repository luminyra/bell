import { StatusPill, type Tone } from "@luminyra/console/cells";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { color } from "@luminyra/console/lib/chart-colors";
import { cn } from "cn";
import { Bell, CalendarX2, CircleCheck, CircleX, ClockAlert, CreditCard, Flag, Hourglass, Inbox, type LucideIcon, Mail, MessageCircle, MessageSquareText, MessagesSquare, ReceiptText, Send, ShieldCheck, Smartphone, Undo2, UserCheck, Webhook } from "lucide-react";
import { useTranslation } from "react-i18next";

import { type Channel, channels, type Delivery, type NotificationView, type Recipient } from "@/lib/api";
import { type BuiltIn, isBuiltIn } from "@/lib/flow";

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

// channelColor is a channel's color in every chart, by its place in bell's
// list. There are six colors: those after are gray, and told by their icons.
export const channelColor = (channel: Channel | "") => {
  const at = channels.indexOf(channel as Channel);
  return color(at < 6 ? at : -1);
};

// ChannelTile is a channel's icon as the tile before a name.
export function ChannelTile({ channel, off, className }: { channel: Channel; off?: boolean; className?: string }) {
  const Icon = icons[channel] ?? Bell;
  return <EntityIcon kind="channel" mark={<Icon />} color={off || channels.indexOf(channel) > 5 ? undefined : channelColor(channel)} className={className} />;
}

const eventIcons: Record<BuiltIn, LucideIcon> = {
  "till.payment.receipt": ReceiptText,
  "till.refund.succeeded": Undo2,
  "till.invoice.payment_failed": CreditCard,
  "till.subscription.trial_ending": Hourglass,
  "till.subscription.canceled": CalendarX2,
  "coffer.approval.requested": UserCheck,
  "coffer.approval.approved": CircleCheck,
  "coffer.approval.denied": CircleX,
  "coffer.approval.expired": ClockAlert,
  "coffer.approval.unused": ClockAlert,
  "coffer.todo.approved": CircleCheck,
  "coffer.todo.denied": CircleX,
  "coffer.todo.expired": ClockAlert,
  "coffer.todo.superseded": Undo2,
  "coffer.todo.canceled": CircleX,
  "coffer.todo.withdrawn": Undo2,
  "lark.report.created": Flag,
  "lark.todo.dismissed": CircleX,
  "lark.todo.upheld": CircleCheck,
  "lark.todo.withdrawn": Undo2,
  "murmur.report.post": Flag,
  "murmur.report.comment": Flag,
  "murmur.todo.dismissed": CircleX,
  "murmur.todo.upheld": CircleCheck,
  "murmur.todo.canceled": CircleX,
  "murmur.todo.withdrawn": Undo2,
  "ward.sms.code": ShieldCheck,
  "ward.sms.notice": ShieldCheck,
};

// TemplateTile marks a template by the event that a service of the platform sends it for,
// or as one of an app's own.
export function TemplateTile({ name, className }: { name: string; className?: string }) {
  const Icon = isBuiltIn(name) ? eventIcons[name] : undefined;
  return <EntityIcon kind={Icon ? "event" : "template"} mark={Icon && <Icon />} className={className} />;
}

// useEvent words what a template is sent for: the events of the platform's
// services by name, and "" for what an app's backend asks for.
export function useEvent() {
  const { t } = useTranslation();
  return (template: string) => (isBuiltIn(template) ? t(`event.${template.replaceAll(".", "_") as "ward_sms_code"}`) : "");
}

export function useChannelName() {
  const { t, i18n } = useTranslation();
  return (channel: Channel) => (i18n.exists(`channel.${channel}`) ? t(`channel.${channel}`) : channel);
}

// ChannelName is a channel by icon and name; bare where a tile already marks it.
export function ChannelName({ channel, bare, className }: { channel: Channel; bare?: boolean; className?: string }) {
  const name = useChannelName();
  return (
    <span className={cn("inline-flex min-w-0 items-center gap-2 align-middle", className)}>
      {!bare && <ChannelIcon channel={channel} />}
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
