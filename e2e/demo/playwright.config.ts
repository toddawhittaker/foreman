import { defineConfig, devices } from "@playwright/test";

// The product demo video (make demo, make demo-check). It is not part of
// `make e2e`: it needs the host's Docker socket, the pinned game images, a
// factorio.com account and the real mod portal.
export default defineConfig({
  testDir: ".",
  forbidOnly: true,
  retries: 0,
  reporter: "list",
  projects: [{ name: "demo", use: { ...devices["Desktop Chrome"] } }],
});
