// 仅用于隔离来宾。按 SSH 核验的证书公钥放行自签名 HTTPS。
const { chromium } = require("playwright");
const { X509Certificate, createHash } = require("node:crypto");
const { readFileSync } = require("node:fs");
const assert = require("node:assert/strict");
const origin = process.env.QISHU_VM;
const url = new URL(origin);
const cert = new X509Certificate(readFileSync("local/test/vm-cert.pem"));
assert(
  url.protocol === "https:" &&
    url.origin === origin &&
    cert.checkIP(url.hostname),
);
const key = cert.publicKey.export({ type: "spki", format: "der" });
const pin = createHash("sha256").update(key).digest("base64");
const routes = [
  ...readFileSync("web/src/navigation.ts", "utf8").matchAll(
    /entry\("[^"]*", "[^"]+", "([^"]+)"/g,
  ),
].map((m) => m[1]);
assert(routes.length > 0);

async function run(browser) {
  const page = await browser.newPage({
    viewport: { width: 1440, height: 900 },
  });
  page.setDefaultTimeout(10000);
  await page.route("**/*", (route) =>
    new URL(route.request().url()).origin === origin
      ? route.continue()
      : route.abort(),
  );
  await page.goto(origin);
  await page.locator("[autocomplete=username]").fill("admin");
  await page
    .locator("[autocomplete=current-password]")
    .fill(readFileSync("local/test/admin.password", "utf8").trim());
  const login = page.waitForResponse(
    (r) =>
      r.url() === origin + "/api/session" && r.request().method() === "POST",
  );
  await page.locator("[type=submit]").click();
  assert.equal((await login).status(), 200);
  await page
    .locator("main [autocomplete=username]")
    .waitFor({ state: "detached" });
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.name));
  page.on("response", (r) => {
    if (r.status() >= 400)
      errors.push(new URL(r.url()).pathname + "=" + r.status());
  });
  if (process.argv[2] === "offline") {
    const lost = page.getByText(/实时连接已断开|Live connection lost/);
    // 已有连接在浏览器离线时可能继续接收数据，先中断新页面的订阅。
    let block = true,
      aborted = 0;
    await page.route(
      (u) => u.origin === origin && u.pathname === "/api/events",
      (route) => {
        if (!block) return route.continue();
        aborted++;
        return route.abort("internetdisconnected");
      },
    );
    await page.goto(origin + "/network");
    try {
      await lost.waitFor({ timeout: 15000 });
      await page.context().setOffline(true);
      await page.waitForTimeout(3500);
      assert(await lost.isVisible());
    } finally {
      block = false;
      await page.context().setOffline(false);
    }
    assert(aborted > 0);
    await lost.waitFor({ state: "hidden", timeout: 20000 });
    assert.equal(new URL(page.url()).pathname, "/network");
    await page.locator(".account > button").click();
    await page.getByRole("button", { name: /^(Sign out|退出)$/ }).click();
    await page.locator("[autocomplete=username]").waitFor();
    assert.deepEqual(errors, []);
    console.log("offline reconnect ok");
    return;
  }
  if (process.argv[2] === "accounts") {
    await page.goto(origin + "/accounts");
    const name = "qa" + require("node:crypto").randomBytes(6).toString("hex");
    const row = page.locator("tr").filter({ hasText: name });
    const form = page.locator(".el-dialog form:visible");
    async function submit() {
      const saved = page.waitForResponse(
        (r) =>
          r.url() === origin + "/api/accounts" &&
          r.request().method() === "POST",
      );
      await form.locator("[type=submit]").click();
      assert.equal((await saved).status(), 200);
      await form.waitFor({ state: "hidden" });
    }
    await page.locator(".account-tools button.el-button--primary").click();
    await form.locator("input[autocomplete=off]").fill(name);
    await form
      .locator("input[type=password]")
      .fill(require("node:crypto").randomBytes(20).toString("hex"));
    await submit();
    await row.waitFor();
    for (const index of [1, 1, 2]) {
      await row.locator(".row-actions button").nth(index).click();
      await form.locator("input[type=checkbox]").check();
      await submit();
      if (index === 1) await row.locator("td").nth(2).waitFor();
    }
    await row.waitFor({ state: "detached" });
    assert.deepEqual(errors, []);
    console.log("reader lifecycle ok");
    await page.locator(".account > button").click();
    await page.getByRole("button", { name: /^(Sign out|退出)$/ }).click();
    await page.locator("[autocomplete=username]").waitFor();
    return;
  }
  const observing = process.argv[2] === "observe";
  for (const locale of ["zh-CN", "en"]) {
    await page.evaluate((lang) => {
      localStorage.setItem("locale", lang);
      localStorage.setItem("theme", lang === "en" ? "dark" : "light");
    }, locale);
    for (const path of routes) {
      await page.goto(origin + path);
      await page.waitForFunction(
        () => document.querySelector("main")?.innerText.trim().length > 0,
      );
      await page.locator(".account > button").waitFor();
      await page.waitForTimeout(700);
      await page.locator(".account > button").click();
      await page
        .getByRole("button", {
          name: locale === "en" ? "Sign out" : "退出",
          exact: true,
        })
        .waitFor();
      await page.keyboard.press("Escape");
      if (observing) {
        await page.getByText(/只读观察模式|Read-only observation/).waitFor();
        if (
          ["/power", "/files", "/settings", "/accounts", "/password"].includes(
            path,
          )
        )
          await page
            .getByText(/观察模式下无法使用|unavailable in observation mode/)
            .waitFor();
      }
      const state = await page.evaluate(() => ({
        path: location.pathname,
        dark: document.documentElement.classList.contains("dark"),
        size: document.querySelector("main").innerText.trim().length,
        overflow: document.documentElement.scrollWidth > innerWidth,
      }));
      const ok =
        state.path === path &&
        state.dark === (locale === "en") &&
        state.size > 0 &&
        !state.overflow &&
        !errors.length;
      console.log(
        locale,
        path,
        ok ? "pass" : "fail",
        JSON.stringify(state),
        errors.splice(0),
      );
      if (!ok) process.exitCode = 1;
    }
  }
  await page.locator(".account > button").click();
  await page.getByRole("button", { name: "Sign out", exact: true }).click();
  await page.locator("[autocomplete=username]").waitFor();
}
(async () => {
  const browser = await chromium.launch({
    executablePath: process.env.CHROMIUM_PATH,
    args: ["--no-proxy-server", "--ignore-certificate-errors-spki-list=" + pin],
  });
  try {
    await run(browser);
  } finally {
    await browser.close();
  }
})();
