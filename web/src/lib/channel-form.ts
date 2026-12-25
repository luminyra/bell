import type { Channel, ChannelSettings } from "./api.ts";
import table from "./channel-settings.json" with { type: "json" };

// How the settings of each channel are filled in: channel-settings.json lists
// them, as bell has them, and this turns what bell answers into a draft and a
// draft into what bell takes. bell checks a save itself; what is wrong here is
// only what can be said beside a field before asking.

export interface Setting {
  // name is bell's. The entry of a map is a star in it, as in groups.*.url.
  name: string;
  // part is what it belongs to, when its name does not begin with that.
  part?: string;
  secret?: boolean;
  required?: boolean;
  // more is a setting that few need, which is folded away.
  more?: boolean;
  // to says that secrets are sent to the server that it names.
  to?: boolean;
  kind?: "choice" | "lines" | "list" | "events" | "signing" | "switch" | "unseen";
  format?: "server" | "url" | "https" | "number" | "phone" | "duration";
  choices?: string[];
  example?: string;
}

export interface ChannelForm {
  // pick says how many of the parts there may be; without parts it is unset.
  pick?: "one" | "any";
  parts?: string[];
  settings: Setting[];
}

export const formOf = (channel: Channel) => (table as unknown as Record<Channel, ChannelForm>)[channel];

// Field is a setting of a draft, by its whole name: groups.ops.url.
export interface Field extends Setting {
  setting: string;
  in: string;
}

export interface Draft {
  parts: string[];
  // groups are the names of a chat channel's group robots.
  groups: string[];
  values: Record<string, string>;
  // secrets are the new ones, and kept the names of those that stay.
  secrets: Record<string, string>;
  kept: string[];
}

const partOf = (form: ChannelForm, s: Setting) => s.part ?? form.parts?.find((p) => s.name.startsWith(`${p}.`)) ?? "";
const prefix = (name: string) => name.slice(0, name.lastIndexOf(".") + 1);

export function draftOf(form: ChannelForm, saved?: Pick<ChannelSettings, "settings" | "secretHints">): Draft {
  const values = { ...saved?.settings };
  const kept = Object.keys(saved?.secretHints ?? {});
  const names = [...Object.keys(values), ...kept];
  const groups = [...new Set(names.filter((n) => n.startsWith("groups.")).map((n) => n.slice(7, n.lastIndexOf("."))))].sort();
  const used = (form.parts ?? []).filter((p) => (p === "groups" ? groups.length > 0 : form.settings.some((s) => partOf(form, s) === p && names.includes(s.name))));
  return { parts: used.length ? used : (form.parts?.slice(0, 1) ?? []), groups, values, secrets: {}, kept };
}

// fieldsOf lists the fields of what is picked, in the order of the form.
export function fieldsOf(form: ChannelForm, draft: Draft): Field[] {
  return form.settings.flatMap((s): Field[] => {
    const part = partOf(form, s);
    if (part && !draft.parts.includes(part)) return [];
    if (!s.name.includes("*")) return [{ ...s, setting: s.name, in: part }];
    return draft.groups.map((g) => ({ ...s, setting: s.name, name: s.name.replace("*", g), in: part }));
  });
}

// again says whether a kept secret has to be given anew, as it would now go to
// another server than the one that it was given for.
export function again(form: ChannelForm, draft: Draft, saved: Pick<ChannelSettings, "settings"> | undefined, secret: string): boolean {
  return draft.kept.includes(secret) && form.settings.some((s) => s.to && prefix(s.name) === prefix(secret) && (saved?.settings?.[s.name] ?? "") !== (draft.values[s.name] ?? "").trim());
}

export type Mistake = "required" | "again" | "pick" | "groups" | "one" | "both" | "server" | "url" | "https" | "number" | "phone" | "duration";

const formats: Record<NonNullable<Setting["format"]>, RegExp> = {
  server: /^(\[[0-9a-f:.]+\]|[^\s:/]+):\d{1,5}$/i,
  url: /^https?:\/\/[^\s/]+/i,
  https: /^https:\/\/[^\s/]+/i,
  number: /^\d+$/,
  phone: /^\+\d{5,15}$/,
  duration: /^(\d+(\.\d+)?(ms|s|m|h))+$/,
};

// mistakes says what is wrong with a draft by the name of the setting, and of
// the parts under "parts" and "groups".
export function mistakes(form: ChannelForm, draft: Draft, saved?: Pick<ChannelSettings, "settings">): Record<string, Mistake> {
  const out: Record<string, Mistake> = {};
  if (form.parts && draft.parts.length === 0) out.parts = "pick";
  if (draft.parts.includes("groups") && draft.groups.length === 0) out.groups = "groups";
  const value = (name: string) => (draft.values[name] ?? "").trim();
  for (const f of fieldsOf(form, draft)) {
    const text = f.secret ? (draft.secrets[f.name] ?? "").trim() : value(f.name);
    if (text) {
      if (f.format && !formats[f.format].test(text)) out[f.name] = f.format;
    } else if (f.secret && draft.kept.includes(f.name)) {
      if (again(form, draft, saved, f.name)) out[f.name] = "again";
    } else if (f.required) out[f.name] = "required";
  }
  if (draft.parts.includes("twilio") && !!value("twilio.from") === !!value("twilio.messaging_service_sid")) out["twilio.from"] ??= "one";
  if (form.settings.some((s) => s.name === "accounts_endpoint") && !!value("endpoint") !== !!value("accounts_endpoint")) out[value("endpoint") ? "accounts_endpoint" : "endpoint"] ??= "both";
  return out;
}

// saveOf is what bell takes: every setting that is not empty, the new secrets
// and the names of those that stay.
export function saveOf(form: ChannelForm, draft: Draft): { settings: Record<string, string>; secrets: Record<string, string>; keepSecrets: string[] } {
  const out = { settings: {} as Record<string, string>, secrets: {} as Record<string, string>, keepSecrets: [] as string[] };
  for (const f of fieldsOf(form, draft)) {
    const text = ((f.secret ? draft.secrets : draft.values)[f.name] ?? "").trim();
    if (text) (f.secret ? out.secrets : out.settings)[f.name] = text;
    else if (f.secret && draft.kept.includes(f.name)) out.keepSecrets.push(f.name);
  }
  return out;
}

// changedFrom says whether a save of the draft would change anything.
export function changedFrom(form: ChannelForm, draft: Draft, saved?: Pick<ChannelSettings, "settings" | "secretHints">): boolean {
  const next = saveOf(form, draft);
  const same = (a: string[], b: string[]) => a.length === b.length && a.every((x) => b.includes(x));
  const before = saved?.settings ?? {};
  return Object.keys(next.secrets).length > 0 || !same(next.keepSecrets, Object.keys(saved?.secretHints ?? {})) || !same(Object.keys(next.settings), Object.keys(before)) || Object.entries(next.settings).some(([k, v]) => before[k] !== v);
}

export const groupName = /^[a-z0-9][a-z0-9_.-]{0,63}$/;

// signingSecret makes a secret that signs webhooks, as Standard Webhooks
// writes them.
export const signingSecret = () => `whsec_${btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))))}`;

// needsTemplate says of a provider that it sends only templates of its own.
export const needsTemplate = (channel: Channel, providers: string[] = []) => channel === "CHANNEL_WECHAT" || (channel === "CHANNEL_SMS" && !providers.includes("twilio"));

// paramsOf reads a provider's parameters, a line of name=value each; a line
// without a name gets its number.
export const paramsOf = (text: string) =>
  text.split("\n").map((l) => l.trim()).filter(Boolean).map((l, i) => {
    const at = l.indexOf("=");
    return at > 0 ? { name: l.slice(0, at).trim(), value: l.slice(at + 1).trim() } : { name: String(i + 1), value: l };
  });

// settingKey is where the language files name a setting: under its provider, or
// the channel, and its last word. What several share is under "common".
export function settingKey(channel: Channel, setting: string): [group: string, name: string] {
  const [group, ...rest] = setting.replace("apns_sandbox.", "apns.").replace("groups.*.", "groups.").split(".");
  return rest.length ? [group, rest.join("_")] : [channel.slice(8).toLowerCase(), group];
}

export const channelOf = (name: string) => `CHANNEL_${name.toUpperCase()}` as Channel;
export const slugOf = (channel: Channel) => channel.slice(8).toLowerCase();
export const channelNames = Object.keys(table).map((c) => slugOf(c as Channel));
