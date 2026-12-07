import { expect, test } from "@playwright/test";
import { signIn } from "./session";

test.beforeEach(async ({ page }) => {
  await signIn(page);
});

// A long list never just stops: it says how much it shows and gives the
// next page, which goes on from where the last ended, with nothing twice.
test("Evidence pages through the log newest first, without repeating an event", async ({ page }) => {
  await page.goto("/evidence");
  const numbers = page.locator("main ul > li > div > span:first-child");
  await expect(numbers.first()).toBeVisible();
  const first = (await numbers.allInnerTexts()).map(Number);
  expect(first.length).toBeGreaterThan(10);
  await page.getByRole("button", { name: "Show more" }).click();
  await expect.poll(async () => (await numbers.allInnerTexts()).length).toBeGreaterThan(first.length);
  const all = (await numbers.allInnerTexts()).map(Number);
  for (let i = 1; i < all.length; i++) expect(all[i]).toBeLessThan(all[i - 1]);
  expect(new Set(all).size).toBe(all.length);
});

// The filters are in the address: a reload, or a link, opens the list as it was.
test("Evidence keeps its filters in the address", async ({ page }) => {
  await page.goto("/evidence?what=people");
  await expect(page.locator("#events-what")).toContainText("Decided by a person");
  const what = page.locator("main ul > li [title^='proposal.']");
  await expect(what.first()).toBeVisible();
  for (const type of await what.evaluateAll((els) => els.map((e) => e.getAttribute("title")))) {
    expect(["proposal.approved", "proposal.rejected", "proposal.dismissed", "proposal.verdict", "proposal.rapid_approvals"]).toContain(type);
  }
  await page.reload();
  await expect(page.locator("#events-what")).toContainText("Decided by a person");
});

// The filter by subject holds an id, picked by name: two agents share the
// name triage-bot in the demo, and each is told apart.
test("Evidence finds an agent by name and tells namesakes apart", async ({ page }) => {
  await page.goto("/evidence");
  await page.locator("#events-subject").fill("triage");
  // The agents, mandates and people the picker offers have all loaded.
  await page.waitForLoadState("networkidle");
  const matches = page.locator("#events-subject-matches button");
  // The mandates whose policy reference says triage match too; the agents
  // are two, each told apart.
  const agents = matches.filter({ hasText: /^agent/ });
  await expect(agents).toHaveCount(2);
  const labels = await agents.allInnerTexts();
  expect(new Set(labels).size).toBe(2);
  for (const label of labels) expect(label).toMatch(/triage-bot \([0-9a-f]{8}/);
  await page.locator("#events-subject").press("ArrowDown");
  await expect(matches.first()).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/subject=[0-9a-f-]{36}/);
});

test("History pages and searches, and its filters are in the address", async ({ page }) => {
  await page.goto("/inbox?view=history");
  const rows = page.locator("#inbox-panel ul > li");
  await expect(rows.first()).toBeVisible();
  const before = await rows.count();
  await page.getByRole("button", { name: "Show more" }).click();
  await expect.poll(() => rows.count()).toBeGreaterThan(before);

  // Searched in any case, in the title and the payload.
  await page.locator("#inbox-search").fill("refund eur");
  await expect(page).toHaveURL(/q=refund(\+|%20)eur/);
  await expect(rows.first()).toContainText("Refund EUR");
  await page.reload();
  await expect(page.locator("#inbox-search")).toHaveValue("refund eur");
});

test("The queue is worked oldest first, and pages too", async ({ page }) => {
  await page.goto("/inbox");
  await expect(page.locator("#inbox-panel")).toContainText("oldest first");
  await expect(page.getByRole("button", { name: "Show more" })).toBeVisible();
});

// No page scrolls sideways, at any width.
for (const path of ["/overview", "/inbox", "/inbox?view=history", "/mandates", "/agents", "/actions", "/people", "/evidence"]) {
  test(`${path} does not scroll sideways`, async ({ page }) => {
    await page.goto(path);
    await page.waitForLoadState("networkidle");
    const sideways = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
    expect(sideways).toBe(false);
  });
}

// Switching the view is an entry of its own: Back returns to Needs you.
test("Back undoes a change of view", async ({ page }) => {
  await page.goto("/inbox");
  await page.getByRole("tab", { name: "History" }).click();
  await expect(page).toHaveURL(/view=history/);
  await page.goBack();
  await expect(page).toHaveURL(/\/inbox$/);
  await expect(page.getByRole("tab", { name: /Needs you/ })).toHaveAttribute("aria-selected", "true");
});

// Typing a search keeps the open proposal open, and adds no entry per pause.
test("A search typed in History keeps the open proposal open", async ({ page }) => {
  test.skip(page.viewportSize()!.width < 1280, "below 1280 pixels the list and a proposal are not shown together");
  await page.goto("/inbox?view=history");
  await page.locator("#inbox-panel ul > li button").first().click();
  await expect(page).toHaveURL(/\/inbox\/[0-9a-f-]{36}/);
  const opened = new URL(page.url()).pathname;
  await page.locator("#inbox-search").fill("refund");
  await expect(page).toHaveURL(/q=refund/);
  expect(new URL(page.url()).pathname).toBe(opened);
  await expect(page.getByText("What you decide").or(page.locator("h2"))).toBeVisible();
});

test("Escape closes the subject picker", async ({ page }) => {
  await page.goto("/evidence");
  await page.locator("#events-subject").fill("triage");
  // The agents, mandates and people the picker offers have all loaded.
  await page.waitForLoadState("networkidle");
  const matches = page.locator("#events-subject-matches");
  await expect(matches).toBeVisible();
  await page.locator("#events-subject").press("ArrowDown");
  await page.keyboard.press("Escape");
  await expect(matches).toBeHidden();
  await expect(page.locator("#events-subject")).toBeFocused();
});

// A range that ends before it starts is said, not sent: the list does not
// give way to an error.
test("Evidence says when a range ends before it starts", async ({ page }) => {
  await page.goto("/evidence?from=2026-12-05&to=2026-12-01");
  await expect(page.getByRole("alert")).toContainText("From must be on or before To");
  await expect(page.getByText("Could not load this")).toHaveCount(0);
});

// A link to one mandate marks it.
test("A link to a mandate marks it", async ({ page }) => {
  await page.goto("/mandates");
  const first = page.locator("li[id^='mandate-']").first();
  const id = (await first.getAttribute("id"))!;
  await page.goto(`/mandates#${id}`);
  await expect(page.locator(`#${id}`)).toHaveAttribute("aria-current", "true");
});

// Beside a long list, a proposal picked far down still shows: the detail
// stays in view with a scroll of its own.
test("A proposal picked far down the list is in view", async ({ page }) => {
  test.skip(page.viewportSize()!.width < 1280, "below 1280 pixels a proposal takes the page");
  await page.goto("/inbox");
  const rows = page.locator("#inbox-panel ul > li button");
  await expect(rows.nth(40)).toBeVisible();
  await rows.nth(40).click();
  await expect(page).toHaveURL(/\/inbox\/[0-9a-f-]{36}/);
  await expect(page.getByRole("heading", { name: "What you decide" })).toBeInViewport();
});

// On a phone a small button is still tall enough to tap.
test("Buttons are tall enough to tap on a phone", async ({ page }) => {
  test.skip(page.viewportSize()!.width >= 640, "a phone's width");
  await page.goto("/actions");
  const edit = page.getByRole("button", { name: "Edit" }).first();
  await expect(edit).toBeVisible();
  expect((await edit.boundingBox())!.height).toBeGreaterThanOrEqual(40);
});

test("History says who decided", async ({ page }) => {
  await page.goto("/inbox?view=history&status=rejected");
  await expect(page.locator("#inbox-panel ul > li").first()).toContainText(/Rejected by (Maya Lund|Tom Berg|Sara Ek)/);
});

test("An agent whose budget is spent says so", async ({ page }) => {
  await page.goto("/agents");
  await expect(page.getByText("nothing runs: the budget is spent this month").first()).toBeVisible();
});

test("Evidence shows times to the second", async ({ page }) => {
  await page.goto("/evidence");
  await expect(page.locator("main ul > li").first()).toContainText(/\d{1,2}:\d{2}:\d{2}/);
});

test("People shows the people first", async ({ page }) => {
  await page.goto("/people");
  const people = (await page.getByRole("heading", { name: /^People \(\d+\)$/ }).boundingBox())!;
  const add = (await page.getByText("Add a person").boundingBox())!;
  expect(people.y).toBeLessThan(add.y);
});

// Focus stays with the picker as it turns into the picked value and back,
// and leaving it with Tab closes its list.
test("The subject picker keeps focus and closes when left", async ({ page }) => {
  await page.goto("/evidence");
  const field = page.locator("#events-subject");
  await field.fill("triage");
  await page.waitForLoadState("networkidle");
  await expect(page.locator("#events-subject-matches")).toBeVisible();
  await page.keyboard.press("Tab");
  await expect(page.locator("#events-subject-matches")).toBeHidden();

  await field.fill("triage");
  await page.waitForLoadState("networkidle");
  await field.press("ArrowDown");
  await expect(page.locator("#events-subject-matches button").first()).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("button", { name: "Clear about" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(field).toBeFocused();
});

// From 1280px the inbox is two panes that scroll on their own: the page
// itself does not scroll, so no scroll hands over to another half way.
test("The inbox's list and proposal scroll on their own, the page does not", async ({ page }) => {
  test.skip(page.viewportSize()!.width < 1280, "below 1280 pixels the page scrolls as a whole");
  await page.goto("/inbox");
  await page.locator("#inbox-panel ul > li button").nth(30).click();
  await expect(page.getByRole("heading", { name: "What you decide" })).toBeVisible();
  const pageScrolls = await page.evaluate(() => document.documentElement.scrollHeight > document.documentElement.clientHeight + 1);
  expect(pageScrolls).toBe(false);
  // The proposal scrolls within its pane, and the list stays where it was.
  const pane = page.locator("#inbox-panel > div.grid > div").nth(1);
  const list = page.locator("#inbox-panel > div.grid > div").nth(0);
  const listTop = await list.evaluate((el) => el.scrollTop);
  await pane.hover();
  await page.mouse.wheel(0, 2000);
  await expect.poll(() => pane.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
  expect(await list.evaluate((el) => el.scrollTop)).toBe(listTop);
});

// The queues' counts follow the filters: the open one counts what its list
// shows, and a dry-run agent's empty queue says where its proposals are.
test("The tab counts follow the filters", async ({ page }) => {
  await page.goto("/inbox");
  const tab = page.getByRole("tab", { name: /Needs you/ });
  const count = async () => Number((await tab.innerText()).match(/\((\d+)\)/)?.[1] ?? 0);
  await expect.poll(count).toBeGreaterThan(0);
  const all = await count();
  await page.locator("#inbox-agent").click();
  await page.getByRole("option", { name: /dry run/ }).click();
  await expect(tab).toHaveText("Needs you");
  await expect(page.locator("#inbox-panel")).toContainText("This agent is in dry run");
  await page.locator("#inbox-agent").click();
  await page.getByRole("option", { name: "billing-bot" }).click();
  // billing-bot's own: fewer than all, and some.
  await expect.poll(async () => {
    const n = await count();
    return n > 0 && n < all;
  }).toBe(true);
});

// The inbox works by keyboard: arrows move between the views, and between
// the rows of a list; Enter opens a row.
test("The inbox works by keyboard", async ({ page }) => {
  await page.goto("/inbox");
  await page.getByRole("tab", { name: /Needs you/ }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(page).toHaveURL(/view=followup/);
  await expect(page.getByRole("tab", { name: /Follow up/ })).toBeFocused();
  await page.keyboard.press("ArrowLeft");
  await expect(page.getByRole("tab", { name: /Needs you/ })).toBeFocused();

  const rows = page.locator("#inbox-panel ul > li > button");
  await rows.first().focus();
  await page.keyboard.press("ArrowDown");
  await expect(rows.nth(1)).toBeFocused();
  await page.keyboard.press("ArrowUp");
  await expect(rows.first()).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/inbox\/[0-9a-f-]{36}/);
});

// A case is in the address: the list shows the agent's attempts at it, and
// a proposal's page lists them all, saying which a later run tried again
// (the large demo's shadow agent tries ticket T-10017 twice, in two runs).
test("A case lists its attempts, and a proposal's page says which was tried again", async ({ page }) => {
  await page.goto("/inbox?view=history&case=ticket:T-10017");
  await expect(page.locator("#inbox-panel")).toContainText("Case:");
  const rows = page.locator("#inbox-panel ul > li > button");
  await expect(rows).toHaveCount(2);
  await rows.first().click();
  await expect(page).toHaveURL(/\/inbox\/[0-9a-f-]{36}\?view=history&case=ticket/);
  const attempts = page.locator("section[aria-labelledby='case-heading']");
  await expect(attempts).toContainText("2 proposals at case");
  await expect(attempts).toContainText("ticket:T-10017");
  const links = attempts.locator("ol > li > a");
  await expect(links).toHaveCount(2);
  // Newest first: the second run's attempt, then the first run's, which it
  // tried again.
  await expect(links.nth(0)).toContainText("-again");
  await expect(links.nth(0)).not.toContainText("tried again later");
  await expect(links.nth(1)).toContainText("tried again later");
  await expect(links.filter({ hasText: "this one" })).toHaveAttribute("aria-current", "true");
  await expect(page.locator("main")).toContainText("case ticket:T-10017");

  // The other attempt opens from the list, and the case's link in History
  // names the agent too.
  const first = new URL(page.url()).pathname;
  await links.filter({ hasNotText: "this one" }).click();
  await expect.poll(() => new URL(page.url()).pathname).not.toBe(first);
  await expect(links.filter({ hasText: "this one" })).toHaveAttribute("href", new RegExp(new URL(page.url()).pathname));
  await attempts.getByRole("link", { name: "List the case in History" }).click();
  await expect(page).toHaveURL(/view=history&case=ticket%3AT-10017&agent=[0-9a-f-]{36}/);
  await expect(page.locator("#inbox-panel ul > li > button")).toHaveCount(2);

  // Lifted, the list is every proposal again.
  await page.getByRole("button", { name: "show every proposal" }).click();
  await expect(page).not.toHaveURL(/case=/);
});

// A dry run a mandate would allow says what that rests on, with a link to
// a try of the mandate, filled in; the try judges the latest attempt at
// each case, unless asked for every attempt (the large demo's shadow agent
// is in dry run under TRIAGE-DRY-01, and tries some tickets twice).
test("A dry run's would allow links to a try, which counts the latest attempt at each case", async ({ page }) => {
  await page.goto("/inbox?view=history&case=ticket:T-10017");
  const rows = page.locator("#inbox-panel ul > li > button");
  await expect(rows).toHaveCount(2);
  // The first run's attempt, made early, which the mandate would allow.
  await rows.nth(1).click();
  await expect(page.locator("main")).toContainText("A dry run spends nothing, so each is judged against what live executions have spent");
  await page.getByRole("link", { name: "try this mandate against the record" }).click();
  await expect(page).toHaveURL(/\/mandates\?try=1&agent=[0-9a-f-]{36}&action=tickets\.\*/);
  const dialog = page.getByRole("dialog", { name: "Try a mandate" });
  await expect(dialog).toBeVisible();
  const tryIt = dialog.getByRole("button", { name: "Try against the record" });
  await tryIt.click();
  await expect(dialog).toContainText(/earlier attempts? at a case (was|were) set aside/, { timeout: 30_000 });
  await expect(dialog).toContainText("only its latest attempt at each case in this time is judged");

  // Every attempt: the terms changed, so the figures go until it is tried again.
  await dialog.getByRole("checkbox", { name: /Judge every attempt/ }).check();
  await expect(dialog).toContainText("The terms have changed since the last try.");
  await tryIt.click();
  await expect(dialog).toContainText("Every attempt at a case is judged.", { timeout: 30_000 });
  await expect(dialog).not.toContainText("set aside");

  // Closed, the link is spent: the page is the mandates list again.
  await page.keyboard.press("Escape");
  await expect(page).toHaveURL(/\/mandates$/);
});
