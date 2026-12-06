import { test, expect, checkPage, createAdmin, seedWorld, image21, stateBadge, live } from "./foreman.js";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createServer as createHttp, type Server } from "node:http";
import { createServer as createHttps } from "node:https";
import { connect, type AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";

// SPEC 10.2 and 10.7 with the release sources answering: the world page's
// notice of a newer release, "No image yet" for a release Docker Hub has no
// image of, and the update page's version picker filled from Docker Hub.
// Foreman's releases client is unchanged: it reaches the fake below through
// HTTPS_PROXY and trusts the fake's certificate through SSL_CERT_FILE.

// A fake Docker Hub tag list and factorio.com release list behind an HTTPS proxy. CONNECT to
// hub.docker.com:443 or factorio.com:443 opens a tunnel into a local TLS server whose certificate, made here
// with openssl, names both hosts. Every other host is refused, so nothing leaves the machine.
interface ReleaseFake {
  proxy: string;
  caFile: string;
  // The headless versions factorio.com names as current.
  latest: { stable: string; experimental: string };
  // The tags Docker Hub lists, newest first.
  tags: string[];
  // The host of every request the fake answered, in order.
  hosts: string[];
  stop: () => Promise<void>;
}

const allowed = new Set(["hub.docker.com:443", "factorio.com:443"]);

const listen = (s: Server) => new Promise<number>((r) => s.listen(0, "127.0.0.1", () => r((s.address() as AddressInfo).port)));

async function startReleaseFake(latest: { stable: string; experimental: string }, tags: string[]): Promise<ReleaseFake> {
  const dir = mkdtempSync(join(tmpdir(), "releasefake-e2e-"));
  const key = join(dir, "key.pem");
  const cert = join(dir, "cert.pem");
  execFileSync("openssl", [
    "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "1",
    "-subj", "/CN=foreman-e2e-releases", "-addext", "subjectAltName=DNS:hub.docker.com,DNS:factorio.com",
    "-addext", "basicConstraints=critical,CA:TRUE", "-keyout", key, "-out", cert,
  ], { stdio: "ignore" });

  const fake: ReleaseFake = { proxy: "", caFile: cert, latest, tags, hosts: [], stop: async () => {} };
  const tls = createHttps({ key: readFileSync(key), cert: readFileSync(cert) }, (req, res) => {
    const url = new URL(req.url ?? "/", `https://${req.headers.host}`);
    fake.hosts.push(url.host);
    res.setHeader("Content-Type", "application/json");
    if (url.host === "factorio.com" && url.pathname === "/api/latest-releases") {
      res.end(JSON.stringify({ stable: { headless: fake.latest.stable }, experimental: { headless: fake.latest.experimental } }));
      return;
    }
    if (url.host === "hub.docker.com" && url.pathname === "/v2/repositories/factoriotools/factorio/tags") {
      const prefix = url.searchParams.get("name") ?? "";
      const results = fake.tags.filter((t) => t.startsWith(prefix)).map((name) => ({ name }));
      res.end(JSON.stringify({ count: results.length, next: null, results }));
      return;
    }
    res.statusCode = 404;
    res.end("{}");
  });
  const tlsPort = await listen(tls);

  const proxy = createHttp((_, res) => {
    res.statusCode = 403;
    res.end();
  });
  const tunnels = new Set<import("node:stream").Duplex>();
  proxy.on("connect", (req, socket) => {
    tunnels.add(socket);
    socket.on("close", () => tunnels.delete(socket));
    if (!allowed.has(req.url ?? "")) {
      socket.end("HTTP/1.1 403 Forbidden\r\n\r\n");
      return;
    }
    const upstream = connect(tlsPort, "127.0.0.1", () => {
      socket.write("HTTP/1.1 200 Connection Established\r\n\r\n");
      upstream.pipe(socket);
      socket.pipe(upstream);
    });
    upstream.on("error", () => socket.destroy());
    socket.on("error", () => upstream.destroy());
  });
  const proxyPort = await listen(proxy);
  fake.proxy = `http://127.0.0.1:${proxyPort}`;
  fake.stop = async () => {
    for (const s of tunnels) s.destroy();
    proxy.closeAllConnections();
    tls.closeAllConnections();
    await Promise.all([new Promise((r) => proxy.close(r)), new Promise((r) => tls.close(r))]);
    rmSync(dir, { recursive: true, force: true });
  };
  return fake;
}

let fake: ReleaseFake;
test.use({
  fakeGameOn: true,
  foremanEnv: async ({}, use) => {
    fake = await startReleaseFake({ stable: "", experimental: "" }, []);
    await use({ HTTPS_PROXY: fake.proxy, SSL_CERT_FILE: fake.caFile });
    await fake.stop();
  },
});

const notice = (page: import("@playwright/test").Page) => page.locator("#release-notice");

async function setUp(page: import("@playwright/test").Page, f: import("./foreman.js").Foreman, g: import("./foreman.js").FakeGame) {
  await createAdmin(page);
  seedWorld(f);
  await g.call("/image", { ref: image21, on: true });
  await page.goto("/");
  await expect(stateBadge(page)).toHaveText("Stopped", live);
}

test("a newer release with an image is offered, and the update page's picker is filled and chosen", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  fake.latest = { stable: "2.1.25", experimental: "2.1.26" };
  fake.tags = ["2.1.26", "2.1.25", "2.1.24", "2.1.23", "2.0.77", "1.1.110"];
  await setUp(page, foreman, fakeGame!);
  // Nothing is asked at startup or by other pages, only by a page that shows the notice.
  expect(fake.hosts).toEqual([]);

  await page.goto("/worlds/base");
  await expect(notice(page)).toContainText("A newer Factorio release is out: stable 2.1.25, experimental 2.1.26. This world uses 2.1.24.", live);
  await expect(notice(page).getByRole("link", { name: /Read what changed on the Factorio wiki/ })).toHaveAttribute(
    "href",
    "https://wiki.factorio.com/Version_history/2.1.0",
  );
  await expect(page.locator("#release-no-image")).toHaveCount(0);
  expect(fake.hosts).toContain("factorio.com");
  expect(fake.hosts).toContain("hub.docker.com");
  await checkPage(page);

  await notice(page).getByRole("link", { name: "Update" }).click();
  await expect(page).toHaveURL("/worlds/base/update?game_version=2.1.25");
  const select = page.locator("#update-version-select");
  // Only releases newer than the world's are offered (10.3), each named as Docker Hub lists it.
  await expect(select.locator("option:not([disabled])")).toHaveCount(3);
  const values = await select.locator("option").evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value));
  expect(values).toEqual(["", "2.1.26", "2.1.25"]);
  await expect(select.locator("[data-unreachable]")).toHaveCount(0);
  // The target is chosen in the list as well as in the typed box.
  await expect(select).toHaveValue("2.1.25");
  await expect(page.getByLabel("Or type a version")).toHaveValue("2.1.25");
  await checkPage(page);
});

test("a newer release with no image yet says so and offers no Update", { tag: "@looks" }, async ({ page, foreman, fakeGame }) => {
  fake.latest = { stable: "2.1.26", experimental: "" };
  fake.tags = ["2.1.25", "2.1.24", "2.0.77"];
  await setUp(page, foreman, fakeGame!);

  await page.goto("/worlds/base");
  await expect(notice(page)).toContainText("A newer Factorio release is out: stable 2.1.26. This world uses 2.1.24.", live);
  await expect(page.locator("#release-no-image")).toHaveText(
    "No image yet. Docker Hub has no image for this release, so it cannot be used until one is published.",
  );
  await expect(notice(page).getByRole("link", { name: "Update" })).toHaveCount(0);
  await expect(notice(page).getByRole("link", { name: /Read what changed/ })).toHaveAttribute("href", "https://wiki.factorio.com/Version_history/2.1.0");
  await checkPage(page);

  // The release with no image cannot be chosen: the picker offers only what Docker Hub has.
  await page.goto("/worlds/base/update");
  const select = page.locator("#update-version-select");
  await expect(select.locator("option:not([disabled])")).toHaveCount(2);
  await expect(select.locator('option[value="2.1.26"]')).toHaveCount(0);
  await expect(select.locator('option[value="2.1.25"]')).toHaveCount(1);
});

test("a world on the newest release says so", async ({ page, foreman, fakeGame }) => {
  fake.latest = { stable: "2.1.24", experimental: "2.1.24" };
  fake.tags = ["2.1.24", "2.0.77"];
  await setUp(page, foreman, fakeGame!);
  await page.goto("/worlds/base");
  await expect(notice(page)).toContainText("This world is on the newest Factorio release Foreman knows of.", live);
  await expect(notice(page).getByRole("link")).toHaveCount(0);
});
