// Run with `make e2e-slice-test`. Checks that a slice's file arguments match
// the spec file they name and no other, as Playwright reads them: an argument
// of the form /pattern/ becomes new RegExp(pattern, "") and is tested against
// the file's absolute path (playwright/lib/common, forceRegExp).
import assert from "node:assert/strict";
import test from "node:test";
import { sliceArg } from "./sliceargs.mjs";

const asPlaywrightReads = (arg) => {
  const m = arg.match(/^\/(.*)\/([gi]*)$/);
  assert.ok(m, `${arg} is not in the /pattern/ form Playwright uses as it stands`);
  return new RegExp(m[1], m[2]);
};
const testDir = "/work/foreman/e2e/tests";
const abs = (f) => `${testDir}/${f}`;

const files = [
  "a.spec.ts",
  "ab.spec.ts",
  "xa.spec.ts",
  "a_spec.ts",
  "tests/a.spec.ts",
  "tests/tests/a.spec.ts",
  "sub/tests/a.spec.ts",
  "x/e2e/tests/a.spec.ts",
  "c++.spec.ts",
  "c.spec.ts",
  "cc.spec.ts",
  "map (copy).spec.ts",
  "map copy.spec.ts",
  "a$b.spec.ts",
  "[x].spec.ts",
  "x.spec.ts",
];

test("each file's argument matches its own file once and no other file", () => {
  for (const f of files) {
    const re = asPlaywrightReads(sliceArg(testDir, f));
    const hits = files.filter((g) => re.test(abs(g)));
    assert.deepEqual(hits, [f], `the argument for ${f} is ${sliceArg(testDir, f)}`);
  }
});

test("a nested e2e/tests folder or a longer path does not widen the match", () => {
  const re = asPlaywrightReads(sliceArg(testDir, "a.spec.ts"));
  assert.ok(re.test(abs("a.spec.ts")));
  assert.ok(!re.test(abs("x/e2e/tests/a.spec.ts")));
  assert.ok(!re.test(`/other${abs("a.spec.ts")}`));
  assert.ok(!re.test(`${abs("a.spec.ts")}.bak`));
});

test("a letter's case is not folded", () => {
  assert.ok(!asPlaywrightReads(sliceArg(testDir, "A.spec.ts")).test(abs("a.spec.ts")));
});
