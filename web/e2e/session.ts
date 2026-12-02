import type { Page } from "@playwright/test";

/** The owner of the large demo tenant (pgmandate demo -large). */
export const owner = process.env.MANDATE_E2E_EMAIL ?? "maya@harbor.example";

/** Signs in with dev login, as a person would. */
export async function signIn(page: Page) {
  await page.goto("/login");
  await page.fill("#email", owner);
  await page.click("button[type=submit]");
  await page.waitForURL((url) => !url.pathname.startsWith("/login"));
}
