/// <reference types="node" />
import { expect, type Page } from "@playwright/test";
import { listeningPort } from "../tests/foreman.js";
import { spawn } from "node:child_process";
import { copyFileSync, mkdirSync, readFileSync, utimesSync, writeFileSync } from "node:fs";
import { request } from "node:http";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";

// What the real-game specs share. They run through `make e2e-game`, inside
// the Playwright image with the host's Docker socket, and start bin/foreman,
// which starts the pinned game images.

export const password = "correct horse battery";
export const repo = join(import.meta.dirname, "..", "..");
const dockerSocket = process.env.DOCKER_HOST?.replace(/^unix:\/\//, "") || "/var/run/docker.sock";

// The image Foreman runs for a world of a pinned version: the exact tag.
// make e2e-game has checked that each tag on this host is the Makefile's
// pinned digest.
const pinned = (line: string) => new RegExp(`^GAME_IMAGE_${line}\\s*:=\\s*([^\\s@]+)`, "m").exec(readFileSync(join(repo, "Makefile"), "utf8"))![1];
export const image21 = pinned("2_1");
export const image11 = pinned("1_1");

// Every container and data folder of these specs starts with this, so make
// e2e-game removes them even after a failure.
export const prefix = "e3game-";

// The game takes a while to load a map and to answer on RCON.
export const gameTimeout = { timeout: 180_000 };

// One call to the Docker API over the socket.
export function dockerCall(method: string, path: string): Promise<{ status: number; body: string }> {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath: dockerSocket, method, path }, (res) => {
      let body = "";
      res.on("data", (d) => (body += d));
      res.on("end", () => resolve({ status: res.statusCode ?? 0, body }));
    });
    req.on("error", reject);
    req.end();
  });
}

// Fails the test at once when the image is not on this host: nothing is
// downloaded (SPEC 3.7). make e2e-game checks first; this guards a direct run.
export async function requireImage(image: string) {
  const r = await dockerCall("GET", `/images/${encodeURIComponent(image)}/json`);
  expect(r.status, `the game image ${image} is not on this host. Pull it with docker pull, then run again`).toBe(200);
}

// A container that is gone is not running.
export async function isRunning(name: string): Promise<boolean> {
  const r = await dockerCall("GET", `/containers/${name}/json`);
  return r.status === 200 && JSON.parse(r.body).State.Running === true;
}

// The image a container was made from.
export async function containerImage(name: string): Promise<string> {
  const r = await dockerCall("GET", `/containers/${name}/json`);
  expect(r.status, `container ${name}`).toBe(200);
  return JSON.parse(r.body).Config.Image;
}

export async function removeContainer(name: string) {
  // Not found is fine: the test may have failed before it was made.
  const r = await dockerCall("DELETE", `/containers/${name}?force=true&v=true`);
  if (r.status !== 204 && r.status !== 404) throw new Error(`could not remove ${name}: ${r.status} ${r.body}`);
}

// The data folder of one test. The path Foreman gives Docker for binds must
// be the host's path, so the Makefile mounts the repository at its own path.
export const dataDirOf = (id: string) => join(repo, ".cache", "e2e-game", id);

export type RealForeman = { url: string; logs: () => string; stop: () => Promise<void> };

export async function startForeman(dataDir: string): Promise<RealForeman> {
  mkdirSync(dataDir, { recursive: true });
  let out = "";
  const proc = spawn(join(repo, "bin", "foreman"), ["serve"], {
    env: {
      ...process.env,
      FOREMAN_DATA_DIR: dataDir,
      FOREMAN_HOST_DATA_DIR: dataDir,
      FOREMAN_GAME_UID: String(process.getuid?.() ?? 0),
      FOREMAN_GAME_GID: String(process.getgid?.() ?? 0),
      // The Playwright container is on this run's own network, which the game joins too.
      FOREMAN_GAME_NETWORK: process.env.FOREMAN_E2E_GAME_NETWORK ?? "",
      FOREMAN_LISTEN: "127.0.0.1:0",
      HTTPS_PROXY: "http://127.0.0.1:9",
      HTTP_PROXY: "http://127.0.0.1:9",
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  proc.stdout.on("data", (d) => (out += d));
  proc.stderr.on("data", (d) => (out += d));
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
    logs: () => out,
    stop: async () => {
      if (proc.exitCode === null) {
        const exited = new Promise((r) => proc.once("exit", r));
        proc.kill("SIGTERM");
        await exited;
      }
    },
  };
}

// A world holding one real 2.1 save made without Space Age (SPEC 5.1). The
// active one is also recorded as active.
export function seedWorld(dataDir: string, id: string, name: string, save: string, active: boolean) {
  const dir = join(dataDir, "worlds", id);
  for (const sub of ["saves", "mods", "config"]) mkdirSync(join(dir, sub), { recursive: true });
  writeFileSync(
    join(dir, "world.json"),
    JSON.stringify({ format_version: 1, name, game_version: "2.1.24", space_age: false, created_at: "2026-11-01T10:00:00Z" }),
  );
  const file = join(dir, "saves", save);
  copyFileSync(join(repo, "internal", "savefile", "testdata", "2.1.24-no-space-age.zip"), file);
  const at = new Date(Date.now() - 3_600_000);
  utimesSync(file, at, at);
  if (!active) return;
  const db = new DatabaseSync(join(dataDir, "foreman.db"));
  try {
    db.prepare("INSERT INTO active_worlds (world_id, since) VALUES (?, ?)").run(id, 0);
  } finally {
    db.close();
  }
}

// Makes the first admin through the setup page, which signs them in.
export async function createAdmin(page: Page, url: string) {
  await page.goto(url + "/setup");
  await page.getByLabel("Username").fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByLabel("Confirm password").fill(password);
  await page.getByRole("button", { name: "Create admin account" }).click();
  await expect(page).toHaveURL(url + "/");
}

export const stateBadge = (page: Page) => page.locator("main h1 .state");
// The players region with no one on: a save nobody has played says so, one
// with known players says nobody is online (SPEC 8.1, "Players of a save").
export const noPlayers = /^(No one has played this world yet\.|Nobody is online\.)$/;
// The Server page after an action: its result address keeps ?result=1 until
// the result toast drops it (DESIGN 6, "Toasts").
export const atServer = (url: string) => new RegExp("^" + url.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "/(\\?result=1)?$");
// The facts list beside the heading: uptime, game version, save.
export const facts = (page: Page) => page.locator("main [sse-swap=facts]");

// The real game loads a small map in about a second, so an operation may be
// over before a check can look at it. A page script notes every step the page
// ever showed, across reloads, and the test asserts on that.
export const noteSteps = () => {
  const note = () => {
    const seen: string[] = JSON.parse(sessionStorage.getItem("stepsSeen") ?? "[]");
    for (const li of document.querySelectorAll(".steps li")) {
      const text = (li.textContent ?? "").replace(/\s+/g, " ").trim();
      if (text && !seen.includes(text)) seen.push(text);
    }
    sessionStorage.setItem("stepsSeen", JSON.stringify(seen));
  };
  new MutationObserver(note).observe(document, { childList: true, subtree: true, characterData: true });
  document.addEventListener("DOMContentLoaded", note);
};

export const stepsSeen = (page: Page): Promise<string[]> => page.evaluate(() => JSON.parse(sessionStorage.getItem("stepsSeen") ?? "[]"));

// Sends a command on the Console tab until the game's reply, as the page
// shows it, matches want, and returns the match. The game answers the first
// Lua command of a map only with a warning that it disables achievements,
// and runs it when it is sent again, so a command is sent at most twice.
export async function consoleUntil(page: Page, url: string, command: string, want: RegExp): Promise<RegExpExecArray> {
  await page.goto(url + "/console");
  const history = page.getByRole("region", { name: "Console history" });
  const seen = async () => want.exec(((await history.textContent().catch(() => "")) ?? "").replace(/\s+/g, " "));
  for (let i = 0; ; i++) {
    await page.getByLabel("Command").fill(command);
    await page.getByLabel("Command").press("Enter");
    try {
      await expect.poll(seen, { timeout: 20_000 }).not.toBeNull();
      return (await seen())!;
    } catch (e) {
      if (i === 1) throw new Error(`the game never replied with ${want} to ${command}; the history says: ${await history.textContent().catch(() => "")}`, { cause: e });
    }
  }
}
