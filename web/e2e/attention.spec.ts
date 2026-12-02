import { expect, test } from "@playwright/test";
import { signIn } from "./session";

test.beforeEach(async ({ page }) => {
  await signIn(page);
});

// The overview says what is a person's to do, grouped by what to do and
// where, and folds what went wrong with nothing left to do into lines.
test("Needs attention groups what to follow up and what went wrong", async ({ page }) => {
  await page.goto("/overview");
  const section = page.getByRole("region", { name: "Needs attention" });
  await expect(section).toContainText(/For you to follow up · \d+/);
  await expect(section).toContainText("Not carried out, nothing left to do here");
  // Folded on a phone, open on a wider screen.
  const folded = section.locator("details");
  if (!(await folded.getAttribute("open").then((v) => v !== null))) await folded.locator("summary").click();
  // One outage is one line, however many proposals it left behind.
  const notSent = section.locator("li", { hasText: "Never delivered, too late to send again" }).first();
  await expect(notSent).toContainText(/credits\.grant → /);
  await notSent.getByRole("link", { name: "See them" }).click();
  await expect(page).toHaveURL(/view=history.*delivery=not_sent|delivery=not_sent.*view=history/);
  await expect(page.locator("#inbox-panel ul > li").first()).toContainText("Never delivered");
});

// Follow up is a queue of deliveries a person must act on, and an item opens
// on what to do now; settling asks once more, since it is final.
test("A delivery to follow up opens on what to do now, and settling asks first", async ({ page }) => {
  await page.goto("/inbox?view=followup");
  await page.locator("#inbox-panel ul > li button").first().click();
  await expect(page.getByText(/by its delivery id/)).toBeVisible();
  // Settling opens once the receiver can no longer carry it out; until then
  // the page says there is nothing to do yet, and the buttons wait.
  const settle = page.getByRole("button", { name: "It was carried out" });
  await expect(settle).toBeVisible();
  if (await page.getByText(/Nothing to do yet/).isVisible()) {
    await expect(page.getByRole("heading", { name: "What happens next" })).toBeVisible();
    await expect(settle).toBeDisabled();
    await expect(page.getByText(/The buttons open at/)).toBeVisible();
    return;
  }
  await expect(page.getByRole("heading", { name: "What you do now" })).toBeVisible();
  await settle.click();
  await expect(page.getByText(/It is final, and goes in the record with your name/)).toBeVisible();
  await page.getByRole("button", { name: "Cancel" }).click();
  await expect(settle).toBeVisible();
});

// A proposal no mandate allows offers an owner the grant, started from it.
test("A proposal no mandate allows offers the grant, filled in", async ({ page }) => {
  await page.goto("/inbox?action=tickets.reply");
  await page.locator("#inbox-panel ul > li button", { hasText: "No mandate covers this action" }).first().click();
  const grant = page.getByRole("link", { name: /^Grant a mandate for billing-bot · tickets\.reply$/ });
  await expect(grant).toBeVisible();
  await grant.click();
  await expect(page).toHaveURL(/\/mandates\?grant=1/);
  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(page.getByRole("dialog")).toContainText("tickets.reply");
});

// A revoke says what it does before it is done.
test("Revoking a mandate says what it does first", async ({ page }) => {
  await page.goto("/mandates");
  await page.getByRole("button", { name: "Revoke", exact: true }).first().click();
  await expect(page.getByRole("status").filter({ hasText: "Revoking takes effect at once" })).toBeVisible();
  await page.getByRole("button", { name: "Cancel" }).click();
});

// What one person decided is a click from People.
test("People link to what each person decided", async ({ page }) => {
  await page.goto("/people");
  await page.getByRole("link", { name: "What Tom Berg decided" }).click();
  await expect(page).toHaveURL(/view=history.*decided=/);
  await expect(page.locator("#inbox-panel")).toContainText("Decided by:");
  const first = page.locator("#inbox-panel ul > li").first();
  await expect(first).toContainText(/by Tom Berg/);
});

// A refused check's group lists those proposals, not every check.
test("A group of refused checks lists those proposals", async ({ page }) => {
  await page.goto("/inbox?view=history&check=refused");
  await expect(page.locator("#inbox-panel")).toContainText("check refused");
  await expect(page.locator("#inbox-panel ul > li").first()).toBeVisible();
});

// A spent mandate offers its replacement, filled in; closing the dialog
// ends the link's start, and the same link opens it again.
test("A spent mandate offers a replacement, starting from its terms", async ({ page }) => {
  await page.goto("/mandates");
  const link = page.getByRole("link", { name: "change it", exact: true }).first();
  await expect(link).toBeVisible();
  const budget = new URL((await link.getAttribute("href"))!, "http://x").searchParams.get("budget");
  await link.click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await expect(dialog.locator("#budget")).toHaveValue(budget!);
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  await expect(page).not.toHaveURL(/grant=1/);
  await link.click();
  await expect(page.getByRole("dialog")).toBeVisible();
});

// A disabled Approve says why.
test("Approve on a high risk proposal says what it waits for", async ({ page }) => {
  await page.goto("/inbox?action=accounts.suspend");
  await page.locator("#inbox-panel ul > li button").first().click();
  await expect(page.getByText("Tick the confirmation above to approve.")).toBeVisible();
});

// What waits for a person is grouped by why, each opening Needs you filtered to it.
test("For you to decide opens Needs you filtered by why", async ({ page }) => {
  await page.goto("/overview");
  const section = page.getByRole("region", { name: "Needs attention" });
  await expect(section).toContainText(/For you to decide · \d+/);
  await section.getByRole("link", { name: /No mandate allows it/i }).click();
  await expect(page).toHaveURL(/family=no_mandate/);
  await expect(page.locator("#inbox-panel")).toContainText("Waiting because:");
  await expect(page.locator("#inbox-panel ul > li").first()).toContainText(/No mandate covers|does not meet the condition/);
});

// A receiver that could not be reached is said, with where to fix it.
test("An unreachable receiver is named, with where to fix it", async ({ page }) => {
  await page.goto("/overview");
  const section = page.getByRole("region", { name: "Needs attention" });
  const folded = section.locator("details");
  if (!(await folded.getAttribute("open").then((v) => v !== null))) await folded.locator("summary").click();
  await expect(section.getByText(/could not be reached: check the receiver/).first()).toBeVisible();
  await section.getByRole("link", { name: "Actions", exact: true }).first().click();
  await expect(page).toHaveURL(/\/actions#action-credits\.grant/);
  await expect(page.locator("[id='action-credits.grant']")).toBeInViewport();
  await expect(page.locator("[id='action-credits.grant']")).toHaveAttribute("aria-current", "true");
});

// An agent's summary of what runs offers the grant for what no mandate covers.
test("Agents offers a grant for what no mandate covers", async ({ page }) => {
  await page.goto("/agents");
  // billing-bot, the second agent, has actions no mandate covers.
  await page.locator("summary", { hasText: "Without a person" }).nth(1).click();
  await expect(page.getByRole("link", { name: /^Grant a mandate for / }).first()).toBeVisible();
});

// A link opens the grant with a fresh draft: nothing of an earlier,
// cancelled one stays.
test("A grant link starts from a fresh draft", async ({ page }) => {
  await page.goto("/mandates");
  await page.getByRole("button", { name: /Grant a mandate/ }).click();
  const dialog = page.getByRole("dialog");
  // The policy is asked on the last step, once an agent and an action are chosen.
  await dialog.locator("#agent").click();
  await page.getByRole("option").first().click();
  await dialog.getByRole("checkbox", { name: /tickets\.reply/ }).check();
  await dialog.getByRole("button", { name: "Next" }).click();
  await dialog.getByRole("button", { name: "Next" }).click();
  await dialog.locator("#policy").fill("POL-EARLIER");
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
  const change = page.getByRole("link", { name: "change it", exact: true }).first();
  const policy = new URL((await change.getAttribute("href"))!, "http://x").searchParams.get("policy");
  await change.click();
  await expect(page.getByRole("dialog").locator("#policy")).toHaveValue(policy!);
  expect(policy).not.toBe("POL-EARLIER");
});
