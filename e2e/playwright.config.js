// @ts-check
const { defineConfig } = require("@playwright/test");

module.exports = defineConfig({
  testDir: "./tests",
  // One doorman container is shared by every test, so run them one at a time.
  workers: 1,
  fullyParallel: false,
  timeout: 30_000,
  expect: { timeout: 5_000 },
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  globalSetup: "./global-setup.js",
  globalTeardown: "./global-teardown.js",
  use: {
    browserName: "chromium",
    trace: "retain-on-failure",
  },
});
