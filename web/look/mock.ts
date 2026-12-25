import type { ServerResponse } from "node:http";
import type { Connect, Plugin } from "vite";

import type { App, AppSettings, AuditEvent, Channel, ChannelSettings, ChannelStatus, ChannelVersion, ConfiguredTemplate, Delivery, InboxItem, NotificationView, Overview, Preferences, Template, TemplateContent } from "../src/lib/api.ts";

// mock answers as bell's admin API does, with made-up data, for looking at
// the console without a bell or a ward. Changes are accepted and forgotten.
// The cookie "look" shows the console's other states: empty, error, slow,
// denied, viewer, who may only read, fresh, a bell just installed whose app
// has no email channel, or none, one that serves no app yet.

const start = Date.now();
const hour = 3_600_000;
const at = (hours: number) => new Date(start - hours * hour).toISOString();

const categories = [{ name: "security", required: true, builtin: true }, { name: "billing", builtin: true }, { name: "approvals", builtin: true }, { name: "reports", builtin: true }, { name: "digest" }, { name: "orders" }];
// ward's word on its apps: the first has an icon, and that of the second
// cannot be had.
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const notes = "01a2a202-8d51-76f5-a2d8-edf9261bb394";
const wardApps = (url: URL) => ({ apps: [{ app_id: shop, name: "山隅书店" }, { app_id: notes, name: "Fieldnotes" }].filter((a) => url.searchParams.getAll("app_id").includes(a.app_id)).map((a) => ({ ...a, icon_url: `${url.origin}/oauth2/apps/${a.app_id}/icon/look/128.png` })) });
const wardIcon = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#0f766e"/><path d="M12 20l18 5v24l-18-5zM52 20l-18 5v24l18-5z" fill="#fff"/></svg>';

const apps: App[] = [
  { appId: shop, name: "山隅书店", defaultLocale: "zh-CN", categories, enabled: true },
  { appId: notes, name: "Fieldnotes", defaultLocale: "en", categories, enabled: true },
  { appId: "77617264-0000-8000-8000-636f6e736f6c", name: "Luminyra 控制台", defaultLocale: "zh-CN", categories, enabled: true, operators: true, wardKeyRefused: true },
];

// What waits for the operator, or did.
const todo = (n: number, template: string, title: string, body: string, ago: number, more: Partial<InboxItem> = {}): InboxItem => ({ id: `todo-${n}`, template, title, body, createTime: at(ago), data: { url: "https://console.example.com/#/reports/" + n }, ...more });
const todos: InboxItem[] = [
  todo(1, "lark.report.created", "山隅书店 有消息被举报", "理由：spam。请到 lark 控制台处理。", 0.4),
  todo(2, "murmur.report.comment", "Fieldnotes 有评论被举报", "理由：abuse。请到 murmur 控制台处理。", 2),
  todo(3, "coffer.approval.requested", "待批准：github.release.create", "使用凭据「发布机器人」。请在截止前到 coffer 批准或拒绝。", 3, { readTime: at(2.5), expireTime: at(-1) }),
  todo(4, "lark.report.created", "举报已处理：山隅书店", "理由：harassment。无需再处理。", 20, { readTime: at(19), closeTime: at(18), outcome: "upheld" }),
  todo(5, "murmur.report.post", "举报已驳回：Fieldnotes", "理由：other。无需再处理。", 44, { readTime: at(40), closeTime: at(39), outcome: "dismissed" }),
];

const text = (locale: string, channel: Channel, title: string, body: string) => (channel === "CHANNEL_EMAIL" ? { locale, channel, subject: title, text: body } : channel === "CHANNEL_SMS" ? { locale, channel, text: `${title}：${body}` } : { locale, channel, title, body });
const content = (category: string, channels: Channel[], title: string, body: string, fallbacks: TemplateContent["fallbacks"] = []): TemplateContent => ({
  category, channels, fallbacks,
  texts: [...new Set([...channels, ...fallbacks.map((f) => f.fallback)])].flatMap((c) => [text("zh-CN", c, title, body), text("en", c, title, body)]),
});
const configured: ConfiguredTemplate[] = [
  { name: "till.invoice.payment_failed", content: content("billing", ["CHANNEL_EMAIL", "CHANNEL_INBOX", "CHANNEL_PUSH"], "{plan} 订阅扣款失败", "本期 {amount} {currency} 扣款失败，请更换付款方式。") },
  { name: "till.payment.receipt", content: content("billing", ["CHANNEL_EMAIL", "CHANNEL_INBOX"], "付款成功：{amount} {currency}", "已收到您为 {description} 支付的款项。") },
  { name: "till.refund.succeeded", content: content("billing", ["CHANNEL_EMAIL", "CHANNEL_INBOX"], "已退款 {amount} {currency}", "款项已退还，银行入账可能需要几天。") },
  { name: "ward.sms.code", content: content("security", ["CHANNEL_SMS"], "【{app}】验证码", "{code}，{minutes} 分钟内有效") },
];
const own: Template[] = [
  { name: "order.shipped", content: content("orders", ["CHANNEL_PUSH", "CHANNEL_INBOX"], "{order} 已发货", "预计 {day} 送达。", [{ channel: "CHANNEL_PUSH", fallback: "CHANNEL_SMS" }]), revision: "7", liveVersion: 3, latestVersion: 3, createTime: at(1900), updateTime: at(52) },
  { name: "digest.weekly", content: content("digest", ["CHANNEL_EMAIL"], "本周新书", "{count} 本新书上架。"), revision: "4", liveVersion: 2, latestVersion: 2, createTime: at(1500), updateTime: at(190) },
  { name: "stock.back", content: content("orders", ["CHANNEL_PUSH"], "{title} 到货了", ""), revision: "2", liveVersion: 0, latestVersion: 0, createTime: at(30), updateTime: at(5), problems: [`template "stock.back": the default locale lacks stock.back.push.body`, `template "stock.back": category "arrivals" is not in categories`] },
];

// A made-up run of numbers that is the same at every start.
let seed = 7;
const random = () => ((seed = (seed * 16807) % 2147483647) - 1) / 2147483646;
const pick = <T>(xs: [T, number][]): T => {
  let n = random() * xs.reduce((s, [, w]) => s + w, 0);
  return xs.find(([, w]) => (n -= w) <= 0)?.[0] ?? xs[0][0];
};

const refusals: Record<string, string> = {
  CHANNEL_EMAIL: "smtp: 550 5.1.1 <lin@old-mail.example.com>: Recipient address rejected: User unknown",
  CHANNEL_SMS: "aliyun: isv.MOBILE_NUMBER_ILLEGAL: the number is not valid",
  CHANNEL_PUSH: "apns: 410 Unregistered: the device token is inactive for the topic",
  CHANNEL_INBOX: "bell: the inbox could not be written",
};
const lost: Record<string, string> = { ...refusals, CHANNEL_EMAIL: "dial tcp 203.0.113.25:587: connect: connection timed out", CHANNEL_SMS: "aliyun: 503 Service Unavailable" };
const from: Record<string, [string, number][]> = {
  [shop]: [["till.payment.receipt", 30], ["order.shipped", 28], ["ward.sms.code", 16], ["digest.weekly", 14], ["till.refund.succeeded", 5], ["till.invoice.payment_failed", 6]],
  [notes]: [["till.payment.receipt", 20], ["ward.sms.code", 30], ["till.invoice.payment_failed", 4]],
};

let made = 0;
function notification(app: string, ago: number): NotificationView {
  const n = ++made;
  const name = pick(from[app]);
  const c = (own.find((x) => x.name === name) ?? configured.find((x) => x.name === name))!.content!;
  const id = `01KD5N${String(n).padStart(6, "0")}QW8ZT3`;
  // Some of them are to one whom the made-up ward knows too.
  const user = n % 23 === 20 ? "01a2a202-8db2-72e1-b280-002527dc3780" : `usr_${1000 + ((n * 37) % 400)}`;
  const created = at(ago);
  const deliveries: Delivery[] = [];
  // The mail server was away for a while two days ago.
  const away = ago > 49 && ago < 56;
  const add = (channel: Channel, over: Partial<Delivery> = {}): Delivery => {
    const absent = app === notes && channel === "CHANNEL_EMAIL";
    const state = absent ? "SKIPPED" : away && channel === "CHANNEL_EMAIL" ? "FAILED" : ago < 0.3 && channel !== "CHANNEL_INBOX" ? "PENDING" : pick<string>([["DELIVERED", channel === "CHANNEL_INBOX" ? 99 : 45], ["SENT", channel === "CHANNEL_INBOX" ? 0 : 45], ["FAILED", channel === "CHANNEL_INBOX" ? 0 : channel === "CHANNEL_PUSH" ? 7 : 3], ["SKIPPED", channel === "CHANNEL_INBOX" ? 0 : 6], ["THROTTLED", channel === "CHANNEL_SMS" ? 3 : 0]]);
    const reason = state === "SKIPPED" ? (absent ? "not_configured" : channel === "CHANNEL_PUSH" ? pick<string>([["no_devices", 3], ["opted_out", 1]]) : pick<string>([["opted_out", 2], ["no_address", 1]])) : state === "FAILED" ? (away || random() < 0.35 ? "error" : "refused") : state === "THROTTLED" ? "rate_limited" : undefined;
    const d: Delivery = {
      id: `${id}-${deliveries.length + 1}`, channel, state: `DELIVERY_STATE_${state}` as Delivery["state"], reason,
      address: state === "SKIPPED" ? undefined : channel === "CHANNEL_EMAIL" ? "lin@old-mail.example.com" : channel === "CHANNEL_SMS" ? "+8613800138000" : undefined,
      error: state === "FAILED" ? (reason === "error" ? lost : refusals)[channel] : undefined,
      attempts: state === "SKIPPED" || state === "THROTTLED" ? 0 : reason === "error" ? 8 : 1,
      providerId: state === "SENT" || state === "DELIVERED" ? (channel === "CHANNEL_INBOX" ? undefined : `msg-${n}`) : undefined,
      createTime: new Date(Date.parse(created) + 900).toISOString(), updateTime: new Date(Date.parse(created) + (state === "PENDING" || state === "SKIPPED" ? 900 : reason === "error" ? 1_560_000 : 3_400)).toISOString(), ...over,
    };
    deliveries.push(d);
    return d;
  };
  const accepted = n < 4;
  const dropped = n % 211 === 0;
  if (!accepted && !dropped) {
    for (const ch of c.channels ?? []) {
      const d = add(ch);
      const next = c.fallbacks?.find((f) => f.channel === ch)?.fallback;
      if (next && /FAILED|SKIPPED/.test(d.state)) add(next, { fallbackOf: d.id });
    }
  }
  return {
    appId: app,
    notification: { id, template: name, category: c.category!, recipient: name === "ward.sms.code" ? { phone: "+8613800138000" } : { userId: user }, idempotencyKey: name.startsWith("till.") ? `till:evt_${n}` : name.startsWith("ward.") ? `ward:msg_${n}` : `order-${88000 + n}`, locale: app === shop ? "zh-CN" : "en", state: accepted ? "NOTIFICATION_STATE_ACCEPTED" : dropped ? "NOTIFICATION_STATE_FAILED" : "NOTIFICATION_STATE_PLANNED", createTime: created, templateVersion: name === "order.shipped" ? 3 : undefined, deliveries },
    resendable: deliveries.filter((d) => /FAILED|THROTTLED/.test(d.state)).map((d) => d.id),
  };
}

const all: NotificationView[] = Array.from({ length: 960 }, (_, i) => notification(i % 6 === 5 ? notes : shop, 0.02 + (i / 960) ** 1.35 * 24 * 30));
// One whose way is worth following: push had no device, the text failed and
// was sent again.
const story = all.find((v) => v.notification.template === "order.shipped" && v.notification.createTime < at(3))!;
{
  const t0 = Date.parse(story.notification.createTime);
  const t = (s: number) => new Date(t0 + s * 1000).toISOString();
  const id = story.notification.id;
  story.notification.data = { order: "88213", day: "12 月 26 日" };
  story.notification.deliveries = [
    { id: `${id}-1`, channel: "CHANNEL_PUSH", state: "DELIVERY_STATE_SKIPPED", reason: "no_devices", attempts: 0, createTime: t(1), updateTime: t(1) },
    { id: `${id}-2`, channel: "CHANNEL_INBOX", state: "DELIVERY_STATE_DELIVERED", attempts: 1, createTime: t(1), updateTime: t(2) },
    { id: `${id}-3`, channel: "CHANNEL_SMS", state: "DELIVERY_STATE_FAILED", reason: "error", error: lost.CHANNEL_SMS, address: "+8613800138000", attempts: 8, fallbackOf: `${id}-1`, createTime: t(2), updateTime: t(1560) },
    { id: `${id}-4`, channel: "CHANNEL_SMS", state: "DELIVERY_STATE_FAILED", reason: "refused", error: refusals.CHANNEL_SMS, address: "+8613800138000", attempts: 1, resendOf: `${id}-3`, createTime: t(3900), updateTime: t(3903) },
  ];
  story.resendable = [`${id}-4`];
}

const sent = (d: Delivery) => d.state === "DELIVERY_STATE_SENT" || d.state === "DELIVERY_STATE_DELIVERED";
const every: Channel[] = ["CHANNEL_INBOX", "CHANNEL_PUSH", "CHANNEL_EMAIL", "CHANNEL_SMS", "CHANNEL_WEBHOOK", "CHANNEL_WECOM", "CHANNEL_DINGTALK", "CHANNEL_FEISHU", "CHANNEL_WECHAT"];
const deliveriesOf = (app: string, since: string) => all.filter((v) => (!app || v.appId === app) && v.notification.createTime >= since).flatMap((v) => (v.notification.deliveries ?? []).map((d) => ({ app: v.appId, d })));

function channelsOf(app: string): ChannelStatus[] {
  const list = deliveriesOf(app, at(168));
  return every.map((channel): ChannelStatus => {
    const mine = list.filter((x) => x.d.channel === channel).map((x) => x.d);
    const setup = channel === "CHANNEL_WEBHOOK" && app === shop ? "CHANNEL_SETUP_DISABLED" : channel === "CHANNEL_FEISHU" && app === shop ? "CHANNEL_SETUP_ON" : channel === "CHANNEL_INBOX" || channel === "CHANNEL_PUSH" || channel === "CHANNEL_SMS" || (channel === "CHANNEL_EMAIL" && app === shop) ? "CHANNEL_SETUP_ON" : "CHANNEL_SETUP_ABSENT";
    const failed = mine.filter((d) => d.state === "DELIVERY_STATE_FAILED");
    return {
      channel, setup, sent: String(mine.filter(sent).length), failed: String(failed.length), pending: String(mine.filter((d) => d.state === "DELIVERY_STATE_PENDING").length),
      ...(setup !== "CHANNEL_SETUP_ABSENT" && {
        version: setUp[channel]?.version, updateTime: setUp[channel]?.updateTime, groups: channel === "CHANNEL_FEISHU" ? ["ops"] : undefined,
        ...(channel === "CHANNEL_PUSH" && app === shop && { problem: setUp.CHANNEL_PUSH!.problem, versionInUse: 1 }),
        providers: channel === "CHANNEL_EMAIL" ? ["smtp"] : channel === "CHANNEL_SMS" ? ["aliyun"] : channel === "CHANNEL_PUSH" ? ["apns", "fcm"] : undefined,
        sender: channel === "CHANNEL_EMAIL" ? "山隅书店 <noreply@example.com>" : channel === "CHANNEL_SMS" ? "山隅书店" : channel === "CHANNEL_WEBHOOK" ? "hooks.example.com" : undefined,
        countries: channel === "CHANNEL_SMS" ? ["+86"] : undefined,
        limits: channel === "CHANNEL_SMS" ? [{ per: "recipient", limit: 5, windowSeconds: "3600" }] : undefined,
      }),
      lastSentTime: mine.find(sent)?.updateTime, lastFailedTime: failed[0]?.updateTime, lastFailure: failed[0]?.reason, lastError: failed[0]?.error,
    };
  });
}

// How the shop's channels are set up. Push has settings that cannot be opened,
// so that the version before them sends.
const ago = (days: number) => at(days * 24);
const setUp: Partial<Record<Channel, ChannelSettings>> = {
  CHANNEL_INBOX: { channel: "CHANNEL_INBOX", enabled: true, revision: "1", version: 1, latestVersion: 1, createTime: ago(80), updateTime: ago(80) },
  CHANNEL_EMAIL: { channel: "CHANNEL_EMAIL", enabled: true, revision: "4", version: 3, latestVersion: 3, settings: { addr: "smtp.example.com:587", security: "starttls", from: "山隅书店 <noreply@example.com>", username: "noreply@example.com" }, secretHints: { password: "••••tery" }, createTime: ago(80), updateTime: ago(3) },
  CHANNEL_SMS: { channel: "CHANNEL_SMS", enabled: true, revision: "2", version: 1, latestVersion: 1, settings: { "aliyun.access_key_id": "LTAI5tExample", "aliyun.sign_name": "山隅书店", countries: "+86" }, secretHints: { "aliyun.access_key_secret": "••••9fQ2" }, createTime: ago(60), updateTime: ago(60) },
  CHANNEL_PUSH: { channel: "CHANNEL_PUSH", enabled: true, revision: "3", version: 2, latestVersion: 2, settings: { "apns.team_id": "ABCDE12345", "apns.key_id": "XYZ9876543", "apns.topic": "com.example.shop" }, secretHints: { "apns.key": "••••", "fcm.credentials": "••••" }, problem: "The stored secrets cannot be opened with the keys of [secrets] in bell's configuration.", createTime: ago(50), updateTime: ago(1) },
  CHANNEL_WEBHOOK: { channel: "CHANNEL_WEBHOOK", enabled: false, revision: "2", version: 1, latestVersion: 1, settings: { events: "inbox.*" }, secretHints: { url: "https://hooks.example.com/…", secret: "••••Zk4=" }, createTime: ago(20), updateTime: ago(9) },
  CHANNEL_FEISHU: { channel: "CHANNEL_FEISHU", enabled: true, revision: "1", version: 1, latestVersion: 1, secretHints: { "groups.ops.url": "https://open.feishu.cn/…", "groups.ops.secret": "••••" }, createTime: ago(12), updateTime: ago(12) },
};
const versions = (c: ChannelSettings): ChannelVersion[] =>
  Array.from({ length: c.latestVersion ?? 1 }, (_, i) => {
    const version = (c.latestVersion ?? 1) - i;
    return { version, live: version === c.version, settings: version === c.version ? c.settings : { ...c.settings, ...(c.settings?.addr && { addr: "mail.old.example.com:465", security: "tls" }) }, secretHints: version === c.version ? c.secretHints : { ...c.secretHints, ...(c.secretHints?.password && { password: "••••orse" }) }, createTime: ago(3 + i * 30), createdBy: version === 1 ? "import" : i ? "usr_tomas" : "usr_linxia" };
  });
const keys = [
  { keyId: "k1", name: "shop-api", hint: "bk_••••cdef", createTime: ago(80), createdBy: "import" },
  { keyId: "k2", name: "template-publisher", hint: "bk_••••71aa", admin: true, createTime: ago(14), createdBy: "usr_linxia" },
];
const unread = "The stored settings cannot be read. Somebody may have changed them in the database, or a later version of bell. The log says more. Save them anew.";
const appSettings = (a: App): AppSettings => ({ app: a.appId === notes ? { ...a, problem: unread, stopped: true, defaultLocale: "" } : a, revision: "5", categories: [{ name: "digest" }, { name: "orders" }], limits: a.appId === shop ? [{ channel: "CHANNEL_SMS", per: "recipient", limit: 5, windowSeconds: "3600" }] : [], wardKeyHint: a.appId === shop ? "••••8d1c" : "", createTime: ago(80), updateTime: ago(3) });

function overview(app: string, hours: number): Overview {
  const since = at(hours);
  const list = deliveriesOf(app, since);
  const n = (test: (d: Delivery) => boolean, channel: Channel) => String(list.filter((x) => x.d.channel === channel && test(x.d)).length);
  const failures = new Map<string, number>();
  for (const { app: a, d } of list) if (d.state === "DELIVERY_STATE_FAILED") failures.set(`${a} ${d.channel} ${d.reason}`, (failures.get(`${a} ${d.channel} ${d.reason}`) ?? 0) + 1);
  const views = all.filter((v) => (!app || v.appId === app) && v.notification.createTime >= since);
  return {
    since,
    channels: every.filter((c) => list.some((x) => x.d.channel === c)).map((channel) => ({ channel, sent: n(sent, channel), failed: n((d) => d.state === "DELIVERY_STATE_FAILED", channel), pending: n((d) => d.state === "DELIVERY_STATE_PENDING", channel), notSent: n((d) => /SKIPPED|THROTTLED|EXPIRED/.test(d.state), channel) })),
    failures: [...failures].sort((a, b) => b[1] - a[1]).slice(0, 10).map(([k, count]) => { const [appId, channel, reason] = k.split(" "); return { appId, channel: channel as Channel, reason, count: String(count) }; }),
    accepted: String(views.filter((v) => v.notification.state === "NOTIFICATION_STATE_ACCEPTED").length),
    unplanned: String(views.filter((v) => v.notification.state === "NOTIFICATION_STATE_FAILED").length),
  };
}

const preferences: Preferences = { locale: "zh-CN", timeZone: "Asia/Shanghai", quietHours: { start: "22:00", end: "07:00" }, optOuts: [{ category: "digest" }, { category: "orders", channel: "CHANNEL_SMS" }, { category: "security", channel: "CHANNEL_EMAIL" }] };
const audit: AuditEvent[] = [
  { id: "a0", appId: shop, time: at(1), actorKind: "user", actorId: "usr_linxia", action: "channel.update", resourceType: "channel", resourceId: "email", outcome: "success", attributes: { version: "3", fields: "addr, password" }, clientIp: "203.0.113.8" },
  { id: "a4", appId: shop, time: at(1.5), actorKind: "user", actorId: "usr_linxia", action: "key.create", resourceType: "key", resourceId: "k2", outcome: "success", attributes: { name: "template-publisher", admin: "true" } },
  { id: "a1", appId: shop, time: at(2), actorKind: "user", actorId: "usr_linxia", action: "delivery.resend", resourceType: "notification", resourceId: story.notification.id, outcome: "success", clientIp: "203.0.113.8" },
  { id: "a2", appId: shop, time: at(5), actorKind: "user", actorId: "usr_linxia", action: "template.test", resourceType: "template", resourceId: "stock.back", outcome: "failed", reason: "smtp: 535 5.7.8 Authentication failed", attributes: { channel: "email", address: "l***@example.com" } },
  { id: "a3", appId: shop, time: at(52), actorKind: "user", actorId: "usr_tomas", action: "template.publish", resourceType: "template", resourceId: "order.shipped", outcome: "success", attributes: { version: "3", previous: "2" } },
];

type Body = Record<string, string | number | undefined>;

function answer(path: string, q: URLSearchParams, body: Body, fresh: boolean, method = "GET"): unknown {
  const p = decodeURIComponent(path).replace(/^\/v1\/admin\//, "");
  const served = fresh ? apps.slice(0, 1) : apps;
  if (p === "operator") return { userId: "usr_linxia", name: "林夏", admin: true };
  if (p === "inbox") return { items: todos, unreadCount: "2" };
  if (p === "inbox/notices") return { email: true, push: true, channels: ["CHANNEL_EMAIL"], ...(method === "PUT" ? { email: false, push: false, ...body } : {}) };
  if (p === "inbox:markRead") return { unreadCount: "0" };
  if (p === "apps") return { apps: served };
  if (p === "overview") return fresh ? { since: at(Number(q.get("hours"))) } : overview(q.get("appId") ?? "", Number(q.get("hours") ?? 24));
  if (p === "builtinTemplates") return { templates: configured };
  if (p === "audit") return { events: fresh ? [] : audit.filter((e) => [["appId", e.appId], ["actorId", e.actorId], ["action", e.action], ["resourceId", e.resourceId]].every(([k, v]) => !q.get(k!) || q.get(k!) === v)) };
  if (p === "notifications:search") {
    const size = Number(body.pageSize ?? 20), skip = Number(body.pageToken || 0);
    const found = fresh ? [] : all.filter(({ appId, notification: n }) => (!body.appId || appId === body.appId) && (!body.template || n.template === body.template) && (!body.state || n.state === body.state) && (!body.recipient || Object.values(n.recipient ?? {}).includes(body.recipient)) && (!body.since || n.createTime >= String(body.since)) && (!body.until || n.createTime < String(body.until)) && ((!body.channel && !body.deliveryState) || n.deliveries?.some((d) => (!body.channel || d.channel === body.channel) && (!body.deliveryState || d.state === body.deliveryState))));
    return { notifications: found.slice(skip, skip + size).map((v) => ({ ...v, notification: { ...v.notification, data: undefined } })), nextPageToken: found.length > skip + size ? String(skip + size) : "" };
  }
  if (p.startsWith("notifications/")) return all.find((v) => p.endsWith(v.notification.id));
  const [, app, slash, rest] = /^apps\/([^/:]+)(\/?)(.*)$/.exec(p) ?? [];
  if (!served.some((a) => a.appId === app)) return undefined;
  if (!slash && !rest) return appSettings(served.find((a) => a.appId === app)!);
  if (rest === "channels") return { channels: fresh ? channelsOf(notes).map((c) => ({ channel: c.channel, setup: c.channel === "CHANNEL_INBOX" ? "CHANNEL_SETUP_ON" : "CHANNEL_SETUP_ABSENT" })) : channelsOf(app).filter((c) => !served.find((a) => a.appId === app)?.operators || ["CHANNEL_INBOX", "CHANNEL_EMAIL", "CHANNEL_PUSH"].includes(c.channel)) };
  if (rest === "keys") return method === "POST" ? { key: keys[0], secret: "bk_look0123456789abcdef0123456789abcdef" } : { keys: fresh ? [] : keys };
  if (rest.startsWith("channels/") || rest === ":setWardKey" || rest.startsWith("keys/")) {
    const [, name = "", tail = ""] = /^channels\/(\w+)(.*)$/.exec(rest) ?? [];
    const one = app === shop && !fresh ? setUp[name as Channel] : name === "CHANNEL_INBOX" ? setUp.CHANNEL_INBOX : undefined;
    if (tail === ":test") return { state: "TEST_STATE_FAILED", error: "smtp: 535 5.7.8 Authentication failed" };
    if (tail === "/versions") return { versions: one ? versions(one) : [] };
    return method === "GET" ? one : {};
  }
  if (/^users\/.*\/preferences$/.test(rest)) return rest.includes("usr_none") || fresh ? {} : preferences;
  if (rest === "templates") return { templates: app === shop && !fresh ? own.map((x) => ({ ...x, problems: undefined })) : [] };
  const [, name, tail] = /^templates\/([^/:]+)(.*)$/.exec(rest) ?? [];
  const mine = app === shop && !fresh ? own.find((x) => x.name === name) : undefined;
  if (tail === "") return mine;
  if (tail === "/versions") return { versions: Array.from({ length: mine?.latestVersion ?? 0 }, (_, i) => ({ name, version: (mine!.latestVersion ?? 0) - i, revision: String(7 - i), live: i === 0, createTime: at(60 + i * 300) })) };
  if (tail?.startsWith("/versions/")) return { name, version: Number(tail.slice(10)), content: mine?.content, revision: mine?.revision, createTime: at(60) };
  if (tail === ":preview") {
    const c = (body as unknown as { content: TemplateContent }).content;
    return { locale: body.locale, channels: (c.texts ?? []).filter((x) => x.locale === body.locale).map((x) => ({ ...x, locale: undefined })), problems: mine?.problems };
  }
  if (tail === ":sendTest") return { state: "TEST_STATE_FAILED", error: "smtp: 535 5.7.8 Authentication failed" };
  return undefined;
}

// empty is what a bell answers whose app has sent nothing.
const empty = (v: object): object => ("since" in v ? { since: (v as Overview).since } : Object.fromEntries(Object.entries(v).map(([k, x]) => [k, Array.isArray(x) && k !== "apps" && k !== "channels" && k !== "categories" ? [] : x])));

const b64 = (v: object) => Buffer.from(JSON.stringify(v)).toString("base64url");

const json = (res: ServerResponse, v: unknown, status = 200) => {
  res.statusCode = status;
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(v));
};

// api is bell's admin API alone. A state other than the usual is in the
// address, as /look-error/v1/admin/apps. bridge's preview has it too.
export const api: Connect.NextHandleFunction = async (req, res, next) => {
  const url = new URL(req.url ?? "/", "http://look");
  const [, state, rest] = /^(?:\/look-(\w+))?(\/v1\/.*)$/.exec(url.pathname) ?? [];
  if (!rest) return next();
  let sent = "";
  for await (const chunk of req) sent += chunk;
  if (state === "guest" && !rest.includes("/inbox")) return json(res, { type: "BELL_FORBIDDEN", detail: "no role in the console" }, 403);
  if (state === "denied") return json(res, { type: "BELL_FORBIDDEN", detail: "no role in the console" }, 403);
  const gate = rest.endsWith("/operator") || rest.endsWith("/apps");
  if (state === "slow" && !gate) return;
  if (state === "error" && !gate) return json(res, { title: "Internal Server Error", detail: "pq: connection refused" }, 500);
  const found = answer(rest, url.searchParams, sent ? (JSON.parse(sent) as Body) : {}, state === "fresh", req.method);
  if (found === undefined) return json(res, /channels\/\w+$/.test(rest) ? { type: "BELL_UNKNOWN_CHANNEL", detail: "The app has not set up that channel." } : { type: "BELL_NOT_FOUND", detail: "not found" }, 404);
  if (state === "none" && rest.endsWith("/apps")) return json(res, { apps: [] });
  json(res, rest.endsWith("/operator") && state === "viewer" ? { ...(found as object), admin: false } : state === "empty" ? empty(found as object) : found);
};

export function mock(): Plugin {
  const handle: Connect.NextHandleFunction = async (req, res, next) => {
    const url = new URL(req.url ?? "/", `http://${req.headers.host}`);
    // The API's requests carry no cookies: the state goes in their address.
    const picked = /(?:^|; )look=(\w+)/.exec(req.headers.cookie ?? "")?.[1];
    if (url.pathname === "/oauth2/apps") return json(res, wardApps(url));
    if (url.pathname.startsWith(`/oauth2/apps/${shop}/icon/`)) return void res.writeHead(200, { "Content-Type": "image/svg+xml" }).end(wardIcon);
    if (url.pathname.startsWith("/oauth2/apps/")) return void res.writeHead(404).end();
    if (url.pathname === "/config.json") return json(res, { issuer: url.origin, client_id: "look", server: picked ? `/look-${picked}/` : "/" });
    // A ward that lets everyone in at once: the nonce comes back in the code.
    const there = (p: string) => `${url.origin}/oauth2/${p}`;
    if (url.pathname === "/.well-known/openid-configuration") return json(res, { issuer: url.origin, authorization_endpoint: there("authorize"), token_endpoint: there("token"), end_session_endpoint: there("logout") });
    if (url.pathname === "/oauth2/token") {
      let form = "";
      for await (const chunk of req) form += chunk;
      const nonce = Buffer.from(new URLSearchParams(form).get("code") ?? "", "base64url").toString();
      return json(res, { access_token: "look", token_type: "Bearer", expires_in: 86_400, id_token: `${b64({ alg: "none" })}.${b64({ iss: url.origin, aud: "look", nonce, sub: "look", exp: Math.floor(Date.now() / 1000) + 86_400 })}.` });
    }
    if (url.pathname.startsWith("/oauth2/")) {
      const to = new URL(url.searchParams.get("redirect_uri") ?? "/", url.origin);
      if (url.searchParams.has("nonce")) to.searchParams.set("code", Buffer.from(url.searchParams.get("nonce")!).toString("base64url"));
      to.searchParams.set("state", url.searchParams.get("state") ?? "");
      return void res.writeHead(302, { Location: to.href }).end();
    }
    api(req, res, next);
  };
  return {
    name: "bell-mock",
    configureServer: (server) => void server.middlewares.use(handle),
    configurePreviewServer: (server) => void server.middlewares.use(handle),
  };
}
