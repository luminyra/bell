import assert from "node:assert/strict";
import { test } from "node:test";

import type { Channel, TemplateContent } from "./api.ts";
import { fallbackChoices, localesOf, partsOf, placeholders, reachable, removeLocale, render, sameContent, setChannels, setFallback, setText, testableOf, textOf } from "./template.ts";

const [email, sms, push, inbox, wechat]: Channel[] = ["CHANNEL_EMAIL", "CHANNEL_SMS", "CHANNEL_PUSH", "CHANNEL_INBOX", "CHANNEL_WECHAT"];

const shipped: TemplateContent = {
  category: "orders",
  channels: [inbox, push],
  fallbacks: [{ channel: push, fallback: email }, { channel: email, fallback: sms }],
  sms: { template: "SMS_1", params: ["order", "carrier"] },
  texts: [
    { locale: "en", channel: inbox, title: "Order {order} shipped" },
    { locale: "zh-CN", channel: inbox, title: "订单 {order} 已发货" },
    { locale: "en", channel: email, subject: "Hi {user.name}", text: "Use {{braces}} freely", html: "" },
    { locale: "en", channel: wechat, text: "{never}" },
  ],
};

test("reachable follows fallbacks once", () => {
  assert.deepEqual(reachable(shipped), [inbox, push, email, sms]);
  assert.deepEqual(reachable({ channels: [push], fallbacks: [{ channel: push, fallback: email }, { channel: email, fallback: push }] }), [push, email]);
  assert.deepEqual(reachable({}), []);
  assert.deepEqual(testableOf(shipped), [email, sms]);
});

test("placeholders are those of what the template can send", () => {
  assert.deepEqual(placeholders(shipped), ["order", "user.name", "carrier"]);
  assert.deepEqual(placeholders({ channels: [wechat], wechat: { template: "T", params: { thing1: "what" }, url: "link" } }), ["what", "link"]);
});

test("texts are set, kept once each, and taken out when empty", () => {
  let c = setText(shipped, { locale: "zh-CN", channel: inbox, title: "新" });
  assert.equal(c.texts?.length, 4);
  assert.equal(textOf(c, "zh-CN", inbox).title, "新");
  c = setText(c, { locale: "zh-CN", channel: inbox, title: "" });
  assert.deepEqual(localesOf(c, "en"), ["en"]);
  assert.deepEqual(localesOf(shipped, "en"), ["en", "zh-CN"]);
  assert.deepEqual(localesOf(removeLocale(shipped, "zh-CN"), "zh-CN"), ["zh-CN", "en"]);
  assert.equal(shipped.texts?.[1].title, "订单 {order} 已发货");
});

test("fallbacks never go round, and leave with their channel", () => {
  const choices = fallbackChoices(shipped, sms, [email, sms, push, inbox]);
  assert.deepEqual(choices, [inbox]);
  assert.deepEqual(setFallback(shipped, push, "").fallbacks, [{ channel: email, fallback: sms }]);
  assert.deepEqual(setChannels(shipped, [inbox]).fallbacks, []);
  assert.equal(setChannels(shipped, [push]).fallbacks?.length, 2);
});

test("content is the same whatever the order of its texts and empty parts", () => {
  const other: TemplateContent = { ...shipped, wechat: null, fallbacks: [...shipped.fallbacks!].reverse(), texts: [...shipped.texts!].reverse().map((t) => ({ ...t, body: "" })) };
  assert.equal(sameContent(shipped, other), true);
  assert.equal(sameContent(shipped, { ...other, category: "promo" }), false);
  assert.equal(sameContent(shipped, { ...other, channels: [push, inbox] }), false);
  assert.equal(sameContent({ sms: null }, {}), true);
});

test("render writes a line for each fact, and several for a long text", () => {
  const lines = render({ category: "orders", channels: [email], texts: [{ locale: "en", channel: email, subject: "Hi", text: "a\r\nb" }] }, "en");
  assert.deepEqual(lines, ["category: orders", "channels: email", "", "[en email]", "subject: Hi", "text:", "  a", "  b"]);
  assert.deepEqual(render(undefined), []);
});

test("every channel but WeChat has words", () => {
  assert.deepEqual(partsOf(wechat), []);
  assert.deepEqual(partsOf(email), ["subject", "text", "html"]);
  assert.deepEqual(partsOf(sms), ["text"]);
});
