/// <reference types="node" />
import { test as base, expect, type Locator, type Page, type TestInfo } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { capMs } from "./cap.js";
import { spawn, type ChildProcess } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { createInterface } from "node:readline";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { crc32 } from "node:zlib";

// Shared by every spec that needs a Foreman process of its own.

const binary = join(import.meta.dirname, "..", "..", "bin", "foreman");
const fakeGameBinary = join(import.meta.dirname, "..", "..", "bin", "fakegame");
const fakePortalBinary = join(import.meta.dirname, "..", "..", "bin", "fakeportal");
const fakeIdPBinary = join(import.meta.dirname, "..", "..", "bin", "fakeidp");

// SPEC 17.1 names WCAG 2.2 AA.
// The page background, --color-bg, in each theme (DESIGN 3, "Tokens").
export const darkBg = "rgb(14, 13, 12)";
export const lightBg = "rgb(229, 223, 212)";

export const wcagTags = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"];

// Resolves with the port Foreman reports in its "listening" log line, which
// it logs only after the bind succeeded. The caller listens on port 0, so no
// other process can have taken the port in between.
export function listeningPort(proc: ChildProcess): Promise<number> {
  return new Promise((resolve, reject) => {
    // A plain listener, not readline: closing a readline pauses the stream, which would stall the caller's own listener.
    let pending = "";
    const timer = setTimeout(() => done(new Error("foreman did not log that it was listening")), 10_000);
    const done = (err?: Error, port?: number) => {
      clearTimeout(timer);
      proc.stdout!.off("data", onData);
      proc.stdout!.off("end", onEnd);
      if (err) reject(err);
      else resolve(port!);
    };
    const onData = (d: Buffer) => {
      const lines = (pending + d).split("\n");
      pending = lines.pop()!;
      for (const line of lines) {
        let entry: { msg?: string; addr?: string };
        try {
          entry = JSON.parse(line);
        } catch {
          continue;
        }
        if (entry.msg === "listening" && entry.addr) return done(undefined, Number(entry.addr.slice(entry.addr.lastIndexOf(":") + 1)));
      }
    };
    // Foreman ended without ever listening; the caller reports its output.
    const onEnd = () => done(new Error("foreman exited before it listened"));
    proc.stdout!.on("data", onData);
    proc.stdout!.on("end", onEnd);
  });
}

export interface Foreman {
  url: string;
  dataDir: string;
  logs: () => string;
  // Declares an ERROR log line this test causes on purpose. It matches the raw
  // JSON line, by substring or regexp. The test fails if no line matches.
  // An ERROR from background work must be waited for in the test (for example
  // until the page shows the failure) before the test ends.
  expectError: (match: string | RegExp) => void;
}

// Starts the real binary on a port the system picks over a fresh data directory, so each
// test sees a first run of its own.
async function startForeman(env: Record<string, string>): Promise<Foreman & { stop: () => Promise<{ exitedEarly: boolean }>; errorLines: () => string[] }> {
  const dataDir = mkdtempSync(join(tmpdir(), "foreman-e2e-"));
  let out = "";
  const proc = spawn(binary, ["serve"], {
    env: {
      ...process.env,
      FOREMAN_DATA_DIR: dataDir,
      FOREMAN_GAME_UID: String(process.getuid?.() ?? 0),
      FOREMAN_GAME_GID: String(process.getgid?.() ?? 0),
      // The host path is given, so no Docker call is made.
      FOREMAN_HOST_DATA_DIR: dataDir,
      FOREMAN_LISTEN: "127.0.0.1:0",
      // Nothing in these tests may reach Docker Hub or factorio.com; port 9 refuses the connection.
      HTTPS_PROXY: "http://127.0.0.1:9",
      HTTP_PROXY: "http://127.0.0.1:9",
      ...env,
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  proc.stdout.on("data", (d) => (out += d));
  proc.stderr.on("data", (d) => (out += d));
  // "close" comes after the output streams end, so the last lines are in `out`.
  const closed = new Promise((r) => proc.once("close", r));
  const hasExited = () => proc.exitCode !== null || proc.signalCode !== null;
  const port = await listeningPort(proc).catch((e: Error) => {
    proc.kill("SIGTERM");
    throw new Error(`${e.message}:\n${out}`);
  });
  const url = `http://127.0.0.1:${port}`;
  const deadline = Date.now() + 10_000;
  for (;;) {
    if (proc.exitCode !== null) throw new Error(`foreman exited ${proc.exitCode}:\n${out}`);
    try {
      if ((await fetch(url + "/healthz")).ok) break;
    } catch {
      // not listening yet
    }
    if (Date.now() > deadline) throw new Error(`foreman did not start:\n${out}`);
    await new Promise((r) => setTimeout(r, 50));
  }
  return {
    url,
    dataDir,
    logs: () => out,
    expectError: () => {}, // replaced by the fixture, which owns the list
    errorLines: () => out.split("\n").filter((line) => /"level":"ERROR"/.test(line)),
    // Reports whether Foreman was already gone, which is a crash.
    stop: async () => {
      const exitedEarly = hasExited();
      if (!exitedEarly) proc.kill("SIGTERM");
      await closed;
      rmSync(dataDir, { recursive: true, force: true });
      return { exitedEarly };
    },
  };
}

// A fake Docker host with a fake game in it (internal/fakegame). Its hooks are
// POSTs of JSON to the hook address; see HookHandler for the list.
export interface FakeGame {
  socket: string;
  hook: string;
  // Calls a hook and fails the test on a refusal.
  call: (path: string, body: Record<string, unknown>) => Promise<void>;
  // Everything the fake knows: containers with their players and RCON
  // commands, and every Docker call received.
  state: () => Promise<{
    containers: { name: string; image: string; status: string; ip: string; players: string[]; commands: string[]; restart_count: number }[];
    calls: string[];
    // The name of every game server container Foreman asked to create, in order: the creates in
    // calls less the one-off runs, such as a read of a save's players (SPEC 8.16).
    game_creates: string[];
    // The seeded VPN sidecar, null without one (internal/fakegame/sidecar.go). Port is the host port
    // 34197/udp is published on, "" when it is not.
    sidecar: { name: string; id: string; status: string; ip: string; port: string } | null;
  }>;
}

// An operator's VPN sidecar for the fake (SPEC 4.13): its container name, and the host port it publishes
// 34197/udp on, left out for none. Foreman is given the name as FOREMAN_GAME_NETWORK_CONTAINER.
export interface SidecarSeed {
  name: string;
  port?: string;
}

// The credential the fake puts in the sidecar's environment (internal/fakegame.SidecarSecret). It must never
// reach a page, a refusal or a log.
export const sidecarSecret = "canary-sidecar-credential-0000";

// The fake seeds a container for the one Foreman runs in, on this network,
// so Foreman can check the game network as it does in a real install (SPEC 14.4).
const fakeGameNetwork = "foreman-games";

async function startFakeGame(sidecar?: SidecarSeed, loadDelay?: string, selfAddress?: string): Promise<FakeGame & { stop: () => Promise<void> }> {
  const dir = mkdtempSync(join(tmpdir(), "fakegame-e2e-"));
  const sidecarArgs = sidecar ? ["-sidecar", sidecar.name, ...(sidecar.port ? ["-sidecar-port", sidecar.port] : [])] : [];
  const delayArgs = loadDelay ? ["-load-delay", loadDelay] : [];
  const selfArgs = selfAddress ? ["-self-address", selfAddress] : [];
  const proc = spawn(fakeGameBinary, ["-dir", dir, "-self-network", fakeGameNetwork, ...sidecarArgs, ...delayArgs, ...selfArgs], {
    stdio: ["ignore", "pipe", "pipe"],
  });
  let err = "";
  proc.stderr.on("data", (d) => (err += d));
  const lines = createInterface({ input: proc.stdout })[Symbol.asyncIterator]();
  const timeout = new Promise<never>((_, reject) =>
    setTimeout(() => reject(new Error(`fakegame did not start:\n${err}`)), 10_000),
  );
  const exited = new Promise<never>((_, reject) =>
    proc.once("exit", (code) => reject(new Error(`fakegame exited ${code}:\n${err}`))),
  );
  const first = await Promise.race([lines.next(), timeout, exited]);
  const ready = JSON.parse(first.value as string) as { socket: string; hook: string };
  const call = async (path: string, body: Record<string, unknown>) => {
    const resp = await fetch(ready.hook + path, { method: "POST", body: JSON.stringify(body) });
    if (!resp.ok) throw new Error(`fakegame ${path} ${JSON.stringify(body)}: ${resp.status} ${await resp.text()}`);
  };
  return {
    ...ready,
    call,
    state: async () => (await fetch(ready.hook + "/state")).json(),
    stop: async () => {
      if (proc.exitCode === null) {
        const done = new Promise((r) => proc.once("exit", r));
        proc.kill("SIGTERM");
        await done;
      }
      rmSync(dir, { recursive: true, force: true });
    },
  };
}

// A fake Factorio mod portal (cmd/fakeportal). It is an HTTPS proxy: Foreman gets
// HTTPS_PROXY and SSL_CERT_FILE, so its unchanged portal client reaches the fake
// as mods.factorio.com (its update check reaches it as api.github.com, its release check as factorio.com and hub.docker.com), and
// the proxy refuses every other host. The hooks are
// listed at controlHandler in cmd/fakeportal/control.go.
export interface FakePortal {
  proxy: string;
  // PEM file of the test certificate authority.
  caFile: string;
  // The fake's own made-up factorio.com credentials; a download needs them.
  username: string;
  token: string;
  // Adds a release of a mod. The mod then shows in search, and its /full reply
  // lists only the releases added for it (a recorded mod of the same name is hidden).
  // The release is for game line "2.0" unless line says another, such as "2.1".
  add: (name: string, version: string, deps?: string[], line?: string) => Promise<{ file_name: string; download_url: string; sha1: string }>;
  // How a release downloads: normal, direct, wrong-sha1, unauthorized,
  // redirect-login, redirect-foreign, server-error, slow, oversized.
  setMode: (name: string, version: string, mode: string) => Promise<void>;
  // Every /api reply carries this status; 0 restores them.
  failApi: (status: number) => Promise<void>;
  // The proxy refuses every tunnel with 503 while true.
  setDown: (down: boolean) => Promise<void>;
  // Foreman's latest release on the fake GitHub, such as "v99.0.0"; "" answers 404.
  setGitHubTag: (tag: string) => Promise<void>;
  // The headless versions the fake factorio.com names as current; both "" makes it answer 404.
  setLatestReleases: (latest: { stable: string; experimental: string }) => Promise<void>;
  // The tags the fake Docker Hub lists for factoriotools/factorio, newest first.
  setDockerTags: (tags: string[]) => Promise<void>;
  // Requests seen inside tunnels (host and path, never the query), tunnels
  // opened, and the hosts the proxy refused.
  state: () => Promise<PortalState>;
  // How many requests were for this host and a path starting with pathPrefix.
  count: (host: string, pathPrefix: string) => Promise<number>;
}

interface PortalState {
  requests: { host: string; path: string }[];
  connects: number;
  refused: string[];
}

async function startFakePortal(): Promise<FakePortal & { stop: () => Promise<void> }> {
  const dir = mkdtempSync(join(tmpdir(), "fakeportal-e2e-"));
  const proc = spawn(fakePortalBinary, ["-dir", dir], { stdio: ["ignore", "pipe", "pipe"] });
  let err = "";
  proc.stderr.on("data", (d) => (err += d));
  const lines = createInterface({ input: proc.stdout })[Symbol.asyncIterator]();
  const timeout = new Promise<never>((_, reject) =>
    setTimeout(() => reject(new Error(`fakeportal did not start:\n${err}`)), 10_000),
  );
  const exited = new Promise<never>((_, reject) =>
    proc.once("exit", (code) => reject(new Error(`fakeportal exited ${code}:\n${err}`))),
  );
  const first = await Promise.race([lines.next(), timeout, exited]);
  const ready = JSON.parse(first.value as string) as { proxy: string; ca: string; control: string; username: string; token: string };
  const post = async (path: string, body: Record<string, unknown>) => {
    const resp = await fetch(ready.control + path, { method: "POST", body: JSON.stringify(body) });
    if (!resp.ok) throw new Error(`fakeportal ${path} ${JSON.stringify(body)}: ${resp.status} ${await resp.text()}`);
    return resp.json();
  };
  const state = async (): Promise<PortalState> => (await fetch(ready.control + "/state")).json();
  return {
    proxy: ready.proxy,
    caFile: ready.ca,
    username: ready.username,
    token: ready.token,
    add: (name, version, deps = [], line) => post("/add", { name, version, deps, line }),
    setMode: async (name, version, mode) => void (await post("/mode", { name, version, mode })),
    failApi: async (status) => void (await post("/fail", { status })),
    setDown: async (down) => void (await post("/down", { down })),
    setGitHubTag: async (tag) => void (await post("/github", { tag })),
    setLatestReleases: async (latest) => void (await post("/releases", latest)),
    setDockerTags: async (tags) => void (await post("/tags", { tags })),
    state,
    count: async (host, pathPrefix) => (await state()).requests.filter((r) => r.host === host && r.path.startsWith(pathPrefix)).length,
    stop: async () => {
      if (proc.exitCode === null) {
        const done = new Promise((r) => proc.once("exit", r));
        proc.kill("SIGTERM");
        await done;
      }
      rmSync(dir, { recursive: true, force: true });
    },
  };
}

// A fake OpenID Connect identity provider (cmd/fakeidp), over https with a test certificate. Foreman is
// given its issuer, its made-up client id and secret and its certificate (SSL_CERT_FILE); the browser must
// accept the certificate, so a spec using it sets test.use({ ignoreHTTPSErrors: true }). Its control hooks
// are listed at controlHandler in cmd/fakeidp/main.go.
export interface FakeIdP {
  issuer: string;
  // PEM file of the test certificate.
  caFile: string;
  clientId: string;
  clientSecret: string;
  // The group the default user is in, and the one Foreman requires.
  group: string;
  // The claims of every sign-in from now on; fields left out are the default user's (idpSubject, idpUser,
  // groups [group]). The fake also takes nonce, aud, iss and expired, to send a bad token.
  setNext: (claims: { sub?: string; preferred_username?: string; groups?: string[] }) => Promise<void>;
  // The authorize requests seen and the tokens issued.
  state: () => Promise<{ authorizes: { client_id: string; redirect_uri: string; scope: string; code_challenge_method: string; has_nonce: boolean }[]; tokens: number }>;
  // Ends the provider, as an outage would. The fixture's teardown copes with it.
  kill: () => Promise<void>;
}

// The default user's name and subject in the fake (cmd/fakeidp/idp).
export const idpUser = "sso-player";
export const idpSubject = "fake-subject-1";

async function startFakeIdP(): Promise<FakeIdP & { stop: () => Promise<void> }> {
  const dir = mkdtempSync(join(tmpdir(), "fakeidp-e2e-"));
  const proc = spawn(fakeIdPBinary, ["-dir", dir], { stdio: ["ignore", "pipe", "pipe"] });
  let err = "";
  proc.stderr.on("data", (d) => (err += d));
  const lines = createInterface({ input: proc.stdout })[Symbol.asyncIterator]();
  const timeout = new Promise<never>((_, reject) =>
    setTimeout(() => reject(new Error(`fakeidp did not start:\n${err}`)), 10_000),
  );
  const exited = new Promise<never>((_, reject) =>
    proc.once("exit", (code) => reject(new Error(`fakeidp exited ${code}:\n${err}`))),
  );
  const first = await Promise.race([lines.next(), timeout, exited]);
  const ready = JSON.parse(first.value as string) as { issuer: string; ca: string; control: string; client_id: string; client_secret: string; group: string };
  const kill = async () => {
    if (proc.exitCode === null && proc.signalCode === null) {
      const done = new Promise((r) => proc.once("exit", r));
      proc.kill("SIGTERM");
      await done;
    }
  };
  return {
    issuer: ready.issuer,
    caFile: ready.ca,
    clientId: ready.client_id,
    clientSecret: ready.client_secret,
    group: ready.group,
    setNext: async (claims) => {
      const resp = await fetch(ready.control + "/next", { method: "POST", body: JSON.stringify(claims) });
      if (!resp.ok) throw new Error(`fakeidp /next ${JSON.stringify(claims)}: ${resp.status} ${await resp.text()}`);
    },
    state: async () => (await fetch(ready.control + "/state")).json(),
    kill,
    stop: async () => {
      await kill();
      rmSync(dir, { recursive: true, force: true });
    },
  };
}

// A port nobody listens on now. Foreman must know its own address before it starts, because the
// identity provider sends the browser back to FOREMAN_PUBLIC_URL.
function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = createServer();
    srv.once("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const { port } = srv.address() as { port: number };
      srv.close(() => resolve(port));
    });
  });
}

// True when the test body failed or timed out and the test was not declared with test.fail(), which expects
// exactly that. Skips and interruptions (another test's failure under --max-failures) are not failures.
function failedUnexpectedly(testInfo: TestInfo): boolean {
  return testInfo.expectedStatus !== "failed" && (testInfo.status === "failed" || testInfo.status === "timedOut");
}

// What a failed test's report may carry of Foreman's output (SPEC 14.8: Foreman never logs a secret, so this
// is defence in depth). It is a bounded tail, with the value of every environment variable that looks like a
// credential (at least four characters) replaced before truncation. This covers literal values only. Only the output is read;
// the environment is never written out.
const attachedLogLimit = 256 * 1024;
function attachableLogs(out: string, env: [string, string][]): string {
  const credentials = env
    .filter(([name, value]) => /TOKEN|PASSWORD|SECRET|KEY|CREDENTIAL/i.test(name) && value.length >= 4)
    .map(([, value]) => value)
    .sort((a, b) => b.length - a.length);
  let text = out;
  for (const value of credentials) text = text.split(value).join("[redacted]");
  return text.length > attachedLogLimit ? `[earlier output cut]\n${text.slice(-attachedLogLimit)}` : text;
}

export const test = base.extend<{
  foreman: Foreman;
  foremanEnv: Record<string, string>;
  // Opt in with test.use({ fakeGameOn: true }): Foreman then gets the fake as its Docker host.
  fakeGameOn: boolean;
  fakeGame: FakeGame | undefined;
  // Opt in with test.use({ fakeGameOn: true, sidecar: { name: "vpn", port: "34197" } }): the fake then seeds a running
  // VPN sidecar on the game network, and Foreman is told its name (SPEC 4.13). To refuse a sidecar the fake does not
  // have, set FOREMAN_GAME_NETWORK_CONTAINER in foremanEnv instead.
  sidecar: SidecarSeed | undefined;
  // Opt in with test.use({ fakeGameOn: true, fakeGameLoadDelay: "10s" }): each start then loads the map for that long, so
  // a test can act while a start runs.
  fakeGameLoadDelay: string | undefined;
  // Opt in with test.use({ fakeGameOn: true, fakeGameSelfAddress: "127.0.0.2/8" }): Foreman's own address on the game
  // network is then that one, so a range that holds 127.0.0.1 puts the browser inside the game network (SPEC 12.6).
  fakeGameSelfAddress: string | undefined;
  // Opt in with test.use({ fakePortalOn: true }): Foreman then reaches the fake mod portal through its proxy.
  fakePortalOn: boolean;
  fakePortal: FakePortal | undefined;
  // Opt in with test.use({ portalAccountOn: true }) beside fakePortalOn: Foreman then starts with the fake's
  // factorio.com account in its environment (SPEC 9.11), so mod downloads are on.
  portalAccountOn: boolean;
  // Opt in with test.use({ fakeIdPOn: true, ignoreHTTPSErrors: true, foremanEnv: { FOREMAN_AUTH_METHODS: "oidc" } }):
  // Foreman then starts with the fake identity provider's issuer, client and certificate, and with the public
  // URL of its own port (SPEC 12.7).
  fakeIdPOn: boolean;
  fakeIdP: FakeIdP | undefined;
  slowNeedsTag: void;
}>({
  // A test may take longer than the 30 s cap (playwright.config.ts) only when
  // tagged @slow, with its reason in a comment by the tag (docs/WORKFLOW.md, "Checks").
  slowNeedsTag: [
    async ({}, use, testInfo) => {
      await use();
      if (testInfo.timeout > capMs && !testInfo.tags.includes("@slow")) {
        throw new Error(`"${testInfo.title}" raised its time limit past ${capMs / 1000} s; tag it @slow with the reason, or make it faster.`);
      }
    },
    { auto: true },
  ],
  foremanEnv: [{}, { option: true }],
  fakeGameOn: [false, { option: true }],
  sidecar: [undefined, { option: true }],
  fakeGameLoadDelay: [undefined, { option: true }],
  fakeGameSelfAddress: [undefined, { option: true }],
  fakePortalOn: [false, { option: true }],
  portalAccountOn: [false, { option: true }],
  fakeIdPOn: [false, { option: true }],
  fakeIdP: async ({ fakeIdPOn }, use) => {
    if (!fakeIdPOn) {
      await use(undefined);
      return;
    }
    const i = await startFakeIdP();
    await use(i);
    await i.stop();
  },
  fakePortal: async ({ fakePortalOn }, use) => {
    if (!fakePortalOn) {
      await use(undefined);
      return;
    }
    const p = await startFakePortal();
    await use(p);
    await p.stop();
  },
  fakeGame: async ({ fakeGameOn, sidecar, fakeGameLoadDelay, fakeGameSelfAddress }, use) => {
    if (!fakeGameOn) {
      await use(undefined);
      return;
    }
    const g = await startFakeGame(sidecar, fakeGameLoadDelay, fakeGameSelfAddress);
    await use(g);
    await g.stop();
  },
  foreman: async ({ foremanEnv, fakeGame, fakePortal, portalAccountOn, fakeIdP, sidecar }, use, testInfo) => {
    const ownPort = fakeIdP ? await freePort() : 0;
    const env = {
      ...(fakeGame ? { DOCKER_HOST: "unix://" + fakeGame.socket, FOREMAN_GAME_NETWORK: fakeGameNetwork } : {}),
      ...(fakeGame && sidecar ? { FOREMAN_GAME_NETWORK_CONTAINER: sidecar.name } : {}),
      // Loopback addresses are never proxied, so only the portal's hosts go through.
      ...(fakePortal ? { HTTPS_PROXY: fakePortal.proxy, SSL_CERT_FILE: fakePortal.caFile } : {}),
      ...(fakePortal && portalAccountOn ? { FOREMAN_FACTORIO_USERNAME: fakePortal.username, FOREMAN_FACTORIO_TOKEN: fakePortal.token } : {}),
      ...(fakeIdP
        ? {
            FOREMAN_LISTEN: `127.0.0.1:${ownPort}`,
            FOREMAN_PUBLIC_URL: `http://127.0.0.1:${ownPort}`,
            FOREMAN_OIDC_ISSUER: fakeIdP.issuer,
            FOREMAN_OIDC_CLIENT_ID: fakeIdP.clientId,
            FOREMAN_OIDC_CLIENT_SECRET: fakeIdP.clientSecret,
            FOREMAN_OIDC_REQUIRED_GROUP: fakeIdP.group,
            SSL_CERT_FILE: fakeIdP.caFile,
          }
        : {}),
      ...foremanEnv,
    };
    const f = await startForeman(env);
    const expected: (string | RegExp)[] = [];
    f.expectError = (match) => expected.push(match);
    await use(f);
    const { exitedEarly } = await f.stop();
    // The checks below may themselves fail the test, which testInfo does not show yet, so this stays true until they pass.
    let teardownFailed = true;
    try {
      expect(exitedEarly, `Foreman exited before the test ended. Last output:\n${f.logs().slice(-2000)}`).toBe(false);
      // docs/WORKFLOW.md: a test fails on any ERROR line it did not declare, and on a
      // declaration that matched nothing. This process belongs to this test alone.
      const matches = (line: string, m: string | RegExp) => (typeof m === "string" ? line.includes(m) : m.test(line));
      const lines = f.errorLines();
      const unexpected = lines.filter((line) => !expected.some((m) => matches(line, m)));
      expect(unexpected, "Foreman wrote ERROR log lines the test did not declare with foreman.expectError").toEqual([]);
      // A test that already failed may have stopped before the error came, so only a passing test must show it.
      if (testInfo.status === "passed") {
        const missing = expected.filter((m) => !lines.some((line) => matches(line, m))).map(String);
        expect(missing, "foreman.expectError declared lines Foreman never wrote").toEqual([]);
      }
      teardownFailed = false;
    } finally {
      // The process and its data directory are gone now, so this is the last chance to keep its output.
      if (failedUnexpectedly(testInfo) || (teardownFailed && testInfo.expectedStatus !== "failed")) {
        // A file, not a body: the list reporter writes no body attachment to disk. Playwright copies the
        // file into the test's output folder, so the temporary one goes at once.
        const dir = mkdtempSync(join(tmpdir(), "foreman-e2e-log-"));
        try {
          const path = join(dir, "foreman-output.log");
          writeFileSync(path, attachableLogs(f.logs(), Object.entries(env)));
          await testInfo.attach("foreman-output.log", { path, contentType: "text/plain" });
        } finally {
          rmSync(dir, { recursive: true, force: true });
        }
      }
    }
  },
  baseURL: async ({ foreman }, use) => use(foreman.url),
});

export { expect };

const repo = join(import.meta.dirname, "..", "..");

// The image Foreman runs for 2.1.24 worlds: the exact tag, with the Makefile's digest left off (SPEC 10.1).
export const image21 = /^GAME_IMAGE_2_1\s*:=\s*([^\s@]+)/m.exec(readFileSync(join(repo, "Makefile"), "utf8"))![1];

// The same for 2.0 worlds, and the game version it names. The fake portal's generated mods are made for 2.0.
export const image20 = /^GAME_IMAGE_2_0\s*:=\s*([^\s@]+)/m.exec(readFileSync(join(repo, "Makefile"), "utf8"))![1];
export const version20 = image20.split(":")[1];

// What the Server page and the click budgets read: the state badge, the "Done:" box, and the wait for a slow step.
export const live = { timeout: 20_000 };
export const stateBadge = (page: Page) => page.locator("main h1 .state");

// Records every sentence #announcer and #alerts read from now on, for
// said() to return in order (DESIGN 7.5). A page load drops the record.
export async function recordSaid(page: Page) {
  await page.evaluate(() => {
    const said: string[] = [];
    (window as unknown as { foremanSaid: string[] }).foremanSaid = said;
    for (const id of ["announcer", "alerts"]) {
      const region = document.getElementById(id);
      if (!region) continue;
      new MutationObserver(() => {
        const text = region.textContent!.trim();
        if (text) said.push(text);
      }).observe(region, { childList: true, characterData: true, subtree: true });
    }
  });
}

// What the live regions read since recordSaid, in order.
export const said = (page: Page) => page.evaluate(() => (window as unknown as { foremanSaid: string[] }).foremanSaid);
// A Done message: a toast where the page has moved onto them (DESIGN 6), else an in-page box.
export const doneBox = (page: Page) => page.locator(".message--success, #toasts .toast--success").filter({ hasText: "Done:" });

// How many game containers the fake has been asked to create, so a test sees a game start again.
// One-off runs do not count: a view of a stopped world may start a read of its save's players
// by itself (SPEC 8.14), and that is not a start.
export const creates = async (g: FakeGame) => (await g.state()).game_creates.length;

export const adminPassword = "correct horse battery";

// Creates the first admin, "admin", through the setup page; it lands on the
// Server page.
export async function createAdmin(page: Page) {
  await page.goto("/setup");
  await page.getByLabel("Username").fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(adminPassword);
  await page.getByLabel("Confirm password").fill(adminPassword);
  await page.getByRole("button", { name: "Create admin account" }).click();
  await expect(page).toHaveURL("/");
}

// Opens the user menu at the top right, which holds the language row, the
// theme row and Sign out (DESIGN 6, "User menu").
export async function openMenu(page: Page) {
  const menu = page.locator("details.menu");
  if (!(await menu.evaluate((el: HTMLDetailsElement) => el.open))) await menu.locator(":scope > summary").click();
}

// Signs out through the user menu: two clicks (DESIGN 6).
export async function signOut(page: Page, name = "Sign out") {
  await openMenu(page);
  await page.getByRole("button", { name }).click();
}

// Opens the user menu's language row, which lists the other seven languages
// (DESIGN 6, "User menu").
export async function openLanguages(page: Page) {
  await openMenu(page);
  const langs = page.locator("details.menu__langs");
  if (!(await langs.evaluate((el: HTMLDetailsElement) => el.open))) await langs.locator("summary").click();
}

// Picks a language in the user menu by its tag, such as "de": one of the
// seven submit buttons to POST /language under the language row (SPEC 22.2).
export async function pickLanguage(page: Page, tag: string) {
  await openLanguages(page);
  await page.locator(`details.menu button[name="lang"][value="${tag}"]`).click();
}

// The main navigation's tabs (DESIGN 6).
export function mainNav(page: Page) {
  return page.getByRole("navigation", { name: "Main" });
}

// A zip of stored (uncompressed) entries, enough for Foreman to read its directory.
export function makeZip(entries: Record<string, string>): Buffer {
  const parts: Buffer[] = [];
  const central: Buffer[] = [];
  let offset = 0;
  for (const [name, text] of Object.entries(entries)) {
    const nameBuf = Buffer.from(name);
    const body = Buffer.from(text);
    const crc = crc32(body);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(33, 12); // 1980-01-01
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(body.length, 18);
    local.writeUInt32LE(body.length, 22);
    local.writeUInt16LE(nameBuf.length, 26);
    parts.push(local, nameBuf, body);

    const head = Buffer.alloc(46);
    head.writeUInt32LE(0x02014b50, 0);
    head.writeUInt16LE(20, 4);
    head.writeUInt16LE(20, 6);
    head.writeUInt16LE(33, 14);
    head.writeUInt32LE(crc, 16);
    head.writeUInt32LE(body.length, 20);
    head.writeUInt32LE(body.length, 24);
    head.writeUInt16LE(nameBuf.length, 28);
    head.writeUInt32LE(offset, 42);
    central.push(head, nameBuf);
    offset += local.length + nameBuf.length + body.length;
  }
  const dirBytes = Buffer.concat(central);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(central.length / 2, 8);
  end.writeUInt16LE(central.length / 2, 10);
  end.writeUInt32LE(dirBytes.length, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...parts, dirBytes, end]);
}

// A mod zip to seed into the world's mods folder: factorio is the game line its
// info.json declares; the version defaults to 1.0.0.
export interface SeedMod {
  factorio: string;
  version?: string;
  // title is the mod's display title in info.json, its author's text.
  title?: string;
  enabled?: boolean;
  deps?: string[];
}

// Makes the active world "base", a 2.1.24 world unless version says otherwise,
// holding one real save (SPEC 5.1: a world is a folder a person can make by
// hand), with a game password when one is given.
export function seedWorld(
  f: Foreman,
  // mods maps the name of each mod to the Factorio version its zip declares, or to a SeedMod.
  opts: { fixture?: string; spaceAge?: boolean; gamePassword?: string; mods?: Record<string, string | SeedMod>; version?: string } = {},
) {
  const version = opts.version ?? "2.1.24";
  const dir = join(f.dataDir, "worlds", "base");
  for (const sub of ["saves", "mods", "config"]) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(
    join(dir, "world.json"),
    JSON.stringify({ format_version: 1, name: "Base", game_version: version, space_age: opts.spaceAge ?? false, created_at: "2026-11-01T10:00:00Z" }),
  );
  if (opts.gamePassword) {
    writeFileSync(join(dir, "config", "server-settings.json"), JSON.stringify({ name: "Base", description: "", visibility: { public: false, lan: false }, game_password: opts.gamePassword }));
  }
  if (opts.mods) {
    const spaceAgeOn = opts.spaceAge ?? false;
    // The 2.1 line has the always-on built-in mod "recycler"; 2.0 does not.
    const list = [
      { name: "base", enabled: true },
      ...(version.startsWith("2.1") ? [{ name: "recycler", enabled: true }] : []),
      ...["elevated-rails", "quality", "space-age"].map((name) => ({ name, enabled: spaceAgeOn })),
    ];
    for (const [name, seed] of Object.entries(opts.mods)) {
      const { factorio, version: modVersion = "1.0.0", title, enabled = true, deps } = typeof seed === "string" ? ({ factorio: seed } as SeedMod) : seed;
      const info = JSON.stringify({ name, version: modVersion, ...(title ? { title } : {}), factorio_version: factorio, ...(deps ? { dependencies: deps } : {}) });
      writeFileSync(join(dir, "mods", `${name}_${modVersion}.zip`), makeZip({ [`${name}_${modVersion}/info.json`]: info }));
      list.push({ name, enabled });
    }
    writeFileSync(join(dir, "mods", "mod-list.json"), JSON.stringify({ mods: list }));
  }
  const save = join(dir, "saves", "base.zip");
  copyFileSync(join(repo, "internal", "savefile", "testdata", opts.fixture ?? "2.1.24-no-space-age.zip"), save);
  const at = new Date(Date.now() - 3_600_000);
  utimesSync(save, at, at);
  const db = new DatabaseSync(join(f.dataDir, "foreman.db"));
  try {
    db.prepare("INSERT INTO active_worlds (world_id, since) VALUES (?, ?)").run("base", 0);
  } finally {
    db.close();
  }
}

// Makes a second, inactive world "second" named "Second", written as a
// folder (SPEC 5.1), with one save an hour old.
// playedAt is when the save was written, the world's "Last played"; the default is an hour ago.
export function seedSecond(f: Foreman, opts: { fixture?: string; spaceAge?: boolean; version?: string; playedAt?: Date } = {}) {
  const { fixture = "2.1.24-no-space-age.zip", spaceAge = false, version = "2.1.24" } = opts;
  const dir = join(f.dataDir, "worlds", "second");
  for (const sub of ["saves", "mods", "config"]) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(
    join(dir, "world.json"),
    JSON.stringify({ format_version: 1, name: "Second", game_version: version, space_age: spaceAge, created_at: "2026-11-02T10:00:00Z" }),
  );
  const save = join(dir, "saves", "base.zip");
  copyFileSync(join(repo, "internal", "savefile", "testdata", fixture), save);
  const at = opts.playedAt ?? new Date(Date.now() - 3_600_000);
  utimesSync(save, at, at);
}

// The mods tests' start: signs in as the admin, seeds the active world "base" and its game image, and
// ends on the Server page. With start, the game is started and the page shows it running.
export async function setUpModsWorld(page: Page, f: Foreman, g: FakeGame, opts: Parameters<typeof seedWorld>[1] & { start?: boolean } = {}) {
  await createAdmin(page);
  // A mod list is always written, so the world's mods show as the game would load them.
  seedWorld(f, { mods: {}, ...opts });
  await g.call("/image", { ref: opts.version?.startsWith("2.0") ? image20 : image21, on: true });
  await page.goto("/");
  await expect(stateBadge(page)).toHaveText("Stopped", live);
  if (!opts.start) return;
  await page.getByRole("button", { name: "Start server" }).click();
  await expect(stateBadge(page)).toHaveText("Running", live);
}

// After a switch the Server page loads again; the sentence is
// read out on the new page and focus is on the control heading (DESIGN 5, 7.5).
export async function expectFollowed(page: Page, sentence: string) {
  await expect(page.locator("#announcer")).toContainText(sentence, { timeout: 5000 });
  expect(await page.evaluate(() => document.activeElement?.id)).toBe("control-heading");
}

// The Snapshots selection bar, Generate's action bar and the save bars of
// long forms stick to the window's foot (DESIGN 6, "The 320 px rules", rule
// 7). So at some scroll positions one lies over a control and axe's
// target-size rule counts that control as partly covered.
// That is not a barrier: a pointer user scrolls the control out from under the
// bar, and the page's scroll-padding keeps a focused control clear of it
// (WCAG 2.4.11, tested per bar in sticky-bars.spec.ts). So a target-size
// finding is dropped only when axe says the control is obscured rather than
// small, the control's own box is at least 24 by 24 px, and it lies under one
// of those bars while the bar is sticky. Every other finding still fails.
// Todd approved this exception on 2026-11-13.
const stickyBars = ".select-bar, .form-foot";
type AxeCheck = { id: string; data?: unknown };
type AxeNode = { target: unknown[]; any?: AxeCheck[]; all?: AxeCheck[]; none?: AxeCheck[] };
type AxeViolation = { id: string; nodes: AxeNode[] };

// axe-core 4.14 marks a target that is big enough but partly covered with
// this key on its target-size check; a target that is simply too small has
// none. The node's target-offset check is axe's other way to pass (enough
// space around a small target), so it says nothing about why size failed.
function onlyObscured(n: AxeNode): boolean {
  const sizeChecks = [...(n.any ?? []), ...(n.all ?? []), ...(n.none ?? [])].filter((c) => c.id === "target-size");
  return sizeChecks.length > 0 && sizeChecks.every((c) =>
    typeof c.data === "object" && c.data !== null && (c.data as { messageKey?: unknown }).messageKey === "partiallyObscured");
}

async function withoutTargetsUnderStickyBars<V extends AxeViolation>(page: Page, violations: V[]): Promise<V[]> {
  const kept: V[] = [];
  for (const v of violations) {
    if (v.id !== "target-size") { kept.push(v); continue; }
    const nodes = [];
    for (const n of v.nodes) {
      const selector = n.target.length === 1 && typeof n.target[0] === "string" ? n.target[0] : null;
      const covered = selector !== null && onlyObscured(n) && await page.evaluate(([sel, bars]) => {
        const el = document.querySelector(sel);
        if (!el || el.closest(bars)) return false;
        const r = el.getBoundingClientRect();
        if (r.width < 24 || r.height < 24) return false;
        return [...document.querySelectorAll(bars)].some((bar) => {
          if (getComputedStyle(bar).position !== "sticky") return false;
          const b = bar.getBoundingClientRect();
          return b.width > 0 && r.left < b.right && r.right > b.left && r.top < b.bottom && r.bottom > b.top;
        });
      }, [selector, stickyBars] as const);
      if (!covered) nodes.push(n);
    }
    if (nodes.length) kept.push({ ...v, nodes });
  }
  return kept;
}

// Opens a page the way a link does and then submits a form there, as a hand-built
// post, so a test reaches an answer to a post that no link or button leads to.
export async function postFrom(page: Page, from: string, action: string, fields: [string, string][]) {
  await page.goto(from);
  await page.evaluate(
    ([to, pairs]) => {
      const form = document.createElement("form");
      form.method = "post";
      form.action = to;
      for (const [name, value] of pairs) {
        const input = document.createElement("input");
        input.type = "hidden";
        input.name = name;
        input.value = value;
        form.append(input);
      }
      document.body.append(form);
      form.submit();
    },
    [action, fields] as const,
  );
  await page.waitForURL((u) => u.pathname === action);
}

// Every page visited passes these (SPEC 17.1 and 17.2, DESIGN 10).
export async function checkPage(page: Page) {
  // Let colour transitions end first, so axe never measures a button halfway
  // between two looks (a hover or a state change just made). Endless
  // animations, such as the starting lamp's sweep, are left running.
  // Chromium can report a transition inside closed details as finished while
  // leaving its finished promise pending. Wait on state before running axe.
  // A swap still settling is waited for too: a page's script may scroll the
  // window when it settles (log.js puts the scroll back after a command).
  await page.waitForFunction(() =>
    document.getAnimations()
      .filter((a) => a.effect?.getTiming().iterations !== Infinity)
      .every((a) => a.playState !== "running") &&
    !document.querySelector(".htmx-swapping, .htmx-settling"),
  );
  // axe runs with the window at the page's top, where nothing has scrolled
  // under the top bar that is pinned on a wide screen (DESIGN 7, "The top
  // bar"): a control scrolled under it is not too small, only out of view,
  // and axe still checks every control on the page. The scroll goes back.
  const at = await page.evaluate(() => {
    const was = { x: window.scrollX, y: window.scrollY };
    window.scrollTo({ left: 0, top: 0, behavior: "instant" });
    return was;
  });
  const results = await new AxeBuilder({ page }).withTags(wcagTags).analyze();
  // Whether a target is only under a sticky bar is read where axe saw it, at the top.
  const violations = await withoutTargetsUnderStickyBars(page, results.violations);
  await page.evaluate((at) => window.scrollTo({ left: at.x, top: at.y, behavior: "instant" }), at);
  expect(violations, `axe on ${page.url()}`).toEqual([]);
  if ((page.viewportSize()?.width ?? 1000) > 320) return;

  const size = await page.evaluate(() => ({
    scroll: document.documentElement.scrollWidth,
    client: document.documentElement.clientWidth,
  }));
  expect(size.scroll, `horizontal scroll on ${page.url()}`).toBeLessThanOrEqual(size.client);

  // DESIGN 8.3: a date, a clock, a zone or a size never breaks inside itself. The
  // zone, such as "GMT+5:45", is its own .nowrap unit and may take a line to itself.
  const broken = await page.evaluate(() =>
    [...document.querySelectorAll<HTMLElement>(".nowrap, td.num")]
      .filter((el) => {
        const range = document.createRange();
        range.selectNodeContents(el);
        return new Set([...range.getClientRects()].filter((r) => r.width > 0).map((r) => Math.round(r.top))).size > 1;
      })
      .map((el) => el.textContent),
  );
  expect(broken, `text that wraps inside itself on ${page.url()}`).toEqual([]);

  // A button's label stays inside its box at large text and long translations (SPEC 17.2, 22.7).
  const spill = await page.evaluate(() =>
    [...document.querySelectorAll<HTMLElement>("button, a.button")]
      .filter((el) => {
        const box = el.getBoundingClientRect();
        if (box.width === 0) return false;
        const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
        for (let n = walker.nextNode(); n; n = walker.nextNode()) {
          if (!n.textContent?.trim() || n.parentElement?.closest(".visually-hidden")) continue;
          const range = document.createRange();
          range.selectNodeContents(n);
          for (const r of range.getClientRects()) {
            if (r.width > 0 && (r.right > box.right + 0.5 || r.left < box.left - 0.5)) return true;
          }
        }
        return false;
      })
      .map((el) => `${el.textContent?.trim()} (${Math.round(el.getBoundingClientRect().width)} px wide, ${el.scrollWidth} px of text)`),
  );
  expect(spill, `button text that runs past its button on ${page.url()}`).toEqual([]);

  const targets = await page.evaluate(() =>
    [...document.querySelectorAll<HTMLElement>("a, button, input, select, textarea")]
      .filter((el) => {
        const r = el.getBoundingClientRect();
        const s = getComputedStyle(el);
        // The skip link is clipped until focused; the keyboard test measures it then.
        return r.width > 0 && r.height > 0 && s.visibility !== "hidden" && s.clipPath === "none";
      })
      .map((el) => {
        // A radio or checkbox inside its label is tapped through the label (DESIGN 7.2).
        const box = el instanceof HTMLInputElement ? (el.closest("label") ?? el) : el;
        const r = box.getBoundingClientRect();
        return { what: el.outerHTML.slice(0, 80), w: r.width, h: r.height };
      }),
  );
  for (const t of targets) {
    const least = Math.min(t.w, t.h);
    // SPEC 17.2 sets 24 px as the floor.
    expect(least, `target size of ${t.what} on ${page.url()}`).toBeGreaterThanOrEqual(24);
    // DESIGN asks for 44 px; a smaller target is reported, not failed.
    if (least < 44) {
      test.info().annotations.push({
        type: "finding",
        description: `${new URL(page.url()).pathname}: ${t.what} is ${Math.round(t.w)} by ${Math.round(t.h)} px, under 44`,
      });
    }
  }
}

// Moves focus to a control with the Tab key alone, so a test shows that the
// control can be reached from the keyboard. Gives up after `limit` presses.
export async function tabTo(page: Page, target: Locator, limit = 150) {
  const handle = await target.elementHandle();
  if (!handle) throw new Error("tabTo: no such element");
  for (let i = 0; i < limit; i++) {
    if (await handle.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press("Tab");
  }
  throw new Error(`tabTo: not reached in ${limit} Tab presses`);
}

// On a phone Generate's planet rows start closed, so the preview sits near
// the top (DESIGN 8.6); this opens a planet's row, in every tab, where it is
// closed. It sends no preview for the planet already shown.
export async function openPlanetRow(page: Page, planet = "nauvis") {
  const row = page.locator(`#mg-resources-${planet}`);
  if (!(await row.evaluate((d) => (d as HTMLDetailsElement).open))) await row.locator("summary").click();
  await expect(row).toHaveJSProperty("open", true);
}

// The rarer Mods tools (match to the save, upload, mod settings) sit in a
// disclosure that is closed on a phone and always open on a wide window.
// The Mods tab shows one of two views, picked by its segmented control
// (DESIGN 8.11): Installed mods (Match, the list and the tools) or Find a
// mod (the results). Typing a search shows Find a mod by itself.
export async function showModsView(page: Page, view: "installed" | "find") {
  const radio = page.locator(`#mods-view-${view}`);
  if (await radio.isChecked()) return;
  await page.locator(`label:has(#mods-view-${view})`).click();
  await expect(radio).toBeChecked();
}

export async function openModTools(page: Page) {
  await showModsView(page, "installed");
  const tools = page.locator("#mod-tools");
  // A wide window opens it by script, so wait for that instead of clicking.
  if ((page.viewportSize()?.width ?? 1280) >= 1024) return expect(tools).toHaveJSProperty("open", true);
  if (await tools.evaluate((el) => (el as HTMLDetailsElement).open)) return;
  await page.locator("#mod-tools > summary").click();
  await expect(tools).toHaveJSProperty("open", true);
}

// Runs act and waits until htmx has swapped in and settled the element
// with this id. Waiting for the reply or for text is not enough: the reply
// can arrive before the swap, and the old page may already hold the text.
export async function redrawn(page: Page, id: string, act: () => Promise<unknown>) {
  await page.evaluate((id) => {
    const w = window as unknown as { __redrawn?: Promise<void> };
    w.__redrawn = new Promise<void>((done) => {
      const on = (e: Event) => {
        if ((e as CustomEvent).detail?.target?.id !== id) return;
        document.removeEventListener("htmx:afterSettle", on);
        done();
      };
      document.addEventListener("htmx:afterSettle", on);
    });
  }, id);
  await act();
  await page.evaluate(() => (window as unknown as { __redrawn?: Promise<void> }).__redrawn);
}

// Runs act, which posts a form that swaps <main> in place (swap.js), and
// waits for the swap: the page did not reload and no history entry was added
// (SPEC 17, DESIGN 6 "Toasts"). what names the post in a failure.
export async function inPlace(page: Page, act: () => Promise<unknown>, what = "the post") {
  const done = await markInPlace(page, what);
  await redrawn(page, "main", act);
  await done();
}

// inPlace in two calls, for a test that waits for the swap its own way, such
// as after an upload's progress: markInPlace marks the page now, and the
// function it gives checks, once the swap is done, that the page did not
// reload and no history entry was added.
export async function markInPlace(page: Page, what = "the post") {
  await page.evaluate(() => ((window as unknown as { __mark: number }).__mark = 1));
  const before = await page.evaluate(() => history.length);
  return async () => {
    expect(await page.evaluate(() => (window as unknown as { __mark?: number }).__mark), `${what} did not reload the page`).toBe(1);
    expect(await page.evaluate(() => history.length), `${what} added no history entry`).toBe(before);
  };
}

// A change's row on the review page, found by the name it starts with.
export const planRow = (page: Page, name: string) => page.locator("#mod-plan .plan-row", { hasText: new RegExp(`^\\s*${name}(\\s|$)`) });

// Drops files on the drop zone whose file input has this id, as a browser
// does: dragenter on the page, then dragover and drop on the zone. A string
// body is read as Latin-1 bytes. before runs once the page and the zone show
// their drag states, and just before the drop.
export async function dropFile(
  page: Page,
  zone: string,
  files: { name: string; body: Buffer | string; type?: string }[],
  before?: () => Promise<void>,
) {
  const dt = await page.evaluateHandle(
    (files) => {
      const dt = new DataTransfer();
      for (const f of files) dt.items.add(new File([Uint8Array.from(atob(f.b64), (c) => c.charCodeAt(0))], f.name, { type: f.type }));
      return dt;
    },
    // Base64, not an array of numbers: a 4 MB file as a JSON array is slow
    // enough to time a test out on a loaded machine.
    files.map((f) => ({ name: f.name, type: f.type ?? "", b64: (typeof f.body === "string" ? Buffer.from(f.body, "latin1") : f.body).toString("base64") })),
  );
  const area = page.locator(`#${zone}`).locator("..");
  await page.dispatchEvent("body", "dragenter", { dataTransfer: dt });
  await area.dispatchEvent("dragover", { dataTransfer: dt });
  await before?.();
  await area.dispatchEvent("drop", { dataTransfer: dt });
}

// Waits until a list's motion has ended (listmotion.js, DESIGN 6, Motion):
// a swapped list eases what it moves over 330 ms, so a test that reads where
// things settle, or what a click at a point hits, reads after it. Call it
// only once the swapped content is on the page (wait for something the
// reply shows first): before the swap there is no motion yet, so it would
// return at once and the test would read the page mid-slide.
export async function motionDone(page: Page) {
  await page.waitForFunction(() => !document.querySelector("[data-ghost]") && document.getAnimations().every((a) => a.constructor !== Animation));
}
