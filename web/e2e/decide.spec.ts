import { expect, test } from "@playwright/test";
import { signIn } from "./session";

test.beforeEach(async ({ page }) => {
  await signIn(page);
});

// The decision comes early, never on its own: in the same card as the
// decision are why it waits and what would run, and for a high risk
// proposal the whole payload is in view before Approve can be pressed.
test("A high risk proposal shows what would run above Approve, which waits for the confirmation", async ({ page }) => {
  await page.goto("/inbox?action=accounts.suspend");
  await page.locator("#inbox-panel ul > li button").first().click();
  await expect(page).toHaveURL(/\/inbox\/[0-9a-f-]{36}/);

  const card = page.locator("h3", { hasText: "What you decide" }).locator("..");
  await expect(card).toBeVisible();
  await expect(card).toContainText("Waits for a person");
  await expect(card).toContainText("What would run");
  const payload = card.locator("pre").first();
  const approve = card.getByRole("button", { name: /^Approve/ });
  await expect(payload).toBeVisible();
  const payloadBox = (await payload.boundingBox())!;
  const approveBox = (await approve.boundingBox())!;
  expect(payloadBox.y + payloadBox.height).toBeLessThanOrEqual(approveBox.y);
  // The payload is whole: nothing in it is cut off or scrolled away.
  expect(await payload.evaluate((el) => el.scrollHeight <= el.clientHeight + 1)).toBe(true);

  await expect(approve).toBeDisabled();
  await card.getByLabel(/I confirm this high risk action/).check();
  await expect(approve).toBeEnabled();
});

// A row leads with what would run, read through the owner's fields, and
// marks the agent's own title as the agent's.
test("An inbox row leads with what would run, not the agent's words", async ({ page }) => {
  await page.goto("/inbox?action=refunds.issue");
  const row = page.locator("#inbox-panel ul > li button").first();
  // The owner's labels and the values, apart.
  await expect(row.getByText("Order", { exact: true })).toBeVisible();
  await expect(row.getByText(/^ORD-\d+$/)).toBeVisible();
  await expect(row.getByText("Refund (EUR)", { exact: true })).toBeVisible();
  await expect(row).toContainText(/billing-bot: “Refund EUR/);
});

// While a reviewer edits the payload, the owner's fields are read from the
// edit: a changed value shows, and a removed one says "nothing". Nothing
// is approved here.
test("The owner's fields follow an edit of the payload", async ({ page }) => {
  await page.goto("/inbox?action=refunds.issue");
  await page.locator("#inbox-panel ul > li button").first().click();
  const card = page.locator("h3", { hasText: "What you decide" }).locator("..");
  await card.getByRole("button", { name: "Edit before approving" }).click();
  const editor = card.getByLabel("Payload, edited before approval");
  const edited = JSON.parse(await editor.inputValue());
  edited.order_id = "ORD-EDITED";
  delete edited.amount;
  await editor.fill(JSON.stringify(edited));
  const order = card.locator("dt", { hasText: /^Order$/ }).locator("xpath=following-sibling::dd[1]");
  await expect(order).toContainText("ORD-EDITED");
  const refund = card.locator("dt", { hasText: /^Refund \(EUR\)$/ }).locator("xpath=following-sibling::dd[1]");
  await expect(refund).toContainText("nothing");
  await card.getByRole("button", { name: "Discard edits" }).click();
  await expect(order).not.toContainText("ORD-EDITED");
});
