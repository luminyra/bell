import assert from "node:assert/strict";
import { test } from "node:test";

import { count, duration, fromDay, int, languageName, relative, setLocale, time, toDay, when } from "./format.ts";

test("moments are written briefly, and a missing one as a dash", () => {
  const now = new Date("2026-03-01T12:00:00Z");
  assert.equal(time(undefined), "—");
  assert.equal(when(""), "—");
  assert.equal(when("nonsense"), "nonsense");
  assert.ok(!when("2026-03-01T11:59:00Z", now).includes("2026"));
  assert.ok(when("2024-03-01T11:59:00Z", now).includes("2024"));
});

test("relative picks the unit", () => {
  const now = Date.parse("2026-03-01T12:00:00Z");
  assert.match(relative("2026-03-01T11:59:30Z", now), /30/);
  assert.match(relative("2026-03-01T09:00:00Z", now), /3/);
  assert.match(relative("2026-02-19T12:00:00Z", now), /10/);
});

test("days survive the trip through a date", () => {
  assert.equal(toDay(fromDay("2026-01-31")), "2026-01-31");
});

test("numbers, spans and languages are written in the console's language", () => {
  setLocale("en");
  assert.equal(int("42"), 42);
  assert.equal(int(undefined), 0);
  assert.equal(count(12345), "12,345");
  assert.equal(duration(3600), "1 hour");
  assert.equal(duration(90), "90 seconds");
  assert.equal(languageName("ja"), "Japanese");
  assert.equal(languageName("not a tag"), "not a tag");
  setLocale("zh-CN");
  assert.equal(languageName("ja"), "日语");
  setLocale("en");
});
