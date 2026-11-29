#!/usr/bin/env node
// Splits the end-to-end spec files into CI's slices by measured time, so the
// slowest slice, which sets the run's length, holds no more than its share
// (docs/WORKFLOW.md, "Checks"). Only Node's own modules, so it runs on a bare
// CI runner as well as in the Playwright container.
//
//   node shards.mjs <i>/<n>               the spec files of slice i, one per line
//   node shards.mjs --check [n]           fail unless every spec file is in exactly one of n slices
//   node shards.mjs --check [n] --playwright <list.json>
//                                         the same, and fail unless the files are those Playwright itself
//                                         lists (`playwright test --list --reporter=json > list.json`)
//   node shards.mjs --times <report.json>...   new shard-times.json from Playwright JSON reports
//   node shards.mjs --slices <n> <report.json> each slice's summed test time in that report
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const testDir = path.join(here, "tests");
const timesFile = path.join(here, "shard-times.json");
const defaultSlices = 12;

// The files Playwright finds under testDir with its default testMatch, named
// relative to testDir as its reports name them.
function specFiles() {
  const found = [];
  const walk = (dir) => {
    for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
      const p = path.join(dir, e.name);
      if (e.isDirectory()) {
        if (e.name !== "node_modules") walk(p);
      } else if (/\.(spec|test)\.[cm]?[jt]sx?$/.test(e.name)) {
        found.push(path.relative(testDir, p).split(path.sep).join("/"));
      }
    }
  };
  walk(testDir);
  return found.sort();
}

// The spec files Playwright's own listing names, relative to testDir. The JSON
// reporter nests a file's tests under a suite named for the file.
function playwrightFiles(listFile) {
  let report;
  try {
    report = JSON.parse(fs.readFileSync(listFile, "utf8"));
  } catch {
    fail(`${listFile} is not the JSON that "playwright test --list --reporter=json" prints.`);
  }
  if (!Array.isArray(report.suites)) fail(`${listFile} has no suites; Playwright found no tests or failed to list them.`);
  const errors = (report.errors ?? []).map((e) => e.message ?? String(e));
  if (errors.length) fail(`Playwright could not list the tests:\n${errors.join("\n")}`);
  return [...new Set(report.suites.map((s) => s.file))].sort();
}

// The measured seconds per file, or null when the file is missing or malformed.
function readTimes() {
  try {
    const t = JSON.parse(fs.readFileSync(timesFile, "utf8")).files;
    if (!t || typeof t !== "object" || Array.isArray(t)) return null;
    for (const v of Object.values(t)) if (typeof v !== "number" || !Number.isFinite(v) || v < 0) return null;
    return t;
  } catch {
    return null;
  }
}

function median(xs) {
  if (xs.length === 0) return 0;
  const s = [...xs].sort((a, b) => a - b);
  const m = Math.floor(s.length / 2);
  return s.length % 2 ? s[m] : (s[m - 1] + s[m]) / 2;
}

// Longest first, each into the lightest slice; ties go to the earlier name
// and the lower slice, so every runner computes the same split.
function pack(files, times, n) {
  const known = files.filter((f) => f in times).map((f) => times[f]);
  const fallback = median(known) || 1;
  const cost = (f) => (f in times ? times[f] : fallback);
  const order = [...files].sort((a, b) => cost(b) - cost(a) || (a < b ? -1 : a > b ? 1 : 0));
  const slices = Array.from({ length: n }, () => ({ files: [], secs: 0 }));
  for (const f of order) {
    let best = 0;
    for (let i = 1; i < n; i++) if (slices[i].secs < slices[best].secs) best = i;
    slices[best].files.push(f);
    slices[best].secs += cost(f);
  }
  for (const s of slices) s.files.sort();
  return slices;
}

// Seconds per spec file in a Playwright JSON report: every result of every
// test in every project, retries included.
function fileSeconds(report) {
  const out = {};
  const visit = (suite) => {
    for (const spec of suite.specs ?? []) {
      for (const t of spec.tests ?? []) {
        for (const r of t.results ?? []) out[spec.file] = (out[spec.file] ?? 0) + (r.duration ?? 0) / 1000;
      }
    }
    for (const s of suite.suites ?? []) visit(s);
  };
  for (const s of report.suites ?? []) visit(s);
  return out;
}

const readReport = (p) => fileSeconds(JSON.parse(fs.readFileSync(p, "utf8")));

function parseSlice(arg) {
  const m = /^(\d+)\/(\d+)$/.exec(arg ?? "");
  const i = m && Number(m[1]);
  const n = m && Number(m[2]);
  if (!m || n < 1 || i < 1 || i > n) fail(`Give the slice as <i>/<n>, for example 3/12, not "${arg ?? ""}".`);
  return [i, n];
}

function parseCount(arg) {
  const n = Number(arg ?? defaultSlices);
  if (!Number.isInteger(n) || n < 1) fail(`The slice count must be a positive whole number, not "${arg}".`);
  return n;
}

function fail(msg) {
  console.error(msg);
  process.exit(1);
}

const [mode, ...rest] = process.argv.slice(2);

if (mode === "--check") {
  const at = rest.indexOf("--playwright");
  if (at !== -1 && !rest[at + 1]) fail("Give the file Playwright's JSON listing was saved to after --playwright.");
  const n = parseCount(at === 0 ? undefined : rest[0]);
  const times = readTimes();
  if (!times) fail(`${path.relative(process.cwd(), timesFile)} is missing or not valid; CI would fall back to --shard.`);
  const files = specFiles();
  const seen = new Map();
  const slices = pack(files, times, n);
  slices.forEach((s, i) => s.files.forEach((f) => seen.set(f, [...(seen.get(f) ?? []), i + 1])));
  const problems = [];
  for (const f of files) {
    const in_ = seen.get(f) ?? [];
    if (in_.length !== 1) problems.push(`${f} is in ${in_.length === 0 ? "no slice" : `slices ${in_.join(", ")}`}.`);
  }
  slices.forEach((s, i) => s.files.length === 0 && problems.push(`Slice ${i + 1}/${n} has no files.`));
  if (at !== -1) {
    const theirs = playwrightFiles(rest[at + 1]);
    for (const f of files) if (!theirs.includes(f)) problems.push(`${f} is packed here but Playwright does not list it.`);
    for (const f of theirs) if (!files.includes(f)) problems.push(`${f} is listed by Playwright but no slice holds it.`);
  }
  if (problems.length) fail(problems.join("\n"));
  const missing = files.filter((f) => !(f in times));
  console.log(`All ${files.length} spec files are in exactly one of ${n} slices${at === -1 ? "" : ", and they are the files Playwright lists"}.`);
  if (missing.length) console.log(`No measured time yet, so each counts as the median: ${missing.join(", ")}.`);
} else if (mode === "--times") {
  if (rest.length === 0) fail("Give one or more Playwright JSON reports.");
  const runs = rest.map(readReport);
  const files = {};
  for (const f of [...new Set(runs.flatMap(Object.keys))].sort()) {
    files[f] = Math.round(median(runs.filter((r) => f in r).map((r) => r[f])) * 10) / 10;
  }
  process.stdout.write(JSON.stringify({ files }, null, 2) + "\n");
} else if (mode === "--slices") {
  const n = parseCount(rest[0]);
  if (!rest[1]) fail("Give the run's Playwright JSON report.");
  const measured = readReport(rest[1]);
  const times = readTimes();
  if (!times) fail("The timings file is missing or not valid, so the slices were split by --shard.");
  pack(specFiles(), times, n).forEach((s, i) => {
    const secs = s.files.reduce((sum, f) => sum + (measured[f] ?? 0), 0);
    console.log(`${i + 1}/${n}\t${Math.round(secs)}`);
  });
} else {
  const [i, n] = parseSlice(mode);
  const times = readTimes();
  if (!times) {
    console.log(`--shard=${i}/${n}`);
  } else {
    const slice = pack(specFiles(), times, n)[i - 1];
    if (slice.files.length === 0) fail(`Slice ${i}/${n} has no spec files; use fewer slices.`);
    for (const f of slice.files) console.log(`tests/${f}`);
  }
}
