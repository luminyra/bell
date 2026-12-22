import type { Channel, TemplateContent, TemplateText } from "./api";

// What the editor of a template knows of its content, apart from React so
// that node:test can cover it.

export type Part = "subject" | "text" | "html" | "title" | "body";

// partsOf are the words that a channel takes. WeChat words its templates
// itself.
export function partsOf(channel: Channel): Part[] {
  switch (channel) {
    case "CHANNEL_EMAIL":
      return ["subject", "text", "html"];
    case "CHANNEL_PUSH":
    case "CHANNEL_INBOX":
    case "CHANNEL_WEBHOOK":
      return ["title", "body"];
    case "CHANNEL_WECHAT":
      return [];
    default:
      return ["text"];
  }
}

// reachable are the channels of a template and those it falls back to, in
// the order they would be tried.
export function reachable(c: TemplateContent): Channel[] {
  const out: Channel[] = [];
  const next = new Map((c.fallbacks ?? []).map((f) => [f.channel, f.fallback]));
  for (const first of c.channels ?? []) {
    for (let ch: Channel | undefined = first; ch && !out.includes(ch); ch = next.get(ch)) out.push(ch);
  }
  return out;
}

// A test reaches a bare address on these.
const testable = new Set<Channel>(["CHANNEL_EMAIL", "CHANNEL_SMS", "CHANNEL_WECOM", "CHANNEL_DINGTALK", "CHANNEL_FEISHU", "CHANNEL_WECHAT"]);
export const testableOf = (c: TemplateContent) => reachable(c).filter((ch) => testable.has(ch));

// placeholders are the names of the data that a template uses: those in
// braces in its texts, where {{ is a brace, and those its provider
// templates take.
export function placeholders(c: TemplateContent): string[] {
  const out = new Set<string>();
  const reach = new Set(reachable(c));
  for (const t of c.texts ?? []) {
    if (!reach.has(t.channel)) continue;
    for (const part of partsOf(t.channel)) for (const m of (t[part] ?? "").replaceAll("{{", "").matchAll(/\{([A-Za-z_][\w.]*)\}/g)) out.add(m[1]);
  }
  if (reach.has("CHANNEL_SMS")) for (const p of c.sms?.params ?? []) out.add(p);
  if (reach.has("CHANNEL_WECHAT")) {
    for (const p of Object.values(c.wechat?.params ?? {})) out.add(p);
    if (c.wechat?.url) out.add(c.wechat.url);
  }
  out.delete("");
  return [...out];
}

// localesOf are the locales that a template is worded in, the default first.
export function localesOf(c: TemplateContent, standard: string): string[] {
  const rest = new Set((c.texts ?? []).map((t) => t.locale));
  rest.delete(standard);
  return [standard, ...[...rest].sort()];
}

export function textOf(c: TemplateContent, locale: string, channel: Channel): TemplateText {
  return c.texts?.find((t) => t.locale === locale && t.channel === channel) ?? { locale, channel };
}

const wordless = (t: TemplateText) => !(t.subject || t.text || t.html || t.title || t.body);

// setText puts words in place of those of the same locale and channel; a
// text without words is taken out.
export function setText(c: TemplateContent, text: TemplateText): TemplateContent {
  const same = (t: TemplateText) => t.locale === text.locale && t.channel === text.channel;
  const texts = c.texts ?? [];
  if (wordless(text)) return { ...c, texts: texts.filter((t) => !same(t)) };
  return { ...c, texts: texts.some(same) ? texts.map((t) => (same(t) ? text : t)) : [...texts, text] };
}

export const removeLocale = (c: TemplateContent, locale: string): TemplateContent => ({ ...c, texts: (c.texts ?? []).filter((t) => t.locale !== locale) });

// setFallback names the channel to try after another, or none.
export function setFallback(c: TemplateContent, channel: Channel, fallback: Channel | ""): TemplateContent {
  const rest = (c.fallbacks ?? []).filter((f) => f.channel !== channel);
  return { ...c, fallbacks: fallback ? [...rest, { channel, fallback }] : rest };
}

// setChannels keeps only the fallbacks that the channels still lead to.
export function setChannels(c: TemplateContent, channels: Channel[]): TemplateContent {
  const next = { ...c, channels };
  const reach = new Set(reachable(next));
  return { ...next, fallbacks: (c.fallbacks ?? []).filter((f) => reach.has(f.channel)) };
}

// fallbackChoices are the channels that may follow one without going round
// in a circle.
export function fallbackChoices(c: TemplateContent, channel: Channel, all: Channel[]): Channel[] {
  return all.filter((ch) => {
    const next = new Map((c.fallbacks ?? []).map((f) => [f.channel, f.fallback]));
    const seen = new Set<Channel>([channel]);
    for (let at: Channel | undefined = ch; at; at = next.get(at)) {
      if (seen.has(at)) return false;
      seen.add(at);
    }
    return true;
  });
}

const short = (channel: Channel) => channel.replace("CHANNEL_", "").toLowerCase();

// render writes a template as lines, the same content always the same ones:
// what the differences of two versions are taken from, and how the editor
// knows that something changed.
export function render(c: TemplateContent | undefined, standard = ""): string[] {
  if (!c) return [];
  const out = [`category: ${c.category ?? ""}`, `channels: ${(c.channels ?? []).map(short).join(", ")}`];
  for (const f of [...(c.fallbacks ?? [])].sort((a, b) => a.channel.localeCompare(b.channel))) out.push(`fallback of ${short(f.channel)}: ${short(f.fallback)}`);
  if (c.sms?.template || c.sms?.params?.length) out.push(`sms template: ${c.sms.template ?? ""}`, `sms parameters: ${(c.sms.params ?? []).join(", ")}`);
  if (c.wechat?.template || c.wechat?.url || Object.keys(c.wechat?.params ?? {}).length) {
    out.push(`wechat template: ${c.wechat?.template ?? ""}`);
    for (const [k, v] of Object.entries(c.wechat?.params ?? {}).sort(([a], [b]) => a.localeCompare(b))) out.push(`wechat ${k}: ${v}`);
    if (c.wechat?.url) out.push(`wechat url: ${c.wechat.url}`);
  }
  const texts = (c.texts ?? []).filter((t) => !wordless(t));
  const order = [...new Set([standard, ...texts.map((t) => t.locale).sort()])];
  texts.sort((a, b) => order.indexOf(a.locale) - order.indexOf(b.locale) || a.channel.localeCompare(b.channel));
  for (const t of texts) {
    out.push("", `[${t.locale} ${short(t.channel)}]`);
    for (const part of ["subject", "title", "body", "text", "html"] as const) {
      const v = t[part];
      if (!v) continue;
      const lines = v.replace(/\r\n/g, "\n").split("\n");
      if (lines.length === 1) out.push(`${part}: ${v}`);
      else out.push(`${part}:`, ...lines.map((l) => `  ${l}`));
    }
  }
  return out;
}

export const sameContent = (a: TemplateContent | undefined, b: TemplateContent | undefined) => render(a).join("\n") === render(b).join("\n");

// blankTemplate is where a new template starts.
export const blankTemplate = (category: string, channel: Channel): TemplateContent => ({ category, channels: [channel], fallbacks: [], texts: [] });
