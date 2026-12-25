import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { again, changedFrom, channelNames, channelOf, draftOf, fieldsOf, formOf, mistakes, needsTemplate, paramsOf, saveOf, settingKey, signingSecret } from "./channel-form.ts";

const email = formOf("CHANNEL_EMAIL");
const mail = { settings: { addr: "smtp.example.com:587", from: "a@example.com", username: "a" }, secretHints: { password: "••••tery" } };

test("a saved channel comes back unchanged, its secrets by name alone", () => {
  const draft = draftOf(email, mail);
  assert.deepEqual(saveOf(email, draft), { settings: mail.settings, secrets: {}, keepSecrets: ["password"] });
  assert.equal(changedFrom(email, draft, mail), false);
  assert.deepEqual(mistakes(email, draft, mail), {});
  assert.equal(changedFrom(email, { ...draft, secrets: { password: "new" } }, mail), true);
  assert.equal(changedFrom(email, { ...draft, kept: [] }, mail), true);
  assert.equal(changedFrom(email, { ...draft, values: { ...draft.values, timeout: "10s" } }, mail), true);
});

test("a password does not follow to another mail server", () => {
  const draft = draftOf(email, mail);
  draft.values.addr = "smtp.elsewhere.example:587";
  assert.equal(again(email, draft, mail, "password"), true);
  assert.deepEqual(mistakes(email, draft, mail), { password: "again" });
  draft.secrets.password = "typed again";
  assert.deepEqual(mistakes(email, draft, mail), {});
  assert.deepEqual(saveOf(email, draft).keepSecrets, []);
});

test("one SMS provider is kept to, and what belongs to another is dropped", () => {
  const sms = formOf("CHANNEL_SMS");
  const saved = { settings: { "aliyun.access_key_id": "id", "aliyun.sign_name": "Shop", countries: "+86" }, secretHints: { "aliyun.access_key_secret": "••••" } };
  const draft = draftOf(sms, saved);
  assert.deepEqual(draft.parts, ["aliyun"]);
  draft.parts = ["twilio"];
  assert.deepEqual(mistakes(sms, draft, saved), { "twilio.account_sid": "required", "twilio.password": "required", "twilio.from": "one" });
  Object.assign(draft.values, { "twilio.account_sid": "AC1", "twilio.from": "+15005550006" });
  draft.secrets["twilio.password"] = "x";
  assert.deepEqual(mistakes(sms, draft, saved), {});
  assert.deepEqual(saveOf(sms, draft), { settings: { "twilio.account_sid": "AC1", "twilio.from": "+15005550006", countries: "+86" }, secrets: { "twilio.password": "x" }, keepSecrets: [] });
});

test("groups are named between, also with dots in their names", () => {
  const feishu = formOf("CHANNEL_FEISHU");
  const saved = { settings: {}, secretHints: { "groups.on.call.url": "https://open.feishu.cn/…", "groups.ops.url": "https://open.feishu.cn/…", "groups.ops.secret": "••••" } };
  const draft = draftOf(feishu, saved);
  assert.deepEqual([draft.parts, draft.groups], [["groups"], ["on.call", "ops"]]);
  assert.deepEqual(saveOf(feishu, draft).keepSecrets.sort(), Object.keys(saved.secretHints).sort());
  draft.groups = ["ops"];
  assert.deepEqual(saveOf(feishu, draft).keepSecrets.sort(), ["groups.ops.secret", "groups.ops.url"]);
  draft.groups = [];
  assert.deepEqual(mistakes(feishu, draft, saved), { groups: "groups" });
  draft.parts = [];
  assert.deepEqual(mistakes(feishu, draft, saved), { parts: "pick" });
  draft.values.endpoint = "https://open.larksuite.com";
  assert.equal(mistakes(feishu, draft, saved).accounts_endpoint, "both");
});

test("what cannot be right is said beside the field", () => {
  const draft = draftOf(email);
  assert.deepEqual(mistakes(email, draft), { addr: "required", from: "required" });
  Object.assign(draft.values, { addr: "smtp.example.com", from: "a@example.com", timeout: "ten" });
  assert.deepEqual(mistakes(email, draft), { addr: "server", timeout: "duration" });
  draft.values.addr = "[2001:db8::1]:587";
  draft.values.timeout = "1m30s";
  assert.deepEqual(mistakes(email, draft), {});
});

test("a setting that no form shows is kept", () => {
  const push = formOf("CHANNEL_PUSH");
  const saved = { settings: { "apns.topic": "com.example", "apns.team_id": "T", "apns.key_id": "K", "apns.development": "true" }, secretHints: { "apns.key": "••••" } };
  assert.equal(changedFrom(push, draftOf(push, saved), saved), false);
  assert.equal(fieldsOf(push, draftOf(push, saved)).find((f) => f.name === "apns.development")?.kind, "unseen");
});

test("a test's parameters and a new signing secret", () => {
  assert.deepEqual(paramsOf("code = 123=4\n\n 5 "), [{ name: "code", value: "123=4" }, { name: "2", value: "5" }]);
  assert.match(signingSecret(), /^whsec_[A-Za-z0-9+/]{43}=$/);
  assert.deepEqual([needsTemplate("CHANNEL_SMS", ["aliyun"]), needsTemplate("CHANNEL_SMS", ["twilio"]), needsTemplate("CHANNEL_WECHAT"), needsTemplate("CHANNEL_EMAIL")], [true, false, true, false]);
});

test("every setting and part has a name in both languages", () => {
  for (const lang of ["en", "zh"]) {
    const { setting, part } = JSON.parse(readFileSync(new URL(`../locales/${lang}.json`, import.meta.url), "utf8"));
    for (const channel of channelNames.map(channelOf)) {
      const form = formOf(channel);
      for (const p of form.parts ?? []) assert.ok(part[p], `${lang}: part.${p}`);
      for (const f of fieldsOf(form, { ...draftOf(form), parts: form.parts ?? [], groups: ["*"] })) {
        if (f.kind === "unseen") continue;
        const [group, name] = settingKey(channel, f.setting);
        assert.ok(setting[group]?.[name] ?? setting.common[name], `${lang}: setting.${group}.${name}`);
      }
    }
  }
});
