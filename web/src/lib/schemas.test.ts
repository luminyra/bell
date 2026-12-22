import assert from "node:assert/strict";
import { test } from "node:test";

import { required } from "./schemas.ts";

test("required text may not be blank", () => {
  assert.equal(required.safeParse("  ").success, false);
  assert.equal(required.parse(" a "), "a");
});
