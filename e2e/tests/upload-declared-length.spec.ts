import { test, expect, createAdmin, seedWorld, type Foreman } from "./foreman.js";
import { request } from "node:http";
import { readdirSync } from "node:fs";
import { join } from "node:path";

// SPEC 6.11, 14.6: an upload whose declared Content-Length is over the limit
// (a save's default 1 GB, plus the form's framing) is refused before its body
// is read, with words that name the limit, and nothing is written. The test
// declares a body far larger than it ever sends: the answer can only come
// back if Foreman refused on the declared length alone.

const oneGiB = 1024 ** 3;
const framing = 64 * 1024;

interface Answer {
  status: number;
  text: string;
}

// Posts a multipart body that declares `declared` bytes but sends only its first part, then waits for
// Foreman's answer without ever finishing the body.
async function postDeclaring(page: import("@playwright/test").Page, f: Foreman, path: string, declared: number): Promise<Answer> {
  const cookie = (await page.context().cookies()).map((c) => `${c.name}=${c.value}`).join("; ");
  const boundary = "----e2e-declared-length";
  const head = `--${boundary}\r\nContent-Disposition: form-data; name="save"; filename="huge.zip"\r\nContent-Type: application/zip\r\n\r\nPK`;
  return new Promise((resolve, reject) => {
    const req = request(
      f.url + path,
      {
        method: "POST",
        headers: {
          "Content-Type": `multipart/form-data; boundary=${boundary}`,
          "Content-Length": String(declared),
          Cookie: cookie,
          Origin: f.url,
        },
      },
      (res) => {
        let text = "";
        res.setEncoding("utf8");
        res.on("data", (d) => (text += d));
        res.on("end", () => {
          req.destroy();
          resolve({ status: res.statusCode ?? 0, text });
        });
      },
    );
    req.on("error", reject);
    req.write(head);
  });
}

const saveFiles = (f: Foreman) => readdirSync(join(f.dataDir, "worlds", "base", "saves")).sort();
const worldFolders = (f: Foreman) => readdirSync(join(f.dataDir, "worlds")).sort();

for (const [what, path] of [
  ["a save upload", "/worlds/base/saves"],
  ["a world import", "/import/upload"],
] as const) {
  test(`${what} declaring more than the limit is refused before its body is read`, async ({ page, foreman }) => {
    await createAdmin(page);
    seedWorld(foreman);
    const saves = saveFiles(foreman);
    const worlds = worldFolders(foreman);

    const answer = await postDeclaring(page, foreman, path, oneGiB + framing + 1);
    expect(answer.status).toBeGreaterThanOrEqual(400);
    expect(answer.status).toBeLessThan(500);
    expect(answer.text).toContain("The file is larger than the limit of 1 GB.");
    expect(saveFiles(foreman)).toEqual(saves);
    expect(worldFolders(foreman)).toEqual(worlds);
  });
}
