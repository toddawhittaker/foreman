/// <reference types="node" />
import { test, type Browser, type BrowserContext, type CDPSession, type Locator, type Page } from "@playwright/test";
import { listeningPort } from "../tests/foreman.js";
import { spawn } from "node:child_process";
import { mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// The product demo video: a scripted walk through the most common tasks
// against the real game and the real mod portal, recorded at 1920 x 1080.
// `make demo-check` runs it and saves a screenshot after each scene;
// `make demo` records it and builds the video (e2e/demo/build.sh).
//
// To change the video, edit the storyboard below: each scene has a caption
// and a function that drives the page. Wrap a wait in `d.fast(...)` and the
// video plays it eight times faster. Scenes find controls by role and label
// as the tests do, so a UI change that renames a control stops the run at
// that scene instead of recording the wrong thing.

const repo = join(import.meta.dirname, "..", "..");
const out = join(repo, ".cache", "demo");
const dataDir = join(out, "data");
const record = process.env.DEMO_RECORD === "1";

// The game versions the demo's worlds use: the Makefile's pinned test images,
// which make demo has checked are on this host, so nothing is downloaded.
const pinned = (name: string) => /:([^\s@]+)@/.exec(new RegExp(`^${name}\\s*:=\\s*(\\S+)`, "m").exec(readFileSync(join(repo, "Makefile"), "utf8"))![1])![1];
const v21 = pinned("GAME_IMAGE_2_1");
const v11 = pinned("GAME_IMAGE_1_1");

// The browser is 1440 x 810 CSS pixels at 4/3 scale: 1920 x 1080 frames with
// text large enough to read in a video.
const viewport = { width: 1440, height: 810 };
const scale = 4 / 3;
// How much faster the video plays a wait wrapped in d.fast.
const speedUp = 8;

// Which storyboard to record: "short" (about a minute) or "long" (about two
// and a half). make demo passes STORY as DEMO_STORY.
const story = process.env.DEMO_STORY || "short";

// The cards before and after the walk-through, per storyboard.
type Card = { title: string; lines: string[]; code?: string };
const cardSets: Record<string, { intro: Card; outro: Card }> = {
  short: {
    intro: { title: "Self-hosted Factorio servers, run from the browser", lines: ["Each world keeps its own mods, settings and game version."] },
    outro: { title: "Make a world, add mods, start it, switch.", lines: ["Every risky change takes a snapshot first."], code: "github.com/toddawhittaker/foreman" },
  },
  long: {
    intro: { title: "Self-hosted Factorio servers, run from the browser", lines: ["Each world keeps its own mods, settings and game version."] },
    outro: { title: "Run it from the browser, or let your AI assistant do it.", lines: ["Every risky change takes a snapshot first."], code: "github.com/toddawhittaker/foreman" },
  },
};

// The worlds that exist before the video starts. The last one marked
// running is the active, running world when the walk-through begins.
const seed: { name: string; version: string; spaceAge: boolean; run: boolean }[] = [
  { name: "Friends co-op", version: v21, spaceAge: true, run: true },
  { name: "Vanilla 1.1 rerun", version: v11, spaceAge: false, run: false },
  { name: "Space Age main", version: v21, spaceAge: true, run: true },
];

type Scene = { caption: string; run: (d: Director) => Promise<void> };

// What scenes started, such as the terminal, stopped when the run ends or fails.
const cleanups: (() => void)[] = [];

// Step 4 of Generate draws a preview as it opens and again after each change:
// these wait until the picture's address changes and the new picture has loaded.
const previewSrc = (p: Page) => p.evaluate(() => document.querySelector(".gen-preview .pictures img")?.getAttribute("src") ?? "");
const drawnAfter = (p: Page, old: string) =>
  p.waitForFunction(
    (old) => {
      const img = document.querySelector<HTMLImageElement>(".gen-preview .pictures img");
      return !!img && !!img.getAttribute("src") && img.getAttribute("src") !== old && img.complete && img.naturalWidth > 0;
    },
    old,
    { timeout: 180_000 },
  );

const generate: Scene = {
  caption: "Generate a new world",
  run: async (d) => {
    await d.click(d.page.getByRole("link", { name: "Generate a world" }));
    await d.type(d.page.getByLabel("World name"), "Weekend megabase");
    // The game version defaults to the active world's; point at it.
    await d.point(d.page.getByLabel("Game version"));
    await d.wait(900);
    await d.click(d.page.getByRole("button", { name: "Next: Mods" }));
  },
};

const portalMods: Scene = {
  caption: "Add mods straight from the mod portal",
  run: async (d) => {
    await d.addMods([["squeak", "squeak-through-2"], ["rate calc", "RateCalculator"], ["bottleneck lite", "BottleneckLite"]]);
    await d.wait(900);
    await d.click(d.page.getByRole("link", { name: /Next: Review/ }));
    await d.wait(1200);
    // Next installs the mods, then opens step 3.
    await d.click(d.page.getByRole("button", { name: "Next: Mod settings" }).or(d.page.getByRole("link", { name: "Next: Mod settings" })));
    await d.fast(async () => {
      await d.page.getByRole("heading", { level: 1, name: "Mod settings" }).waitFor({ timeout: 120_000 });
      await d.page.locator(".mod-settings-loading").waitFor({ state: "hidden", timeout: 120_000 });
      await d.settled(300);
    });
  },
};

// A mod setting, then step 4 with Rich resources and the amounts drawn on
// the preview. The scene that follows presses Finish.
async function mapSettings(d: Director, linger: number) {
  const p = d.page;
  await d.wait(600);
  await d.click(p.getByLabel("Glowing indicators"));
  await d.wait(600);
  await d.click(p.getByRole("button", { name: "Next: Map settings" }).or(p.getByRole("link", { name: "Next: Map settings" })));
  await p.locator("#generate-form").waitFor({ timeout: 120_000 });
  await d.settled(500);
  await d.fast(() => drawnAfter(p, ""));
  const before = await previewSrc(p);
  await d.choose(p.locator("#generate-preset"), { label: "Rich resources" });
  await d.fast(() => drawnAfter(p, before));
  await d.wait(500);
  await d.click(p.locator("#preview-amounts"));
  await d.fast(async () => {
    await p.waitForFunction(() => document.querySelectorAll(".gen-preview .resources__label").length > 3, null, { timeout: 180_000 });
    await d.wait(300);
  });
  await d.point(p.locator(".gen-preview .pictures .map").first(), 700);
  await d.wait(linger);
}

const finish = (d: Director) => d.click(d.page.getByRole("button", { name: "Finish" }));

const settings: Scene = {
  caption: "Adjust mod settings and map settings",
  run: async (d) => {
    await mapSettings(d, 2600);
    await finish(d);
  },
};

const settingsOnly: Scene = {
  caption: "Adjust mod settings and map settings",
  run: (d) => mapSettings(d, 1600),
};

// Vulcanus's preview with the demolisher territories, then the large view.
const vulcanus: Scene = {
  caption: "Check Vulcanus before you commit: where the demolishers live",
  run: async (d) => {
    const p = d.page;
    const before = await previewSrc(p);
    await d.click(p.locator("#mg-resources-vulcanus > summary"));
    await d.fast(() => drawnAfter(p, before));
    console.log(`demo: the map seed is ${await p.locator("#preview").getAttribute("data-seed")}`);
    await d.wait(600);
    await d.click(p.locator("#preview-territories"));
    await d.fast(async () => {
      await p.getByRole("main").getByText(/Demolisher territories in this picture|no demolisher territories/).first().waitFor({ timeout: 240_000 });
      await d.wait(300);
    });
    await d.point(p.getByRole("main").getByText(/Demolisher territories in this picture/).first(), 600);
    await d.wait(1400);
    await d.click(p.locator(".gen-preview .pictures a.picture").first());
    await p.locator("#large-view").waitFor();
    await d.wait(1200);
    for (let i = 0; i < 2; i++) {
      await d.click(p.locator("#large-in"));
      await d.wait(1100);
    }
    await d.wait(1200);
    await d.click(p.locator("#large-close"));
    await d.wait(500);
    await finish(d);
  },
};

const start: Scene = {
  caption: "Start it: Foreman snapshots both worlds first",
  run: async (d) => {
    await d.wait(700);
    await d.click(d.page.getByRole("link", { name: "Switch to this world" }));
    await d.wait(900);
    await d.click(d.page.locator("section.confirm").getByRole("button", { name: "Switch to Weekend megabase" }));
    await d.fast(() => running(d.page));
    await d.wait(2200);
  },
};

// From the running world's page: one more mod, with a short countdown for
// the players before the restart.
const runningMod: Scene = {
  caption: "Add a mod to a running world: players get a countdown",
  run: async (d) => {
    const p = d.page;
    await d.click(p.getByRole("link", { name: "Mods", exact: true }).first());
    await d.wait(600);
    await d.addMods([["far reach", "far-reach"]]);
    await d.wait(700);
    await d.click(p.getByRole("link", { name: /^Review and install 1 mod/ }));
    await d.wait(900);
    const countdown = p.getByLabel("Countdown in seconds");
    await d.click(countdown);
    await countdown.fill("");
    await countdown.pressSequentially("10", { delay: 90 });
    await d.wait(600);
    await d.click(p.getByRole("button", { name: /^Install 1 mod/ }));
    await d.fast(async () => {
      // The world stops after the countdown, then starts with the new mod.
      await p.locator("main h1 .state", { hasText: "Running" }).first().waitFor({ state: "detached", timeout: 120_000 });
      await running(p);
    });
    await d.wait(2200);
  },
};

const console_: Scene = {
  caption: "Chat and console commands while it runs",
  run: async (d) => {
    const p = d.page;
    await d.click(p.getByRole("link", { name: "Console", exact: true }).first());
    await d.wait(700);
    const command = p.getByLabel("Command", { exact: true });
    for (const line of ["Hello, engineers! New mod is in.", "/evolution"]) {
      await d.type(command, line);
      await d.wait(300);
      await d.click(p.locator("#send"));
      await d.fast(() => d.settled(400));
      await d.wait(1200);
    }
    await d.point(p.locator("#last-reply"), 600);
    await d.wait(1600);
  },
};

const favorite: Scene = {
  caption: "Save the whole setup as a favorite",
  run: async (d) => {
    const p = d.page;
    await d.click(p.getByRole("link", { name: "Worlds", exact: true }).first());
    await d.wait(600);
    await d.click(p.getByRole("main").getByRole("link", { name: "Weekend megabase", exact: true }).first());
    await d.wait(700);
    // The field starts with the world's name; replace it.
    await d.click(p.getByLabel("Favorite name"));
    await p.getByLabel("Favorite name").fill("");
    await p.getByLabel("Favorite name").pressSequentially("Rich Space Age", { delay: 55 });
    await d.wait(300);
    await d.click(p.getByRole("button", { name: "Make favorite" }));
    await p.getByText(/Made the favorite/).first().waitFor();
    await d.wait(1300);
    await d.click(p.getByRole("link", { name: "See all favorites" }));
    await d.wait(2200);
  },
};

const switchFrom = (start: (d: Director) => Promise<void>): Scene => ({
  caption: "Switch to another world in a few clicks",
  run: async (d) => {
    await start(d);
    await d.wait(900);
    await d.click(d.page.getByRole("link", { name: "Switch to Friends co-op" }).or(d.page.getByRole("button", { name: "Switch to Friends co-op" })).first());
    await d.wait(900);
    await d.click(d.page.locator("section.confirm").getByRole("button", { name: "Switch to Friends co-op" }));
    await d.fast(() => running(d.page));
    await d.wait(2500);
  },
});

const token: Scene = {
  caption: "Turn on AI access and make a token",
  run: async (d) => {
    const p = d.page;
    await d.click(p.getByRole("link", { name: "Settings", exact: true }).first());
    await d.wait(600);
    await d.click(p.getByRole("link", { name: "API tokens", exact: true }).first());
    await d.wait(800);
    await d.click(p.getByRole("button", { name: "Turn on MCP access" }));
    await p.getByRole("button", { name: "Turn off MCP access" }).waitFor();
    await d.wait(900);
    await d.type(p.getByLabel("Name", { exact: true }), "Claude");
    await d.wait(300);
    await d.click(p.getByLabel("Admin", { exact: true }));
    await d.wait(500);
    await d.click(p.getByRole("button", { name: "Create token" }));
    await p.locator("#token-endpoint").waitFor();
    d.mcp = { endpoint: await p.locator("#token-endpoint").inputValue(), secret: await p.locator("#token-secret").inputValue() };
    await d.wait(700);
    await d.point(p.locator("#token-secret"), 600);
    await d.wait(1200);
    await d.point(p.locator("#token-endpoint"), 600);
    await d.wait(1600);
  },
};

// The world Claude makes from the favorite in the Claude scene.
const claudeWorld = "Speedrun practice";
const claudeAsk = `Make a new world called ${claudeWorld} from my Rich Space Age favorite, with all its mods, and start it.`;

// Whether Foreman's active world is Claude's world, running: the Server
// page, read in a second tab the video does not show.
async function claudeDone(p: Page) {
  const tab = await p.context().newPage();
  try {
    await tab.goto("/");
    const title = await tab.locator("main h1").first().innerText();
    return title.includes(claudeWorld) && (await tab.locator("main h1 .state", { hasText: "Running" }).count()) > 0;
  } finally {
    await tab.close();
  }
}

// A real Claude Code in a terminal in the browser (ttyd), so the scene is
// recorded like the others. Its home is made fresh for each run: past the
// first-run screens, and allowed to use the foreman MCP server's tools.
const claude: Scene = {
  caption: "Ask your AI assistant to do the work",
  run: async (d) => {
    const p = d.page;
    const term = await startTerminal(d.mcp!);
    cleanups.push(term.stop);
    await p.goto(term.url);
    await p.waitForFunction(() => !!(window as unknown as Term).term, null, { timeout: 30_000 });
    // A margin around the terminal, and the terminal refitted to it, so no
    // line runs off the edge; then the caption again, on this page.
    await p.addStyleTag({ content: "html,body{margin:0;background:#141414} #terminal-container{position:fixed;inset:130px 36px 28px 36px;width:auto!important;height:auto!important}" });
    await p.evaluate(() => window.dispatchEvent(new Event("resize")));
    await d.wait(300);
    await d.caption(d.scene, claude.caption);
    await d.wait(800);
    await d.click(p.locator(".xterm-screen"));
    await d.typeTerm('claude mcp add --transport http foreman "$FOREMAN_MCP" --header "Authorization: Bearer $FOREMAN_TOKEN"');
    await p.keyboard.press("Enter");
    await d.termShows(/Added HTTP MCP server foreman/, 30_000);
    await d.wait(1200);
    await d.typeTerm("claude");
    await p.keyboard.press("Enter");
    await d.fast(() => d.termShows(/❯/, 60_000));
    await d.wait(1000);
    await d.typeTerm(claudeAsk, 28);
    await d.wait(500);
    await p.keyboard.press("Enter");
    // Claude works: the tool calls scroll by, played faster; then its summary.
    // Claude may stop to ask before it switches worlds: the video shows the
    // question at full speed and the recommended answer chosen.
    for (let asked = 0; ; asked++) {
      let question = false;
      await d.fast(async () => {
        question = (await d.termIdle(claudeDone, 400_000)) === "question";
      });
      if (!question) break;
      if (asked > 2) throw new Error("Claude kept asking questions");
      await d.wait(2500);
      await d.page.evaluate(() => (window as unknown as Demo).__demo.ripple());
      await p.keyboard.press("Enter");
    }
    await d.wait(5000);
  },
};

// Back in Foreman: the world Claude made, running, with the favorite's mods.
const result: Scene = {
  caption: "Done: a new world from your favorite, already running",
  run: async (d) => {
    const p = d.page;
    await p.goto("/worlds");
    await d.caption(d.scene, result.caption);
    await d.settled(600);
    await d.point(p.getByRole("main").getByRole("link", { name: claudeWorld, exact: true }).first());
    await d.wait(1600);
    await d.click(p.getByRole("main").getByRole("link", { name: claudeWorld, exact: true }).first());
    await d.wait(1200);
    await d.click(p.getByRole("link", { name: "Mods", exact: true }).first());
    await d.wait(3000);
  },
};

type Term = { term: { buffer: { active: { length: number; getLine(i: number): { translateToString(trim: boolean): string } | undefined } } } };

// ttyd on this container's loopback, running a shell with Claude Code on its
// path and the token scene's MCP endpoint and token in its environment.
async function startTerminal(mcp: { endpoint: string; secret: string }) {
  const home = join(out, "claude-home");
  const work = join(home, "factorio-ops");
  rmSync(home, { recursive: true, force: true });
  mkdirSync(join(home, ".claude"), { recursive: true });
  mkdirSync(work, { recursive: true });
  writeFileSync(
    join(home, ".claude.json"),
    JSON.stringify({ hasCompletedOnboarding: true, theme: "dark", projects: { [work]: { hasTrustDialogAccepted: true, hasCompletedProjectOnboarding: true } } }),
  );
  writeFileSync(join(home, ".claude", "settings.json"), JSON.stringify({ permissions: { allow: ["mcp__foreman"] } }));
  const port = 7681;
  const proc = spawn(
    join(repo, ".cache", "demo-tools", "ttyd"),
    ["-i", "lo", "-p", String(port), "-W", "-t", "fontSize=19", "-t", "disableLeaveAlert=true", "-t", "disableResizeOverlay=true",
      // The DOM renderer: the default WebGL one draws past the box at this page's scale.
      "-t", "rendererType=dom", "-t", "titleFixed=Terminal",
      "-t", 'theme={"background":"#141414","foreground":"#f3f0ea","cursor":"#f5a524"}',
      "bash", "--noprofile", "--norc"],
    {
      cwd: work,
      env: {
        PATH: `${join(repo, "e2e", "demo", "claude", "node_modules", ".bin")}:/usr/local/bin:/usr/bin:/bin`,
        HOME: home,
        TERM: "xterm-256color",
        LANG: "C.UTF-8",
        PS1: "\\[\\e[38;5;214m\\]factorio-ops\\[\\e[0m\\] $ ",
        CLAUDE_CODE_OAUTH_TOKEN: readFileSync(process.env.DEMO_CLAUDE_TOKEN_FILE!, "utf8").trim(),
        DISABLE_AUTOUPDATER: "1",
        CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1",
        FOREMAN_MCP: mcp.endpoint,
        FOREMAN_TOKEN: mcp.secret,
      },
      stdio: "ignore",
    },
  );
  const url = `http://127.0.0.1:${port}/`;
  for (let i = 0; ; i++) {
    if (await fetch(url).then((r) => r.ok, () => false)) break;
    if (i > 50) throw new Error("ttyd did not start");
    await new Promise((r) => setTimeout(r, 200));
  }
  return { url, stop: () => proc.kill("SIGTERM") };
}

const storyboards: Record<string, Scene[]> = {
  short: [generate, portalMods, settings, start, switchFrom((d) => d.click(d.page.getByRole("link", { name: "Switch world" }).first()))],
  long: [
    generate,
    portalMods,
    settingsOnly,
    vulcanus,
    start,
    runningMod,
    console_,
    favorite,
    switchFrom((d) => d.click(d.page.getByRole("link", { name: "Worlds", exact: true }).first())),
    token,
    claude,
    result,
  ],
};
if (!storyboards[story]) throw new Error(`no storyboard named ${story}; use short or long`);
const storyboard = storyboards[story];
const cards = cardSets[story];

// Waits for the world to run. When it does not, the error carries the page's
// own account of what failed, such as a container left from another run.
async function running(p: Page) {
  try {
    await p.locator("main h1 .state", { hasText: "Running" }).first().waitFor({ timeout: 240_000 });
  } catch (e) {
    const main = await p.locator("main").innerText().catch(() => "");
    throw new Error(`the world did not start:\n${main}`, { cause: e });
  }
}

// Moves the drawn pointer, types, clicks and records the fast-forward marks.
class Director {
  page: Page;
  marks: { name: string; t: number }[] = [];
  shots = 0;
  // The MCP endpoint and token the token scene made, for the Claude scene.
  mcp?: { endpoint: string; secret: string };
  // The number of the scene being recorded, for its caption.
  scene = 0;
  constructor(page: Page) {
    this.page = page;
  }
  mark(name: string) {
    this.marks.push({ name, t: Date.now() / 1000 });
  }
  wait(ms: number) {
    return this.page.waitForTimeout(ms);
  }
  async settled(ms = 400) {
    await this.page.waitForLoadState("load");
    await this.wait(ms);
  }
  // Glides the pointer to a control, as a hand would.
  async point(loc: Locator, ms = 650) {
    await loc.scrollIntoViewIfNeeded();
    const box = (await loc.boundingBox())!;
    const x = box.x + Math.min(box.width / 2, 60 + box.width * 0.2);
    const y = box.y + box.height / 2;
    await this.page.evaluate(([x, y, ms]) => (window as unknown as Demo).__demo.move(x, y, ms), [x, y, ms]);
    await this.page.mouse.move(x, y);
  }
  async click(loc: Locator, ms?: number) {
    await this.point(loc, ms);
    await this.wait(120);
    await this.page.evaluate(() => (window as unknown as Demo).__demo.ripple());
    await loc.click();
    // Only the load: a scene adds its own pauses, which set the video's pace.
    await this.page.waitForLoadState("load");
  }
  async type(loc: Locator, text: string) {
    await this.click(loc);
    await loc.pressSequentially(text, { delay: 55 });
  }
  async choose(select: Locator, option: { label: string }) {
    await this.point(select);
    await this.wait(200);
    await this.page.evaluate(() => (window as unknown as Demo).__demo.ripple());
    await select.selectOption(option);
  }
  // Types into the terminal at a typist's pace.
  async typeTerm(text: string, delay = 40) {
    await this.page.keyboard.type(text, { delay });
  }
  // The terminal's text, all of its lines.
  termText() {
    return this.page.evaluate(() => {
      const b = (window as unknown as Term).term.buffer.active;
      const lines: string[] = [];
      for (let i = 0; i < b.length; i++) lines.push(b.getLine(i)?.translateToString(true) ?? "");
      return lines.join("\n");
    });
  }
  async termShows(re: RegExp, timeout: number) {
    const until = Date.now() + timeout;
    while (!re.test(await this.termText())) {
      if (Date.now() > until) throw new Error(`the terminal never showed ${re}:\n${(await this.termText()).trim().split("\n").slice(-30).join("\n")}`);
      await this.wait(250);
    }
  }
  // Waits until done() holds and the terminal has not changed for 4 s:
  // Claude has finished the work and written its summary.
  // Returns "question" instead when Claude is waiting for an answer.
  async termIdle(done: (p: Page) => Promise<boolean>, timeout: number): Promise<"done" | "question"> {
    const until = Date.now() + timeout;
    let last = "";
    let checks = 0;
    let quietSince = Date.now();
    for (;;) {
      const text = await this.termText();
      if (text !== last) {
        last = text;
        quietSince = Date.now();
      } else if (Date.now() - quietSince > 1500 && /Enter to select/.test(text)) {
        return "question";
      } else if (Date.now() - quietSince > 4000) {
        if (await done(this.page)) return "done";
        checks++;
      }
      if (Date.now() > until) throw new Error(`Claude was still working after ${timeout / 1000} s (the result was checked ${checks} times):\n${(await this.termText()).trim().split("\n").slice(-30).join("\n")}`);
      await this.wait(250);
    }
  }
  // Searches the mod portal for each query and adds the mod with that id.
  async addMods(mods: string[][]) {
    const search = this.page.getByLabel("Mod name");
    for (const [query, id] of mods) {
      await this.click(search, 500);
      await search.fill("");
      await search.pressSequentially(query, { delay: 55 });
      const add = this.page.getByRole("button", { name: `Add ${id} to the plan` });
      await add.waitFor();
      await this.wait(450);
      await this.click(add);
      await this.wait(550);
    }
  }
  // A wait the video plays faster.
  async fast(fn: () => Promise<unknown>) {
    this.mark("fast-start");
    await fn();
    this.mark("fast-end");
  }
  caption(n: number, text: string) {
    return this.page.evaluate((html) => (window as unknown as Demo).__demo.caption(html), n ? `<b>${n}</b>${text}` : "");
  }
  async shot(name: string) {
    if (!record) await this.page.screenshot({ path: join(out, "shots", `${String(++this.shots).padStart(2, "0")}-${name}.png`) });
  }
}

type Demo = { __demo: { move(x: number, y: number, ms: number): Promise<void>; ripple(): void; caption(html: string): void } };

// Runs in every page: a drawn mouse pointer (a scripted browser shows none)
// and the caption, both kept across page loads in sessionStorage.
function overlay() {
  // The terminal page paints white before its own dark terminal draws.
  if (location.port === "7681") {
    const paint = () => {
      if (!document.documentElement) return false;
      document.documentElement.style.background = "#141414";
      return true;
    };
    if (!paint()) new MutationObserver((_, o) => paint() && o.disconnect()).observe(document, { childList: true });
  }
  const key = "__demo";
  const state = (): { x?: number; y?: number; cap?: string } => {
    try {
      return JSON.parse(sessionStorage.getItem(key) || "{}");
    } catch {
      return {};
    }
  };
  const save = (o: object) => {
    try {
      sessionStorage.setItem(key, JSON.stringify({ ...state(), ...o }));
    } catch {
      // nothing to keep
    }
  };
  let cx = 0;
  let cy = 0;
  const place = (x: number, y: number) => {
    cx = x;
    cy = y;
    const c = document.getElementById("demo-cursor");
    if (c) c.style.transform = `translate(${x - 5}px,${y - 3}px)`;
  };
  const setCaption = (html: string) => {
    const e = document.getElementById("demo-cap");
    if (e) e.innerHTML = html;
    save({ cap: html });
  };
  const build = () => {
    if (document.getElementById("demo-cursor")) return;
    const css = document.createElement("style");
    css.textContent = `
      #demo-cursor{position:fixed;left:0;top:0;width:28px;height:28px;z-index:2147483647;pointer-events:none;will-change:transform;filter:drop-shadow(0 2px 3px rgba(0,0,0,.55));view-transition-name:demo-cursor}
      #demo-cursor svg{display:block}
      .demo-ripple{position:fixed;width:44px;height:44px;margin:-22px 0 0 -22px;border-radius:50%;border:3px solid #f5a524;z-index:2147483646;pointer-events:none;animation:demo-rip .5s ease-out forwards}
      @keyframes demo-rip{from{transform:scale(.3);opacity:1}to{transform:scale(1.4);opacity:0}}
      #demo-cap{position:fixed;left:50%;top:66px;transform:translateX(-50%);z-index:2147483645;pointer-events:none;background:rgba(12,12,12,.92);color:#fff;border:1px solid #f5a524;border-radius:999px;padding:10px 22px;font:600 20px/1.2 var(--font-sans,sans-serif);box-shadow:0 6px 24px rgba(0,0,0,.5);white-space:nowrap;view-transition-name:demo-cap}
      #demo-cap:empty{opacity:0}
      #demo-cap b{color:#f5a524;margin-right:10px}
      ::view-transition-group(demo-cursor),::view-transition-group(demo-cap){animation-duration:0s}`;
    document.documentElement.appendChild(css);
    const c = document.createElement("div");
    c.id = "demo-cursor";
    c.innerHTML =
      '<svg width="28" height="28" viewBox="0 0 28 28"><path d="M5 3 L5 23 L10 18.5 L13.5 26 L17 24.5 L13.6 17.2 L20.5 17 Z" fill="#fff" stroke="#111" stroke-width="1.6" stroke-linejoin="round"/></svg>';
    document.documentElement.appendChild(c);
    const cap = document.createElement("div");
    cap.id = "demo-cap";
    document.documentElement.appendChild(cap);
    const s = state();
    place(s.x ?? innerWidth * 0.75, s.y ?? innerHeight / 2);
    setCaption(s.cap ?? "");
  };
  (window as unknown as Demo).__demo = {
    move(x, y, ms) {
      build();
      const x0 = cx;
      const y0 = cy;
      const t0 = performance.now();
      const ease = (t: number) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
      return new Promise((done) => {
        const step = (now: number) => {
          const t = Math.min(1, (now - t0) / ms);
          const e = ease(t);
          // A slight arc, like a hand.
          const arc = Math.sin(Math.PI * t) * Math.min(60, Math.hypot(x - x0, y - y0) * 0.08);
          place(x0 + (x - x0) * e, y0 + (y - y0) * e - arc);
          save({ x: cx, y: cy });
          if (t < 1) requestAnimationFrame(step);
          else done();
        };
        requestAnimationFrame(step);
      });
    },
    ripple() {
      const r = document.createElement("div");
      r.className = "demo-ripple";
      r.style.left = cx + "px";
      r.style.top = cy + "px";
      document.documentElement.appendChild(r);
      setTimeout(() => r.remove(), 600);
    },
    caption: setCaption,
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", build);
  else build();
}

// Foreman from bin/foreman on a fresh data folder, with the factorio.com
// account from the environment (make demo passes it) and the Docker network
// make demo made for the run.
async function startForeman() {
  rmSync(dataDir, { recursive: true, force: true });
  mkdirSync(dataDir, { recursive: true });
  let log = "";
  const proc = spawn(join(repo, "bin", "foreman"), ["serve"], {
    env: {
      ...process.env,
      FOREMAN_DATA_DIR: dataDir,
      FOREMAN_HOST_DATA_DIR: dataDir,
      FOREMAN_GAME_UID: String(process.getuid?.() ?? 0),
      FOREMAN_GAME_GID: String(process.getgid?.() ?? 0),
      FOREMAN_GAME_NETWORK: process.env.FOREMAN_DEMO_NETWORK ?? "",
      FOREMAN_LISTEN: "127.0.0.1:0",
      // Shown on the Server page as the join address, instead of this host's.
      FOREMAN_PUBLIC_ADDRESS: "play.example.com",
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  proc.stdout.on("data", (d) => (log += d));
  proc.stderr.on("data", (d) => (log += d));
  const port = await listeningPort(proc).catch((e: Error) => {
    proc.kill("SIGTERM");
    throw new Error(`${e.message}:\n${log}`);
  });
  return { url: `http://127.0.0.1:${port}`, log: () => log, stop: () => proc.kill("SIGTERM") };
}

async function newContext(browser: Browser, url: string): Promise<BrowserContext> {
  return browser.newContext({ baseURL: url, viewport, deviceScaleFactor: scale, colorScheme: "dark" });
}

// Makes the admin, then each seed world through Generate, then starts the
// worlds marked to run, one after another.
async function seedWorlds(browser: Browser, url: string, password: string) {
  const ctx = await newContext(browser, url);
  const p = await ctx.newPage();
  p.setDefaultTimeout(90_000);
  await p.goto("/setup");
  await p.getByLabel("Username").fill("admin");
  await p.getByLabel("Password", { exact: true }).fill(password);
  await p.getByLabel("Confirm password").fill(password);
  await p.getByRole("button", { name: "Create admin account" }).click();
  await p.waitForURL("/");
  const ids: string[] = [];
  for (const w of seed) {
    await p.goto("/generate");
    await p.getByLabel("World name").fill(w.name);
    // The version list comes from Docker Hub; its first answer after a start can be slow.
    const select = p.getByLabel("Game version");
    await p.waitForFunction(() => document.querySelectorAll("#generate-version-select option").length > 2, null, { timeout: 60_000 });
    await select.selectOption(w.version);
    const spaceAge = p.getByLabel("Space Age is on");
    if ((await spaceAge.count()) && (await spaceAge.isChecked()) !== w.spaceAge) await spaceAge.click();
    await p.getByRole("button", { name: "Next: Mods" }).click();
    await p.getByRole("link", { name: "Skip to map settings" }).click();
    await p.locator("#generate-form").waitFor();
    await p.getByRole("button", { name: "Finish" }).click();
    await p.waitForURL(/setup=done/);
    ids.push(new URL(p.url()).pathname.split("/")[2]);
  }
  for (const [i, w] of seed.entries()) {
    if (!w.run) continue;
    await p.goto(`/worlds/${ids[i]}`);
    const sw = p.getByRole("link", { name: "Switch to this world" });
    if (await sw.count()) {
      await sw.click();
      await p.locator("section.confirm").getByRole("button", { name: `Switch to ${w.name}` }).click();
    } else {
      await p.goto("/");
      await p.getByRole("button", { name: "Start server" }).click();
    }
    await running(p);
    // Long enough for a save and a minute of play time.
    await p.waitForTimeout(20_000);
  }
  await ctx.close();
}

// Writes the cards as 1920 x 1080 pictures in Foreman's own fonts and logo.
async function renderCards(browser: Browser) {
  const data = (path: string, type: string) => `data:${type};base64,` + readFileSync(join(repo, path)).toString("base64");
  const vendor = "internal/web/static/vendor/";
  const page = await browser.newPage({ viewport: { width: 1920, height: 1080 } });
  for (const [name, c] of Object.entries(cards) as [string, Card][]) {
    await page.setContent(`<!doctype html><html><head><style>
      @font-face{font-family:Sans;font-weight:100 700;src:url(${data(vendor + "ibm-plex-sans-latin-wght-normal.woff2", "font/woff2")})}
      @font-face{font-family:Mono;src:url(${data(vendor + "ibm-plex-mono-latin-400-normal.woff2", "font/woff2")})}
      html,body{margin:0;height:100%;color:#f3f0ea;font-family:Sans,sans-serif}
      body{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:44px;border-top:6px solid #f5a524;box-sizing:border-box;background:radial-gradient(ellipse at 50% 42%,#2a2219 0%,#141414 62%)}
      img{width:760px} h1{margin:0;font-size:52px;font-weight:600;text-align:center;max-width:1500px;line-height:1.25}
      p{margin:0;font-size:34px;color:#c9c2b6;text-align:center} code{font-family:Mono,monospace;color:#f5a524;font-size:38px}
      </style></head><body><img src="${data("docs/brand/foreman-wordmark.webp", "image/webp")}"><h1>${c.title}</h1>${c.lines.map((l) => `<p>${l}</p>`).join("")}${c.code ? `<code>${c.code}</code>` : ""}</body></html>`);
    await page.waitForTimeout(500);
    await page.screenshot({ path: join(out, `card-${name}.png`) });
  }
  await page.close();
}

// Writes the frame list for ffmpeg's concat reader: each frame shown until
// the next one, with the time inside each fast-forward span divided by speedUp.
function writeConcat(frames: { t: number; file: string }[], marks: { name: string; t: number }[]) {
  const start = marks.find((m) => m.name === "start")!.t;
  const end = marks.find((m) => m.name === "end")!.t;
  const spans: [number, number][] = [];
  marks.forEach((m, i) => {
    if (m.name === "fast-start") spans.push([m.t, marks[i + 1].t]);
  });
  const warp = (t: number) => spans.reduce((acc, [a, b]) => (t > a ? acc - (Math.min(t, b) - a) * (1 - 1 / speedUp) : acc), t - start);
  const kept = frames.filter((f) => f.t >= start - 0.05 && f.t <= end);
  const lines: string[] = [];
  kept.forEach((f, i) => {
    const next = i + 1 < kept.length ? warp(kept[i + 1].t) : warp(end);
    lines.push(`file '${f.file}'`, `duration ${Math.max(next - warp(f.t), 0.001).toFixed(4)}`);
  });
  lines.push(`file '${kept[kept.length - 1].file}'`);
  writeFileSync(join(out, "concat.txt"), lines.join("\n") + "\n");
}

test("the demo video", async ({ browser }) => {
  test.setTimeout(20 * 60_000);
  for (const dir of ["shots", "frames"]) {
    rmSync(join(out, dir), { recursive: true, force: true });
    mkdirSync(join(out, dir), { recursive: true });
  }
  const foreman = await startForeman();
  try {
    const password = Math.random().toString(36).slice(2) + Math.random().toString(36).slice(2);
    await seedWorlds(browser, foreman.url, password);
    if (record) await renderCards(browser);

    const ctx = await newContext(browser, foreman.url);
    const signIn = await ctx.newPage();
    await signIn.goto("/");
    await signIn.getByLabel("Username").fill("admin");
    await signIn.getByLabel("Password", { exact: true }).fill(password);
    await signIn.getByRole("button", { name: /Sign in/ }).click();
    await signIn.waitForURL((u) => !/signin|login/.test(u.pathname));
    await signIn.close();
    await ctx.addInitScript(overlay);
    const page = await ctx.newPage();
    page.setDefaultTimeout(90_000);
    const d = new Director(page);

    const frames: { t: number; data: string }[] = [];
    let cdp: CDPSession | undefined;
    if (record) {
      cdp = await ctx.newCDPSession(page);
      cdp.on("Page.screencastFrame", (f) => {
        frames.push({ t: f.metadata.timestamp!, data: f.data });
        cdp!.send("Page.screencastFrameAck", { sessionId: f.sessionId }).catch(() => {});
      });
    }
    await page.goto("/worlds");
    await d.settled(800);
    if (cdp) await cdp.send("Page.startScreencast", { format: "jpeg", quality: 92, maxWidth: 1920, maxHeight: 1080, everyNthFrame: 1 });
    d.mark("start");
    await page.evaluate(() => (window as unknown as Demo).__demo.move(1100, 420, 10));
    await d.wait(1500);
    for (const [i, scene] of storyboard.entries()) {
      await test.step(`${i + 1}. ${scene.caption}`, async () => {
        d.scene = i + 1;
        await d.caption(i + 1, scene.caption);
        await scene.run(d);
        await d.shot(scene.caption.toLowerCase().replace(/[^a-z0-9]+/g, "-"));
      });
    }
    await d.caption(0, "");
    await d.wait(600);
    d.mark("end");

    if (cdp) {
      await cdp.send("Page.stopScreencast");
      const files = frames.map((f, i) => {
        const file = join(out, "frames", `f${String(i).padStart(5, "0")}.jpg`);
        writeFileSync(file, Buffer.from(f.data, "base64"));
        return { t: f.t, file };
      });
      writeConcat(files, d.marks);
    }
    await ctx.close();
  } catch (e) {
    console.log(foreman.log().split("\n").slice(-40).join("\n"));
    throw e;
  } finally {
    for (const stop of cleanups) stop();
    foreman.stop();
  }
});
