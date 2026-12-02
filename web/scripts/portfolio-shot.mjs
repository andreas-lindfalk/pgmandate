// Takes the picture in examples/portfolio/README.md: the example's page
// once its day is over, at the moment Maya decides. It only reads.
//
//   docker compose -f examples/portfolio/compose.yaml up --build     # or the example run by hand
//   node web/scripts/portfolio-shot.mjs [http://localhost:8600] [examples/portfolio/img/day.png]
//
// It needs Playwright's Chromium (pnpm exec playwright install chromium).
import { chromium } from "playwright";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const base = (process.argv[2] ?? "http://localhost:8600").replace(/\/+$/, "");
const out = resolve(process.argv[3] ?? join(dirname(fileURLToPath(import.meta.url)), "..", "..", "examples", "portfolio", "img", "day.png"));
// The moment the picture shows: its title, as the scenario has it.
const moment = process.env.PORTFOLIO_SHOT_MOMENT ?? "Maya decides";

// The day must be over, so that the picture is of all of it.
for (let waited = 0; ; waited += 2) {
  const state = await fetch(`${base}/api/state`).then((r) => r.json()).catch(() => null);
  if (state?.run?.state === "done") break;
  if (state?.run?.state === "failed") throw new Error(`the day failed: ${state.run.error}`);
  if (waited > 600) throw new Error("the day did not end in ten minutes");
  await new Promise((done) => setTimeout(done, 2000));
}

const browser = await chromium.launch();
try {
  const context = await browser.newContext({ viewport: { width: 1440, height: 960 }, deviceScaleFactor: 1.5, colorScheme: "light", reducedMotion: "reduce" });
  const page = await context.newPage();
  await page.goto(base);
  const heading = page.getByRole("heading", { name: moment }).first();
  await heading.waitFor();
  // The moment's heading near the top, below the page's own header.
  await heading.evaluate((element) => window.scrollTo(0, element.getBoundingClientRect().top + window.scrollY - 140));
  await page.waitForTimeout(400);
  await page.screenshot({ path: out });
  console.log(out);
} finally {
  await browser.close();
}
