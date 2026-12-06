// The public side: what visitors see, and what passes straight through.
const { test, expect } = require("@playwright/test");
const { GATE, ADMIN, adminClient, createAnnouncement, resetAll, loginInBrowser } = require("../helpers");

let admin;
test.beforeEach(async ({ playwright }) => {
  admin = await adminClient(playwright);
  await resetAll(admin);
});

test("with nothing live, visitors go straight to the app", async ({ page }) => {
  await page.goto(GATE + "/discover");
  await expect(page.locator("#path")).toHaveText("/discover");
});

test("a live announcement is shown once, then the visitor lands where they were going", async ({ page }) => {
  await createAnnouncement(admin, { title: "Maintenance Saturday", body: "Plex restarts at **2am**." });

  await page.goto(GATE + "/movie/603?x=1");
  await expect(page.getByRole("heading", { name: "Maintenance Saturday" })).toBeVisible();
  await expect(page.locator(".prose strong")).toHaveText("2am");
  await page.getByRole("button", { name: "Got it" }).click();
  await expect(page.locator("#path")).toHaveText("/movie/603?x=1");

  await page.goto(GATE + "/discover");
  await expect(page.locator("#path")).toHaveText("/discover");

  const list = await (await admin.get("/")).text();
  expect(list).toMatch(/Maintenance Saturday[\s\S]*?class="num"[^>]*>1</);
});

test("API calls and websockets are never gated", async ({ page }) => {
  // The visitor already has the app open when a new announcement goes live.
  await page.goto(GATE + "/discover");
  await expect(page.locator("#path")).toHaveText("/discover");
  await createAnnouncement(admin, { title: "Something new" });

  // The open tab's API calls and websocket still reach the app.
  const echo = await page.evaluate(() => fetch("/api/echo?q=1").then((r) => r.json()));
  expect(echo.url).toBe("/api/echo?q=1");
  const message = await page.evaluate(
    () =>
      new Promise((resolve) => {
        const ws = new WebSocket(`ws://${location.host}/ws`);
        ws.onmessage = (e) => resolve(e.data);
        ws.onerror = () => resolve("websocket error");
      }),
  );
  expect(message).toBe("hello from upstream");

  // Its next full page load shows the announcement.
  await page.reload();
  await expect(page.getByRole("heading", { name: "Something new" })).toBeVisible();
});

test("doorman's cookies are not passed on to the app", async ({ page, context }) => {
  // Admin and gate share 127.0.0.1, so the browser sends the admin cookie to both.
  await loginInBrowser(page);
  await context.addCookies([
    { name: "doorman_vid", value: "0123456789abcdef0123456789abcdef", url: GATE },
    { name: "app_session", value: "keep-me", url: GATE },
  ]);
  await page.goto(GATE + "/api/echo");
  const cookie = JSON.parse(await page.locator("body").innerText()).headers.cookie;
  expect(cookie).toContain("app_session=keep-me");
  expect(cookie).not.toContain("doorman_admin");
  expect(cookie).not.toContain("doorman_vid");
});

test("another site cannot use the OK button to send visitors elsewhere", async ({ page, request }) => {
  // A page on another site that submits the OK form with a disguised redirect.
  const requested = [];
  page.on("request", (r) => requested.push(r.url()));
  await page.route("http://attacker.test/", (route) =>
    route.fulfill({
      contentType: "text/html",
      body: `<form id="f" method="post" action="${GATE}/__doorman/ack"><input name="next" value="/&#9;/evil.example/"></form>
             <script>document.getElementById("f").submit()</script>`,
    }),
  );
  const response = page.waitForResponse(GATE + "/__doorman/ack");
  await page.goto("http://attacker.test/");
  expect((await response).status()).toBe(403);
  expect(requested.some((u) => u.includes("evil.example"))).toBe(false);

  // The same disguised redirect from doorman's own page goes home instead.
  const own = await request.post(GATE + "/__doorman/ack", {
    form: { next: "/\t/evil.example/" },
    headers: { "Sec-Fetch-Site": "same-origin" },
    maxRedirects: 0,
  });
  expect(own.status()).toBe(303);
  expect(own.headers()["location"]).toBe("/");
});
