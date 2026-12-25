import { shareLook } from "@luminyra/console/lib/look";
import { nameConsoles } from "@luminyra/console/lib/products";
import { serverURL } from "@luminyra/console/lib/server";
import { SessionOver, type WardProvider } from "@luminyra/console/lib/ward";
import i18next from "i18next";

import { problem } from "./problem";
import { ward } from "./ward";

// ApiError is a refusal of bell; reason is its BELL_ code, when it has one,
// and detail bell's own words, in English, where message is the console's.
// A status of 0 is a request that got no answer.
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly reason = "",
    readonly detail = "",
  ) {
    super(message);
  }
}

// ConsoleConfig is config.json, beside index.html: the ward to sign in at,
// the app that operators sign in to (bell's console.app), and where bell's
// API is. The server is resolved against the console's own address, so "/"
// is its own origin, as behind one reverse proxy.
export interface ConsoleConfig extends WardProvider {
  server: string;
}

let settings: ConsoleConfig = { issuer: "", client_id: "", server: "" };

export async function config(): Promise<ConsoleConfig> {
  const res = await fetch(new URL("config.json", document.baseURI), { cache: "no-store" });
  // A host that answers every path with index.html, as single-page hosts
  // and the dev server do, has no config.json either.
  const json = res.headers.get("content-type")?.includes("json") ?? false;
  if (!res.ok && res.status !== 404) throw new ApiError(res.status, res.statusText);
  const cfg: Partial<ConsoleConfig & { look_domain: string; consoles: unknown }> = res.ok && json ? await res.json() : {};
  shareLook(cfg.look_domain);
  nameConsoles(cfg.consoles);
  if (!cfg.issuer || !cfg.client_id || !cfg.server) throw new Error(i18next.t("login.unconfigured"));
  settings = { issuer: cfg.issuer, client_id: cfg.client_id, server: serverURL(cfg.server, window.location.href).href };
  return settings;
}

type Query = Record<string, string | number | undefined>;

// request calls bell's admin API as the signed-in operator.
async function request<T>(method: string, path: string, { body, query }: { body?: unknown; query?: Query } = {}): Promise<T> {
  let token: string;
  try {
    token = await ward.bearer();
  } catch (e) {
    throw e instanceof SessionOver ? new ApiError(401, e.message) : e;
  }
  const url = new URL(`v1/admin/${path}`, settings.server);
  for (const [k, v] of Object.entries(query ?? {})) if (v !== undefined && v !== "") url.searchParams.set(k, String(v));
  const headers: Record<string, string> = { Authorization: `Bearer ${token}`, "Accept-Language": i18next.language?.startsWith("zh") ? "zh-CN" : "en" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  let res: Response;
  try {
    res = await fetch(url, { method, headers, credentials: "omit", body: body === undefined ? undefined : JSON.stringify(body) });
  } catch (e) {
    throw new ApiError(0, i18next.t("errors.unreachable"), "", String(e));
  }
  const text = await res.text();
  if (!res.ok) {
    const { message, reason } = problem(text);
    const detail = message || res.statusText || String(res.status);
    throw new ApiError(res.status, explain(res.status, reason, detail), reason, detail);
  }
  return (text ? JSON.parse(text) : {}) as T;
}

// explain words a refusal in the console's language: by its reason, or by its
// status, which says less; in English, bell's own words then say more.
function explain(status: number, reason: string, detail: string): string {
  if (reason && i18next.exists(`errors.${reason}`)) return i18next.t(`errors.${reason}` as "errors.BELL_NOT_RESENDABLE");
  if (!i18next.language?.startsWith("zh")) return detail;
  return i18next.t(status >= 500 ? "errors.server" : status === 429 ? "errors.busy" : status === 401 ? "errors.expired" : "errors.request");
}

export const api = {
  get: <T>(path: string, query?: Query) => request<T>("GET", path, { query }),
  post: <T>(path: string, body: unknown = {}) => request<T>("POST", path, { body }),
  put: <T>(path: string, body: unknown) => request<T>("PUT", path, { body }),
};

export const enc = encodeURIComponent;

// appPath is a path of an app of bell.
export const appPath = (app: string, rest = "") => `apps/${enc(app)}${rest}`;
export const templatePath = (app: string, name: string, rest = "") => appPath(app, `/templates/${enc(name)}${rest}`);

// operator is who signed in, and what they may do.
export const operator = () => api.get<Operator>("operator");

// --- shapes of bell's API, as api/proto defines them; protojson writes
// 64-bit numbers as strings ---

export interface Operator {
  userId: string;
  name?: string;
  admin?: boolean;
}

export interface App {
  appId: string;
  name: string;
  defaultLocale: string;
  categories?: Category[];
}

export interface Category {
  name: string;
  required?: boolean;
}

export type Channel = "CHANNEL_EMAIL" | "CHANNEL_SMS" | "CHANNEL_PUSH" | "CHANNEL_INBOX" | "CHANNEL_WEBHOOK" | "CHANNEL_WECOM" | "CHANNEL_DINGTALK" | "CHANNEL_FEISHU" | "CHANNEL_WECHAT";

export const channels: Channel[] = ["CHANNEL_INBOX", "CHANNEL_PUSH", "CHANNEL_EMAIL", "CHANNEL_SMS", "CHANNEL_WEBHOOK", "CHANNEL_WECOM", "CHANNEL_DINGTALK", "CHANNEL_FEISHU", "CHANNEL_WECHAT"];

export type DeliveryState = "PENDING" | "SENT" | "DELIVERED" | "FAILED" | "SKIPPED" | "THROTTLED" | "EXPIRED";
export const deliveryStates: DeliveryState[] = ["PENDING", "SENT", "DELIVERED", "FAILED", "SKIPPED", "THROTTLED", "EXPIRED"];

export type NotificationState = "ACCEPTED" | "PLANNED" | "FAILED";
export const notificationStates: NotificationState[] = ["ACCEPTED", "PLANNED", "FAILED"];

export interface ChannelStatus {
  channel: Channel;
  setup: "CHANNEL_SETUP_ON" | "CHANNEL_SETUP_DISABLED" | "CHANNEL_SETUP_ABSENT";
  providers?: string[];
  sender?: string;
  people?: boolean;
  groups?: string[];
  countries?: string[];
  limits?: { per: string; limit: number; windowSeconds: string }[];
  sent?: string;
  failed?: string;
  pending?: string;
  lastSentTime?: string;
  lastFailedTime?: string;
  lastFailure?: string;
}

export interface ChannelCount {
  channel: Channel;
  sent?: string;
  failed?: string;
  pending?: string;
  notSent?: string;
}

export interface Overview {
  since: string;
  channels?: ChannelCount[];
  failures?: { appId: string; channel: Channel; reason: string; count: string }[];
  accepted?: string;
  unplanned?: string;
}

export interface Recipient {
  userId?: string;
  email?: string;
  phone?: string;
  wecomUserId?: string;
  dingtalkUserId?: string;
  feishuOpenId?: string;
  wechatOpenid?: string;
  wecomGroup?: string;
  dingtalkGroup?: string;
  feishuGroup?: string;
}

export interface Delivery {
  id: string;
  channel: Channel;
  state: `DELIVERY_STATE_${DeliveryState}`;
  address?: string;
  reason?: string;
  error?: string;
  attempts?: number;
  providerId?: string;
  fallbackOf?: string;
  resendOf?: string;
  createTime: string;
  updateTime: string;
  deliverTime?: string;
}

export interface NotificationView {
  appId: string;
  notification: {
    id: string;
    recipient?: Recipient;
    template: string;
    category: string;
    data?: Record<string, string>;
    locale?: string;
    idempotencyKey?: string;
    state: `NOTIFICATION_STATE_${NotificationState}`;
    createTime: string;
    expireTime?: string;
    deliveries?: Delivery[];
    templateVersion?: number;
  };
  dataHidden?: boolean;
  resendable?: string[];
}

export interface TemplateText {
  locale: string;
  channel: Channel;
  subject?: string;
  text?: string;
  html?: string;
  title?: string;
  body?: string;
}

export interface TemplateContent {
  category?: string;
  channels?: Channel[];
  fallbacks?: { channel: Channel; fallback: Channel }[];
  sms?: { template?: string; params?: string[] } | null;
  wechat?: { template?: string; params?: Record<string, string>; url?: string } | null;
  texts?: TemplateText[];
}

export interface Template {
  name: string;
  content?: TemplateContent;
  revision: string;
  liveVersion?: number;
  latestVersion?: number;
  createTime: string;
  updateTime: string;
  problems?: string[];
}

export interface TemplateVersion {
  name: string;
  version: number;
  content?: TemplateContent;
  revision: string;
  live?: boolean;
  createTime: string;
  problems?: string[];
}

export interface ConfiguredTemplate {
  name: string;
  content: TemplateContent;
}

export interface ChannelPreview {
  channel: Channel;
  subject?: string;
  text?: string;
  html?: string;
  title?: string;
  body?: string;
  providerTemplate?: string;
  providerParams?: Record<string, string>;
  error?: string;
}

export interface Preview {
  locale: string;
  channels?: ChannelPreview[];
  problems?: string[];
}

export interface TestOutcome {
  state: "TEST_STATE_SENT" | "TEST_STATE_FAILED" | "TEST_STATE_UNKNOWN";
  error?: string;
  providerId?: string;
}

export interface Preferences {
  locale?: string;
  timeZone?: string;
  quietHours?: { start?: string; end?: string } | null;
  optOuts?: { category: string; channel?: Channel | "CHANNEL_UNSPECIFIED" }[];
}

export interface AuditEvent {
  id: string;
  appId?: string;
  time: string;
  actorKind: string;
  actorId: string;
  action: string;
  resourceType: string;
  resourceId: string;
  outcome: string;
  reason?: string;
  attributes?: Record<string, string>;
  clientIp?: string;
}
