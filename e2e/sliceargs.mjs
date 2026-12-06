// The file argument that makes Playwright run one spec file and no other.
//
// Playwright reads a file argument as a regular expression (case-insensitive,
// unanchored) and tests it against each spec file's absolute path. A plain
// "tests/a.spec.ts" would then also run "tests/sub/tests/a.spec.ts", treat "."
// as any character, and break on a "+" or "(" in a name. An argument written as
// "/pattern/" is used as it stands, so this escapes the whole path below the
// folder that holds the e2e directory and ends the pattern with "$".
// Only Node's own modules, so it runs on a bare CI runner.
import path from "node:path";

const escape = (s) => s.replace(/[\\^$.*+?()[\]{}|/]/g, "\\$&");

// file is a spec file's path relative to the tests folder, with "/" separators;
// e2eDir is the e2e directory's own name ("e2e") and testsDir the tests folder's
// name ("tests"). The pattern needs the e2e directory's name in front so that a
// folder named like the tests folder, anywhere below it, cannot match.
export function sliceArg(file, e2eDir = "e2e", testsDir = "tests") {
  return `/${escape(`/${e2eDir}/${testsDir}/${file}`)}$/`;
}

export const defaultDirs = (here, testDir) => [path.basename(here), path.basename(testDir)];
