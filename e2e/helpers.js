// Shared helpers: the docker compose stack and doorman's admin API.
"use strict";
const { execFileSync } = require("child_process");
const path = require("path");
const { expect } = require("@playwright/test");

const GATE = "http://127.0.0.1:18480";
const ADMIN = "http://127.0.0.1:18481";
const PASSWORD = "e2e-admin-password";
const IMAGE = process.env.DOORMAN_IMAGE || "doorman:e2e";

function compose(...args) {
  return execFileSync("docker", ["compose", "-f", path.join(__dirname, "docker-compose.yml"), ...args], {
    encoding: "utf8",
    env: { ...process.env, DOORMAN_IMAGE: IMAGE },
  });
}

/** Runs a command inside the doorman container and returns its output. */
function inDoorman(...cmd) {
  return compose("exec", "-T", "doorman", ...cmd).trim();
}

/** Waits until Docker reports the doorman container healthy. */
async function waitHealthy(timeoutMs = 60_000) {
  const deadline = Date.now() + timeoutMs;
  let status = "";
  while (Date.now() < deadline) {
    const id = compose("ps", "-q", "doorman").trim();
    if (id) {
      status = execFileSync("docker", ["inspect", "-f", "{{.State.Health.Status}}", id], { encoding: "utf8" }).trim();
      if (status === "healthy") return;
    }
    await new Promise((r) => setTimeout(r, 500));
  }
  throw new Error(`doorman did not become healthy (last status: ${status || "no container"})`);
}

/** An API client logged in to the admin port. */
async function adminClient(playwright) {
  const ctx = await playwright.request.newContext({ baseURL: ADMIN });
  const res = await ctx.post("/login", { form: { password: PASSWORD } });
  expect(res.url(), "admin login").toBe(ADMIN + "/");
  return ctx;
}

/** Creates an announcement through the admin form and returns its ID. */
async function createAnnouncement(admin, { title, body = "Body text", label = "info", published = true, requireConfirm = false }) {
  const form = { title, body, label };
  if (published) form.published = "on";
  if (requireConfirm) form.require_confirm = "on";
  const res = await admin.post("/announcements", { form });
  expect(res.ok(), `create "${title}"`).toBeTruthy();
  const list = await (await admin.get("/")).text();
  const m = list.match(new RegExp(`href="/announcements/(\\d+)/edit">${title}<`));
  expect(m, `"${title}" in the list`).not.toBeNull();
  return Number(m[1]);
}

/** Deletes every announcement, forgets every acknowledgement, restores default settings. */
async function resetAll(admin) {
  const list = await (await admin.get("/")).text();
  for (const [, id] of list.matchAll(/action="\/announcements\/(\d+)\/delete"/g)) {
    await admin.post(`/announcements/${id}/delete`);
  }
  await admin.post("/acks/reset");
  await admin.post("/settings", {
    form: { heading: "Announcements", subheading: "Please read before continuing", button_label: "Got it", confirm_label: "I've read this", theme: "midnight" },
  });
}

/** Logs in to the admin UI in a browser page. */
async function loginInBrowser(page) {
  await page.goto(ADMIN + "/login");
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByLabel("Password").press("Enter");
  await expect(page.getByRole("heading", { name: "Announcements" })).toBeVisible();
}

module.exports = { GATE, ADMIN, IMAGE, compose, inDoorman, waitHealthy, adminClient, createAnnouncement, resetAll, loginInBrowser };
