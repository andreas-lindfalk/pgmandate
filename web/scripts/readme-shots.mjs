// Takes the three pictures the README shows under "What it looks like":
// the inbox with what waits and why, a waiting refund opened, with what the
// system confirmed beside what the agent claims, and the mandates. They are
// of a tenant that has walked docs/quickstart.md to its end, so a reader who
// walks it sees the same screens. It only reads; nothing is decided.
//
//   # walk docs/quickstart.md, then, for a single-use link:
//   pgm sign-in-link -tenant <tenant> -email <your email>
//   MANDATE_SHOOT_LINK=<the link> node web/scripts/readme-shots.mjs
//
// The pictures go to docs/img/ (or the folder given as the argument), and
// are checked in. With dev login, MANDATE_SHOOT_EMAIL signs in instead of a
// link, and MANDATE_PUBLIC_URL says where the server is. It needs
// Playwright's Chromium (pnpm exec playwright install chromium).
import { chromium } from "playwright";
import { mkdirSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const link = process.env.MANDATE_SHOOT_LINK;
if (!link && !process.env.MANDATE_SHOOT_EMAIL) {
  console.error("Set MANDATE_SHOOT_LINK to a sign-in link (pgmandate sign-in-link), or MANDATE_SHOOT_EMAIL on a server with dev login.");
  process.exit(2);
}
const base = link ? new URL(link).origin : (process.env.MANDATE_PUBLIC_URL ?? "http://localhost:8585");
const out = resolve(process.argv[2] ?? join(dirname(fileURLToPath(import.meta.url)), "..", "..", "docs", "img"));
// The refund the second picture opens: the one whose claim the record
// disagrees with (docs/quickstart.md, step 6).
const opened = process.env.MANDATE_SHOOT_TITLE ?? "ORD-1003";
mkdirSync(out, { recursive: true });

const browser = await chromium.launch();
try {
  // Twice the pixels of a 1200 wide window: sharp at the README's width. In
  // UTC, as the setup file's dates are: a mandate granted late in the day
  // ends on its last day at that hour in UTC, which is the next day east of it.
  const context = await browser.newContext({ viewport: { width: 1200, height: 800 }, deviceScaleFactor: 2, colorScheme: "light", timezoneId: "UTC" });
  const page = await context.newPage();
  if (link) {
    await page.goto(link);
  } else {
    await page.goto(`${base}/login`);
    await page.fill("#email", process.env.MANDATE_SHOOT_EMAIL);
    await page.click("button[type=submit]");
  }
  await page.waitForURL((url) => !url.pathname.startsWith("/login") && !url.pathname.startsWith("/sign-in"), { timeout: 15_000 });

  // shoot NAME UNTIL: the window, cut just below the last thing the picture
  // is about, so that it holds no empty page.
  const shoot = async (name, until, margin = 40) => {
    await page.waitForLoadState("networkidle");
    await until.waitFor();
    const box = await until.boundingBox();
    await page.setViewportSize({ width: 1200, height: Math.ceil(box.y + box.height) + margin });
    const file = join(out, `${name}.png`);
    await page.screenshot({ path: file });
    await page.setViewportSize({ width: 1200, height: 800 });
    console.log(file);
  };

  await page.goto(`${base}/inbox`);
  await shoot("readme-1-waiting", page.locator("#inbox-panel ul").first());
  await page.locator("#inbox-panel ul li button", { hasText: opened }).first().click();
  await page.waitForURL((url) => url.pathname.startsWith("/inbox/"));
  // The card a person decides in, whole: its heading's parent.
  await shoot("readme-2-decide", page.locator("h3", { hasText: "What you decide" }).locator("xpath=.."), 14);
  await page.goto(`${base}/mandates`);
  await shoot("readme-3-mandate", page.getByText("What it allowed").last());
} finally {
  await browser.close();
}
