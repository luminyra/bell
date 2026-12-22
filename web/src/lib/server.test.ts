import assert from "node:assert/strict";
import { test } from "node:test";

import { serverURL } from "./server.ts";

test("serverURL keeps a server's path as a prefix", () => {
  const page = "https://console.example.com/";
  assert.equal(new URL("bell/v1/admin", serverURL("https://bell.example.com", page)).href, "https://bell.example.com/bell/v1/admin");
  assert.equal(new URL("bell/v1/admin", serverURL("https://example.com/gw", page)).href, "https://example.com/gw/bell/v1/admin");
  assert.equal(new URL("bell/v1/admin", serverURL("/gw/", page)).href, "https://console.example.com/gw/bell/v1/admin");
});
