// The file argument that makes Playwright run one spec file and no other.
//
// Playwright reads a file argument as a regular expression (case-insensitive,
// unanchored) and tests it against each spec file's absolute path. A plain
// "tests/a.spec.ts" would then also run "tests/sub/tests/a.spec.ts", treat "."
// as any character, and break on a "+" or "(" in a name. An argument written as
// "/pattern/" is used as it stands, so this escapes the spec file's whole
// absolute path and anchors it at both ends.
// Only Node's own modules, so it runs on a bare CI runner.

const escape = (s) => s.replace(/[\\^$.*+?()[\]{}|/]/g, "\\$&");

// testDir is the tests folder's absolute path and file a spec file's path
// below it, with "/" separators.
export function sliceArg(testDir, file) {
  return `/^${escape(`${testDir}/${file}`)}$/`;
}
