// The demo's title cards: web pages with CSS animations, captured one frame
// at a time so the motion is smooth and the same on every run. Each card is
// written as <out>/card-<name>/0000.jpg and up, 60 frames a second; build.sh
// reads them as an image sequence.
import type { Page } from "@playwright/test";
import { mkdirSync, readFileSync, rmSync } from "node:fs";
import { join } from "node:path";

export type Intro = { title: string; line: string };
export type Outro = { title: string; features: string[]; cta: string; code: string };

export const intro: Intro = {
  title: "Self-hosted Factorio servers, run from the browser",
  line: "Modded Space Age on Saturday. Vanilla 1.1 on Sunday. Same server.",
};

export const outro: Outro = {
  title: "Spend your time on the factory, not the server.",
  features: [
    "Each world keeps its own mods, settings and version",
    "A snapshot before every risky change, undone in a click",
    "Mods from the portal, dependencies resolved for you",
    "Map previews with ore amounts and demolisher territories",
    "Favorites: new worlds from a setup you like",
    "Live console, chat, players, bans and whitelist",
    "Scheduled restarts and webhooks",
    "MCP and REST API for AI assistants and scripts",
    "Eight languages, and it works on a phone",
  ],
  cta: "Free and open source. Self-host it with Docker:",
  code: "github.com/toddawhittaker/foreman",
};

const fps = 60;

function page(repo: string, body: string, css: string) {
  const data = (path: string, type: string) => `data:${type};base64,` + readFileSync(join(repo, path)).toString("base64");
  const vendor = "internal/web/static/vendor/";
  return `<!doctype html><html><head><style>
    @font-face{font-family:Sans;font-weight:100 700;src:url(${data(vendor + "ibm-plex-sans-latin-wght-normal.woff2", "font/woff2")})}
    @font-face{font-family:Mono;src:url(${data(vendor + "ibm-plex-mono-latin-400-normal.woff2", "font/woff2")})}
    html,body{margin:0;height:100%;color:#f3f0ea;font-family:Sans,sans-serif;overflow:hidden}
    body{display:flex;flex-direction:column;align-items:center;justify-content:center;border-top:6px solid #f5a524;box-sizing:border-box;background:radial-gradient(ellipse at 50% 42%,#2a2219 0%,#141414 62%)}
    .logo{content:url(${data("docs/brand/foreman-wordmark.webp", "image/webp")})}
    *:not(.belt){animation-timing-function:cubic-bezier(.2,.8,.2,1)!important}
    @keyframes rise{from{opacity:0;transform:translateY(28px)}to{opacity:1;transform:none}}
    @keyframes fade{from{opacity:0}to{opacity:1}}
    @keyframes slide{from{opacity:0;transform:translateX(-90px)}to{opacity:1;transform:none}}
    @keyframes draw{from{transform:scaleX(0)}to{transform:scaleX(1)}}
    @keyframes belt{from{background-position:0 0}to{background-position:48px 0}}
    ${css}
    </style></head><body>${body}</body></html>`;
}

function introPage(repo: string, c: Intro) {
  return page(
    repo,
    `<img class="logo"><h1>${c.title}</h1><p>${c.line}</p>`,
    `body{gap:44px}
    .logo{width:760px;animation:fade .7s both}
    h1{margin:0;font-size:56px;font-weight:600;text-align:center;max-width:1500px;line-height:1.25;animation:rise .8s .35s both}
    p{margin:0;font-size:36px;color:#c9c2b6;animation:rise .8s .9s both}`,
  );
}

// The headline lands, a belt draws under it and keeps running, the features
// come off it one after another, then the address with an underline sweep.
function outroPage(repo: string, c: Outro) {
  const step = 0.22;
  const first = 1.2;
  const items = c.features.map((f, i) => `<li style="animation-delay:${(first + i * step).toFixed(2)}s">${f}</li>`).join("");
  const after = first + c.features.length * step + 0.3;
  return page(
    repo,
    `<img class="logo"><h1>${c.title}</h1><div class="belt"></div><ul>${items}</ul>
    <p class="cta" style="animation-delay:${after.toFixed(2)}s">${c.cta}</p>
    <p class="code" style="animation-delay:${(after + 0.3).toFixed(2)}s"><code>${c.code}</code><span class="sweep" style="animation-delay:${(after + 0.7).toFixed(2)}s"></span></p>`,
    `body{gap:0}
    .logo{width:420px;animation:fade .6s both;margin-bottom:34px}
    h1{margin:0;font-size:60px;font-weight:600;text-align:center;animation:rise .8s .15s both}
    .belt{width:1500px;height:10px;margin:30px 0 40px;transform-origin:left;border-radius:2px;
      background:repeating-linear-gradient(90deg,#f5a524 0 24px,#8a5c14 24px 48px);
      animation:draw .7s .6s both,belt .5s linear infinite}
    ul{list-style:none;margin:0;padding:0;display:grid;grid-template-columns:repeat(2,auto);gap:22px 90px;grid-auto-flow:column;grid-template-rows:repeat(5,auto)}
    li{font-size:28px;color:#e6e0d6;padding-left:34px;position:relative;line-height:1.3;animation:slide .55s both}
    li::before{content:"";position:absolute;left:0;top:.42em;width:14px;height:14px;background:#f5a524;border-radius:2px}
    .cta{margin:52px 0 14px;font-size:32px;color:#c9c2b6;animation:rise .7s both}
    .code{margin:0;position:relative;animation:rise .7s both}
    code{font-family:Mono,monospace;color:#f5a524;font-size:44px}
    .sweep{position:absolute;left:0;right:0;bottom:-10px;height:4px;background:#f5a524;transform-origin:left;animation:draw .6s both}`,
  );
}

// Plays the page's animations frame by frame and saves each one.
async function capture(p: Page, html: string, seconds: number, dir: string) {
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true });
  await p.setContent(html);
  await p.evaluate(() => document.fonts.ready);
  await p.evaluate(() => document.getAnimations().forEach((a) => a.pause()));
  for (let i = 0; i < Math.round(seconds * fps); i++) {
    await p.evaluate((ms) => document.getAnimations().forEach((a) => (a.currentTime = ms)), (i * 1000) / fps);
    await p.screenshot({ path: join(dir, `${String(i).padStart(4, "0")}.jpg`), quality: 92 });
  }
}

// Writes both cards. The page must be 1920 x 1080.
export async function renderCards(p: Page, repo: string, out: string) {
  await capture(p, introPage(repo, intro), 3.5, join(out, "card-intro"));
  await capture(p, outroPage(repo, outro), 8, join(out, "card-outro"));
}
