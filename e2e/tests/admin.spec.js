// The admin UI in a real browser: the parts that depend on JavaScript and CSS.
const { test, expect } = require("@playwright/test");
const { GATE, ADMIN, adminClient, createAnnouncement, resetAll, loginInBrowser } = require("../helpers");

// A 1x1 PNG.
const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==";

let admin;
test.beforeEach(async ({ playwright, page }) => {
  admin = await adminClient(playwright);
  await resetAll(admin);
  await loginInBrowser(page);
});

test("create an announcement with a pasted image", async ({ page, browser }) => {
  await page.getByRole("link", { name: "New announcement" }).click();
  await page.getByLabel("Title").fill("New 4K library");
  await page.locator("#body").fill("Now in 4K:\n");
  await page.locator("#body").evaluate((el, b64) => {
    const bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
    const data = new DataTransfer();
    data.items.add(new File([bytes], "pixel.png", { type: "image/png" }));
    el.focus();
    el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
  }, PNG);
  await expect(page.locator("#body")).toHaveValue(/!\[\]\(\/__doorman\/uploads\/[0-9a-f]{32}\.png\)/);
  await expect(page.locator("#preview img")).toHaveJSProperty("naturalWidth", 1);
  await page.getByRole("button", { name: "Create" }).click();
  await expect(page.getByText("Announcement created.")).toBeVisible();

  // A first-time visitor sees it, image included.
  const visitor = await browser.newPage();
  await visitor.goto(GATE + "/");
  await expect(visitor.getByRole("heading", { name: "New 4K library" })).toBeVisible();
  await expect(visitor.locator(".prose img")).toHaveJSProperty("naturalWidth", 1);
  await visitor.close();
});

test("require confirmation keeps OK disabled until the box is ticked", async ({ page, browser }) => {
  await page.getByRole("link", { name: "New announcement" }).click();
  await page.getByLabel("Title").fill("House rules changed");
  await page.locator("#body").fill("Please read the new rules.");
  await page.getByLabel(/Require confirmation/).check();
  await page.getByRole("button", { name: "Create" }).click();
  await expect(page.locator(".confirm-pill")).toBeVisible();

  const visitor = await browser.newPage();
  await visitor.goto(GATE + "/requests");
  const ok = visitor.getByRole("button", { name: "Got it" });
  await expect(ok).toHaveCSS("pointer-events", "none");
  await visitor.getByLabel("I've read this").check();
  await expect(ok).toHaveCSS("pointer-events", "auto");
  await ok.click();
  await expect(visitor.locator("#path")).toHaveText("/requests");
  await visitor.close();
});

test("deleting asks first, with the same question on the dashboard and the edit page", async ({ page }) => {
  await createAnnouncement(admin, { title: "Old news" });
  await page.reload();
  const question = 'Delete "Old news"? This can\'t be undone.';

  // Edit page: cancel.
  await page.getByRole("link", { name: "Old news" }).click();
  page.once("dialog", (d) => {
    expect(d.message()).toBe(question);
    d.dismiss();
  });
  await page.getByRole("button", { name: "Delete announcement" }).click();
  await expect(page.getByRole("heading", { name: "Edit announcement" })).toBeVisible();

  // Dashboard x: cancel, then confirm.
  await page.goto(ADMIN + "/");
  page.once("dialog", (d) => {
    expect(d.message()).toBe(question);
    d.dismiss();
  });
  await page.getByRole("button", { name: "Delete Old news" }).click();
  await expect(page.getByRole("link", { name: "Old news" })).toBeVisible();

  page.once("dialog", (d) => d.accept());
  await page.getByRole("button", { name: "Delete Old news" }).click();
  await expect(page.getByText("Announcement deleted.")).toBeVisible();
  await expect(page.getByRole("link", { name: "Old news" })).toHaveCount(0);
});

test("the theme applies to the admin and the gate", async ({ page, browser }) => {
  await createAnnouncement(admin, { title: "Theme check" });
  const paperBackground = "rgb(244, 239, 230)";

  await page.goto(ADMIN + "/settings");
  await page.getByText("Paper", { exact: true }).click();
  await page.getByRole("button", { name: "Save settings" }).click();
  await expect(page.getByText("Settings saved.")).toBeVisible();
  await expect(page.locator("body")).toHaveCSS("background-color", paperBackground);

  const visitor = await browser.newPage();
  await visitor.goto(GATE + "/");
  await expect(visitor.locator("body")).toHaveCSS("background-color", paperBackground);
  await visitor.close();
});
