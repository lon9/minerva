import { expect, test, type Page } from "@playwright/test";
import { gotoOperatorPage, loginToProject, settle } from "./support/mock";

// Reload so Tab starts from the top of the document, then check the skip link
// and the command palette.
async function expectSkipLinkAndPalette(page: Page): Promise<void> {
  await page.reload();
  await settle(page);
  await page.keyboard.press("Tab");
  const skipLink = page.getByRole("link", { name: "Skip to content" });
  await expect(skipLink).toBeFocused();
  await expect(skipLink).toBeVisible();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#main$/);

  await page.keyboard.press("ControlOrMeta+k");
  const palette = page.getByRole("dialog", { name: "Command palette" });
  await expect(palette).toBeVisible();
  await expect(palette.getByRole("combobox")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(palette).toBeHidden();
}

test("keyboard: skip link, command palette and dialogs manage focus", async ({ page }) => {
  const projectUrl = await loginToProject(page);
  await expectSkipLinkAndPalette(page);

  // A dialog traps Tab inside itself and restores focus to its trigger on close.
  await page.goto(`${projectUrl}/iam/service-accounts`);
  await settle(page);
  const trigger = page.getByRole("button", { name: /^Create/ }).first();
  await trigger.click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  for (let i = 0; i < 8; i += 1) {
    await page.keyboard.press("Tab");
    const inside = await dialog.evaluate((el) => el.contains(document.activeElement));
    expect(inside, `focus escaped the dialog after ${i + 1} Tab presses`).toBe(true);
  }
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(trigger).toBeFocused();
});

test("keyboard: Operator skip link and command palette", async ({ page }) => {
  await gotoOperatorPage(page, "/");
  await expectSkipLinkAndPalette(page);
});
