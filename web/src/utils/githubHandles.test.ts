import assert from "node:assert/strict";
import { test } from "node:test";

import { initialsFor, normalizeHandle } from "./githubHandles";

test("normalizeHandle strips the @ and treats placeholders as missing", () => {
  assert.equal(normalizeHandle("@alice"), "alice");
  assert.equal(normalizeHandle("  bob "), "bob");
  assert.equal(normalizeHandle("GITHUB_MISSING"), "");
  assert.equal(normalizeHandle(""), "");
  assert.equal(normalizeHandle(undefined), "");
});

test("initialsFor uses first and last name, one word, or the handle", () => {
  assert.equal(initialsFor("Alice Anne Example"), "AE");
  assert.equal(initialsFor("Prince"), "PR");
  assert.equal(initialsFor("", "@carol"), "CA");
  assert.equal(initialsFor("", ""), "?");
});
