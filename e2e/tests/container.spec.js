// The container itself: user and group, health, and what survives a recreate.
const { test, expect } = require("@playwright/test");
const { GATE, ADMIN, adminClient, createAnnouncement, resetAll, loginInBrowser, compose, inDoorman, waitHealthy } = require("../helpers");

test("runs as PUID:PGID and owns /config", async () => {
  await waitHealthy();
  expect(inDoorman("stat", "-c", "%u:%g", "/proc/1")).toBe("1234:1234");
  expect(inDoorman("stat", "-c", "%u:%g %n", "/config", "/config/doorman.db", "/config/uploads").split("\n")).toEqual([
    "1234:1234 /config",
    "1234:1234 /config/doorman.db",
    "1234:1234 /config/uploads",
  ]);
});

test("acknowledgements and the admin login survive recreating the container", async ({ page, playwright }) => {
  const admin = await adminClient(playwright);
  await resetAll(admin);
  await createAnnouncement(admin, { title: "Before the restart" });

  await page.goto(GATE + "/discover");
  await page.getByRole("button", { name: "Got it" }).click();
  await expect(page.locator("#path")).toHaveText("/discover");
  await loginInBrowser(page);

  compose("up", "-d", "--force-recreate", "doorman");
  await waitHealthy();

  await page.goto(GATE + "/discover");
  await expect(page.locator("#path")).toHaveText("/discover");
  await page.goto(ADMIN + "/");
  await expect(page.getByRole("link", { name: "Before the restart" })).toBeVisible();
});
