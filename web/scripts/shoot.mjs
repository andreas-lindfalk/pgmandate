// Takes a screenshot of every page of the web UI at three widths, for a
// person to review: a phone (390), a small laptop (1024) and a desktop
// (1440). It signs in with dev login and only reads; nothing is decided.
// The pictures are for review and are not checked in.
//
//   make demo-large && make run            # or any server with dev login
//   MANDATE_PUBLIC_URL=http://127.0.0.1:8585 MANDATE_SHOOT_EMAIL=maya@harbor.example \
//     node web/scripts/shoot.mjs /tmp/shots
//
// It needs Playwright's Chromium (pnpm exec playwright install chromium).
// MANDATE_SHOOT_PROPOSAL names a proposal to open, beside the first that
// waits.
import { chromium } from "playwright";
import { mkdirSync } from "node:fs";
import { join, resolve } from "node:path";

const base = process.env.MANDATE_PUBLIC_URL ?? "http://127.0.0.1:8585";
const email = process.env.MANDATE_SHOOT_EMAIL ?? "maya@harbor.example";
const out = resolve(process.argv[2] ?? "shots");
const widths = [390, 1024, 1440];
mkdirSync(out, { recursive: true });

const pages = [
  ["overview", "/overview"],
  ["inbox", "/inbox"],
  ["history", "/inbox?view=history"],
  ["mandates", "/mandates"],
  ["agents", "/agents"],
  ["actions", "/actions"],
  ["people", "/people"],
  ["evidence", "/evidence"],
];

const browser = await chromium.launch();
try {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  await page.goto(`${base}/login`);
  await page.fill("#email", email);
  await page.click("button[type=submit]");
  await page.waitForURL((url) => !url.pathname.startsWith("/login"), { timeout: 15_000 });

  // The first proposal that waits, opened as a reviewer would.
  await page.goto(`${base}/inbox`);
  await page.waitForLoadState("networkidle");
  const row = page.locator("#inbox-panel ul li button").first();
  if (await row.count()) {
    await row.click();
    await page.waitForURL((url) => url.pathname.startsWith("/inbox/"));
    pages.push(["proposal", new URL(page.url()).pathname]);
  }
  if (process.env.MANDATE_SHOOT_PROPOSAL) pages.push(["proposal-named", `/inbox/${process.env.MANDATE_SHOOT_PROPOSAL}?view=history`]);

  for (const width of widths) {
    await page.setViewportSize({ width, height: width < 600 ? 844 : 900 });
    for (const [name, path] of pages) {
      await page.goto(`${base}${path}`);
      await page.waitForLoadState("networkidle");
      // Whether the page scrolls sideways, which no page may at any width.
      const sideways = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
      const file = join(out, `${name}-${width}.png`);
      await page.screenshot({ path: file, fullPage: true });
      console.log(`${sideways ? "SIDEWAYS " : ""}${file}`);
    }
  }
} finally {
  await browser.close();
}
