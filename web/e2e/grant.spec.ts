import { expect, test } from "@playwright/test";
import { signIn } from "./session";

test.beforeEach(async ({ page }) => {
  await signIn(page);
});

// The grant is taken in three steps, each showing only what it asks, and a
// condition is checked against the chosen actions as it is written. Nothing
// is granted here: the dialog is cancelled at the end.
test("A grant is taken in steps, with the condition checked as it is written", async ({ page }) => {
  await page.goto("/mandates");
  await page.getByRole("button", { name: /Grant a mandate/ }).click();
  const dialog = page.getByRole("dialog");
  const next = dialog.getByRole("button", { name: "Next" });
  // The agents and the actions load first.
  await expect(dialog.locator("#agent")).toBeVisible();
  await expect(dialog.getByRole("checkbox", { name: /refunds\.issue/ })).toBeVisible();
  await expect(next).toBeDisabled();
  await expect(dialog.getByText("Choose an agent and at least one action.")).toBeVisible();
  await expect(dialog.locator("#budget")).toBeHidden();
  await expect(dialog.locator("#policy")).toBeHidden();

  await dialog.locator("#agent").click();
  await page.getByRole("option").first().click();
  await dialog.getByRole("checkbox", { name: /refunds\.issue/ }).check();
  await next.click();

  // Limits: the condition is asked for on purpose. Focus moves to the
  // step's first control, so a keyboard carries on from the top.
  await expect(dialog.locator("#budget")).toBeVisible();
  await expect(dialog.locator("#risk")).toBeFocused();
  await expect(dialog.locator("#condition")).toHaveCount(0);
  await dialog.getByRole("button", { name: "Add a condition on the payload" }).click();
  const condition = dialog.locator("#condition");
  await expect(condition).toBeVisible();

  await condition.fill("mupp == tjoho");
  const status = dialog.getByRole("status").filter({ hasText: /condition/ }).first();
  await expect(status).toContainText("A field is named payload.<field>");

  // A field from the action's schema goes in with a click.
  await condition.fill("");
  const fields = dialog.getByRole("list", { name: "Fields you can use" });
  await fields.getByRole("button", { name: /^payload\.amount\b/ }).click();
  await expect(condition).toHaveValue("payload.amount");
  // Focus comes back to the field after the click, with the caret after
  // what went in; typing before that is faster than a person.
  await expect(condition).toBeFocused();
  await condition.fill("payload.amount <= 100");
  await expect(dialog.getByText("A grant would take this condition.")).toBeVisible();
  await condition.fill("payload.amout <= 100");
  await expect(dialog.getByText(/names payload\.amout, which no action/)).toBeVisible();

  // A field goes in where the caret was, not at the end.
  await condition.fill(" <= 100");
  await condition.evaluate((el: HTMLTextAreaElement) => {
    el.focus();
    el.setSelectionRange(0, 0);
  });
  await fields.getByRole("button", { name: /^payload\.amount\b/ }).click();
  await expect(condition).toHaveValue("payload.amount <= 100");
  await expect(condition).toBeFocused();

  // An example joins what is written with &&.
  await condition.fill("payload.amount >= 1");
  await dialog.getByRole("button", { name: /^payload\.amount <= 100$/ }).click();
  await expect(condition).toHaveValue("payload.amount >= 1 && payload.amount <= 100");

  await next.click();
  await expect(dialog.locator("#policy")).toBeVisible();
  await expect(dialog.locator("#policy")).toBeFocused();
  await expect(dialog.getByRole("button", { name: "Grant mandate" })).toBeDisabled();
  // Try stands in line with the dates, at the same height.
  const date = (await dialog.locator("#until").boundingBox())!;
  const tryButton = (await dialog.getByRole("button", { name: "Try against the record" }).boundingBox())!;
  if (tryButton.x > date.x) expect(Math.abs(tryButton.y + tryButton.height - (date.y + date.height))).toBeLessThanOrEqual(2);
  await dialog.getByRole("button", { name: "Back" }).click();
  await expect(condition).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
});

// An action's technical details stay inside its card, however long the
// audience: the code block scrolls, the page does not.
test("An action's technical details stay inside its card", async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 900 });
  await page.goto("/actions");
  const details = page.locator("details").filter({ hasText: "Technical details" }).first();
  await details.locator("summary").click();
  const block = details.locator("pre").first();
  await expect(block).toBeVisible();
  const card = await details.locator("xpath=ancestor::li[1]").boundingBox();
  const box = await block.boundingBox();
  expect(box!.x + box!.width).toBeLessThanOrEqual(card!.x + card!.width + 1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
});

// Each mandate says what it does in a sentence, and Change opens the grant
// on its terms, as a replacement. Nothing is granted here.
test("A mandate says what it does, and Change starts from its terms", async ({ page }) => {
  await page.goto("/mandates");
  const row = page.locator("li[id^='mandate-']").filter({ hasText: "REFUND-SMALL-01" });
  await expect(row).toContainText("may have refunds.issue carried out without a person, up to medium risk, only when payload.amount <= 50.");
  await expect(row).toContainText("Budget this month");
  await expect(row).toContainText(/days left/);
  await row.getByRole("link", { name: "Change REFUND-SMALL-01" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Change REFUND-SMALL-01" })).toBeVisible();
  // It opens on the limits, with the condition already there.
  await expect(dialog.locator("#budget")).toBeVisible();
  await expect(dialog.locator("#condition")).toHaveValue("payload.amount <= 50");
  await dialog.getByRole("button", { name: "Next" }).click();
  await expect(dialog.locator("#policy")).toHaveValue("REFUND-SMALL-01");
  await expect(dialog).toContainText("It replaces REFUND-SMALL-01, which is revoked when this is granted.");
  await expect(dialog.getByRole("button", { name: "Grant the change" })).toBeDisabled();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
});

// Actions have a page of their own; a link kept from when they shared one
// with agents still opens the action.
test("An old link to an action opens it on the Actions page", async ({ page }) => {
  await page.goto("/agents#action-credits.grant");
  await expect(page).toHaveURL(/\/actions#action-credits\.grant$/);
  await expect(page.getByRole("heading", { name: "Actions", level: 1 })).toBeVisible();
  await expect(page.locator("[id='action-credits.grant']")).toBeInViewport();
});

// A condition refused on Grant is shown where it is written: the dialog
// goes back to the limits, with the refusal at the field. The grant is
// refused, so nothing is granted. (Grant, not Try: Try is rate limited per
// person, and a repeated run would meet the limit.)
test("A condition refused on Grant is shown on the limits step", async ({ page }) => {
  await page.goto("/mandates");
  await page.getByRole("button", { name: /Grant a mandate/ }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator("#agent").click();
  await page.getByRole("option").first().click();
  await dialog.getByRole("checkbox", { name: /refunds\.issue/ }).check();
  await dialog.getByRole("button", { name: "Next" }).click();
  await dialog.getByRole("button", { name: "Add a condition on the payload" }).click();
  await dialog.locator("#condition").fill("payload.nothing <= 1");
  await dialog.getByRole("button", { name: "Next" }).click();
  await dialog.locator("#policy").fill("POL-REFUSED");
  await dialog.getByText("I am accountable for this delegation").click();
  await dialog.getByRole("button", { name: "Grant mandate" }).click();
  await expect(dialog.locator("#condition")).toBeVisible();
  await expect(dialog.getByRole("alert")).toContainText("names payload.nothing, which no action");
  await expect(dialog.locator("#condition")).toBeFocused();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(page.getByText("POL-REFUSED")).toHaveCount(0);
});

// Step 3 says what holds Grant back; an invalid number of days is said at
// its field and holds the step; a click beside the dialog keeps the draft.
test("The grant says what holds it back, and keeps its draft", async ({ page }) => {
  await page.goto("/mandates");
  await page.getByRole("button", { name: /Grant a mandate/ }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator("#agent").click();
  await page.getByRole("option").first().click();
  await dialog.getByRole("checkbox", { name: /refunds\.issue/ }).check();
  await dialog.getByRole("button", { name: "Next" }).click();
  await dialog.locator("#days").fill("400");
  await expect(dialog.locator("#days-error")).toHaveText("A whole number of days, 1 to 366.");
  await expect(dialog.getByRole("button", { name: "Next" })).toBeDisabled();
  await expect(dialog.getByText("Valid for is a whole number of days, 1 to 366.")).toBeVisible();
  await dialog.locator("#days").fill("30");
  await dialog.getByRole("button", { name: "Next" }).click();
  await expect(dialog.getByText("Give the policy reference this mandate rests on.")).toBeVisible();
  await dialog.locator("#policy").fill("POL-DRAFT");
  await expect(dialog.getByText("Tick that you are accountable for this delegation.")).toBeVisible();
  // A click beside the dialog does not throw the draft away.
  await page.mouse.click(5, 5);
  await expect(dialog).toBeVisible();
  await expect(dialog.locator("#policy")).toHaveValue("POL-DRAFT");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
});

// Making an agent live asks once more, saying what then runs. Nothing is
// changed here.
test("Making an agent live asks once more", async ({ page }) => {
  await page.goto("/agents");
  const card = page.locator("div").filter({ has: page.getByRole("heading", { name: /dry run/ }) }).filter({ hasText: "Mode, limits and tokens" }).last();
  await card.getByRole("button", { name: "Mode, limits and tokens" }).click();
  await card.getByRole("button", { name: "Make live" }).click();
  await expect(card.getByRole("status")).toContainText("its mandates carry out what they allow without a person");
  await expect(card.getByRole("button", { name: "Make live now" })).toBeVisible();
  await card.getByRole("button", { name: "Cancel" }).click();
  await expect(card.getByRole("button", { name: "Make live", exact: true })).toBeFocused();
});

// A field row of an action says what is wrong once it is left, at the
// input it is about, and each input says what it is.
test("An action's field row says what is wrong once it is left", async ({ page }) => {
  await page.goto("/actions");
  await page.getByRole("button", { name: "Edit" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Add a field" }).click();
  const rows = dialog.getByLabel(/^Field \d+: path in the payload$/);
  const path = rows.last();
  await expect(dialog.getByText("A path is dotted keys, such as order.id.")).toHaveCount(0);
  await path.fill("not a path!");
  await path.blur();
  await expect(dialog.getByText("A path is dotted keys, such as order.id.")).toBeVisible();
  await expect(path).toHaveAttribute("aria-invalid", "true");
  await dialog.getByRole("button", { name: "Cancel" }).click();
});

// A grant takes up to three "at most" within a rolling window, closed until
// asked for. Focus follows a row that is added or removed, a row that is not
// complete holds the step and says why, and the sentence an owner is
// accountable for says them. Nothing is granted: the dialog is cancelled.
test("A grant takes “at most” within a window", async ({ page }) => {
  await page.goto("/mandates");
  await page.getByRole("button", { name: /Grant a mandate/ }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator("#agent").click();
  await page.getByRole("option").first().click();
  await dialog.getByRole("checkbox", { name: /refunds\.issue/ }).check();
  const next = dialog.getByRole("button", { name: "Next" });
  await next.click();

  // Closed until asked for; the new row takes the focus.
  await expect(dialog.locator("#at-most-count-0")).toHaveCount(0);
  const add = dialog.getByRole("button", { name: /Add an .at most. within a window/ });
  await add.click();
  const count = dialog.locator("#at-most-count-0");
  await expect(count).toBeFocused();
  await expect(count).toHaveValue("20");
  await expect(dialog.getByLabel("At most 1: within")).toHaveValue("1");

  // A row that is not complete holds the step, and says why.
  await count.fill("");
  await expect(next).toBeDisabled();
  await expect(dialog.locator("#at-most-problem-0")).toHaveText("A whole number of executions, 1 or more.");
  await expect(count).toHaveAttribute("aria-invalid", "true");
  await expect(dialog.getByText("Finish or remove the “at most” that is not complete.")).toBeVisible();
  await count.fill("5");
  await expect(next).toBeEnabled();

  // Up to three, and the button says why it adds no more.
  await add.click();
  await add.click();
  await expect(dialog.locator("#at-most-count-2")).toBeFocused();
  await expect(add).toBeDisabled();
  await expect(dialog.getByText("A mandate has up to three.")).toBeVisible();
  // A removed row gives the focus to the button that adds one.
  await dialog.getByRole("button", { name: "Remove at most 3" }).click();
  await expect(add).toBeFocused();
  await dialog.getByRole("button", { name: "Remove at most 2" }).click();

  await next.click();
  await expect(dialog).toContainText("100 executions a month and at most 5 in 1 hour, for 90 days");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
});

// The action form offers the schema's required string and integer fields as
// the key field, asks for a cap only once there is one, says what the cap
// means, and holds Save while the cap is not complete. Nothing is saved.
test("An action takes a key field from its schema, and a cap with it", async ({ page }) => {
  await page.goto("/actions");
  await page.getByRole("button", { name: "Define an action" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator("#action-key").fill("e2e.never_saved");
  const cap = dialog.getByRole("checkbox", { name: /Cap how many are carried out per key/ });
  await expect(cap).toHaveCount(0);
  await dialog
    .locator("#action-schema")
    .fill('{"type":"object","required":["customer_id","amount"],"properties":{"customer_id":{"type":"string"},"amount":{"type":"number"}}}');
  const offered = dialog.getByRole("list", { name: "Fields the key field can be" });
  await expect(offered.getByRole("button")).toHaveCount(1);
  await offered.getByRole("button", { name: /^customer_id\b/ }).click();
  await expect(dialog.locator("#action-key-field")).toHaveValue("customer_id");

  await cap.check();
  await expect(cap).toBeFocused();
  await expect(dialog.getByText("No mandate lets more than 1 through for one customer_id within 90 days; a person can still approve.")).toBeVisible();
  const save = dialog.getByRole("button", { name: "Save" });
  await dialog.locator("#action-cap-count").fill("");
  await expect(dialog.locator("#action-key-problem")).toHaveText("A cap is a whole number, 1 or more.");
  await expect(save).toBeDisabled();
  await expect(save).toHaveAttribute("aria-describedby", "action-key-problem");
  await dialog.locator("#action-cap-count").fill("2");
  await dialog.locator("#action-cap-window").fill("1");
  await expect(dialog.getByText("No mandate lets more than 2 through for one customer_id within 1 day; a person can still approve.")).toBeVisible();
  await expect(save).toBeEnabled();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
});
