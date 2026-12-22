import assert from "node:assert/strict";
import { test } from "node:test";

import { changed, diff, fold, type Line } from "./diff.ts";

const words = (lines: Line[]) => lines.map((l) => ({ same: " ", added: "+", removed: "-", gap: "~" })[l.kind] + l.text);

test("diff keeps the lines that both have", () => {
  assert.deepEqual(words(diff(["a", "b", "c", "d"], ["a", "x", "c", "d", "e"])), [" a", "-b", "+x", " c", " d", "+e"]);
  assert.deepEqual(words(diff([], ["a"])), ["+a"]);
  assert.deepEqual(words(diff(["a"], [])), ["-a"]);
  assert.deepEqual(words(diff(["a", "a"], ["a"])), [" a", "-a"]);
});

test("diff gives back both texts, whatever they are", () => {
  let seed = 7;
  const random = (n: number) => (seed = (seed * 48271) % 2147483647) % n;
  for (let i = 0; i < 200; i++) {
    const [a, b] = [0, 1].map(() => Array.from({ length: random(12) }, () => "abc"[random(3)]));
    const lines = diff(a, b);
    assert.deepEqual(lines.filter((l) => l.kind !== "added").map((l) => l.text), a);
    assert.deepEqual(lines.filter((l) => l.kind !== "removed").map((l) => l.text), b);
  }
});

test("nothing changed between equal texts", () => {
  assert.equal(changed(diff(["a", "b"], ["a", "b"])), false);
  assert.equal(changed(diff(["a"], ["b"])), true);
});

test("texts too long to compare line by line still show both", () => {
  const long = (x: string) => Array.from({ length: 2001 }, (_, i) => x + i);
  assert.equal(diff(long("a"), long("b")).length, 4002);
});

test("fold leaves out what is far from a change", () => {
  const same = Array.from({ length: 10 }, (_, i) => String(i));
  assert.deepEqual(words(fold(diff([...same, "x"], [...same, "y"]), 2)), ["~", " 8", " 9", "-x", "+y"]);
});
