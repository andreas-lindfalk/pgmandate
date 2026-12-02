import { defineConfig, devices } from "@playwright/test";

// Browser tests of the lists and the decision panel (docs/design-ui-overhaul.md),
// against a running server with dev login and the large demo tenant:
//
//   make demo-large && make run      # then, in another terminal:
//   make test-e2e
//
// MANDATE_PUBLIC_URL names the server; CI starts one of its own.
export default defineConfig({
  testDir: "./e2e",
  timeout: 30_000,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL: process.env.MANDATE_PUBLIC_URL ?? "http://127.0.0.1:8585",
    trace: "retain-on-failure",
  },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"], viewport: { width: 1440, height: 900 } } },
    { name: "phone", use: { ...devices["Desktop Chrome"], viewport: { width: 390, height: 844 }, isMobile: false } },
  ],
});
