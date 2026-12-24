// 检查更新：sidecar 的 --update-url 指到假服务器（fake/model.mjs 的 /update/latest，run.sh 给），不联网。
// 套件经 /update/set 设定「最新版本」；前端启动 8 秒后问一次 sidecar（UPDATE_FIRST_MS），是否到期、是否算新版本由 sidecar 定。
// 环境：S_MODEL=none、S_SOURCES=0。
import { launch, runner, URL0, api, apiRaw, FAKE_PORT, finish } from "../lib/harness.mjs";

const kind = process.argv[2] || "chromium";
const R = runner(kind);
const FAKE = `http://127.0.0.1:${FAKE_PORT}`;
const setLatest = (tag) => fetch(`${FAKE}/update/set`, { method: "POST", body: JSON.stringify(tag ? { tag } : {}) });
const hits = async () => (await (await fetch(`${FAKE}/update/hits`)).json()).hits;

let { b, ctx, p } = await launch(kind);
// openExternal 在浏览器里落到 window.open：记下要打开的地址，不真开新页
await ctx.addInitScript(() => {
  window.__opened = [];
  window.open = (u) => {
    window.__opened.push(String(u));
    return null;
  };
});
const toastWith = (re) => p.locator(".toast, [role=status], [role=alert]").filter({ hasText: re }).first();

await setLatest("v99.0.0");

await R.test("U01", "有新版本：启动后弹提示，三个选择；点「下载安装包」打开本平台的包", async ({ check, shot }) => {
  await p.goto(URL0);
  const t = toastWith(/99\.0\.0 已发布/);
  await t.waitFor({ timeout: 20000 }).catch(() => {});
  check(await t.isVisible().catch(() => false), "启动后应弹出「OpenTone 99.0.0 已发布」");
  for (const name of ["下载安装包", "更新内容", "跳过这个版本"]) {
    check(await t.getByRole("button", { name }).isVisible().catch(() => false), "提示里应有「" + name + "」");
  }
  check((await hits()) === 1, "只问了一次假 GitHub：" + (await hits()));
  await shot("toast");
  await t.getByRole("button", { name: "下载安装包" }).click();
  await p.waitForTimeout(500);
  const opened = await p.evaluate(() => window.__opened);
  check(opened.length === 1 && /OpenTone_99\.0\.0_aarch64\.dmg$/.test(opened[0]), "应打开 Mac 的 dmg：" + opened.join(","));
  const gone = await toastWith(/99\.0\.0 已发布/).waitFor({ state: "hidden", timeout: 3000 }).then(() => true, () => false);
  check(gone, "点了之后提示收起");
}, () => p);

await R.test("U02", "关掉后下次启动再提醒（不重复问 GitHub）；「更新内容」到设置；跳过这个版本", async ({ check, shot }) => {
  await p.reload();
  const t = toastWith(/99\.0\.0 已发布/);
  await t.waitFor({ timeout: 20000 }).catch(() => {});
  check(await t.isVisible().catch(() => false), "重开后仍提醒（没有跳过）");
  check((await hits()) === 1, "一周内不再问 GitHub：" + (await hits()));
  await t.getByRole("button", { name: "更新内容" }).click();
  await p.waitForURL(/\/settings#update/, { timeout: 5000 }).catch(() => {});
  const sec = p.locator("#update");
  await sec.getByText("新版本 99.0.0").waitFor({ timeout: 5000 }).catch(() => {});
  check(await sec.getByText("新版本 99.0.0").isVisible().catch(() => false), "设置「版本与更新」显示新版本");
  check(await sec.getByText("E2E 更新说明").isVisible().catch(() => false), "显示更新说明");
  check(await sec.getByText(/拖到「应用程序」/).isVisible().catch(() => false), "说明怎么替换旧版");
  const inView = await sec.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return r.top < window.innerHeight && r.bottom > 0;
  });
  check(inView, "页面滚到了「版本与更新」");
  await p.waitForTimeout(800);
  await shot("settings-new");
  await sec.getByRole("button", { name: "跳过这个版本" }).click();
  await sec.getByRole("button", { name: "不再跳过" }).waitFor({ timeout: 5000 }).catch(() => {});
  check(await sec.getByText("已跳过").isVisible().catch(() => false), "标为已跳过");
  const st = await api("/api/update");
  check(st.skipped === "99.0.0" && st.notify === false && st.available === true, "sidecar 记下跳过：" + JSON.stringify(st));
}, () => p);

await R.test("U03", "跳过的版本不再提醒；手动检查更新看到更新的版本，但不弹提示", async ({ check }) => {
  await p.goto(URL0);
  await p.waitForTimeout(11000);
  check(!(await toastWith(/已发布/).isVisible().catch(() => false)), "跳过的版本启动后不再提醒");
  await setLatest("v99.0.1");
  await p.goto(URL0 + "#/settings");
  const sec = p.locator("#update");
  await sec.getByRole("button", { name: "检查更新" }).click();
  await sec.getByText("新版本 99.0.1").waitFor({ timeout: 8000 }).catch(() => {});
  check(await sec.getByText("新版本 99.0.1").isVisible().catch(() => false), "手动检查看到 99.0.1");
  check(await sec.getByRole("button", { name: "跳过这个版本" }).isVisible().catch(() => false), "比跳过的更新，可以再跳过");
  check(!(await toastWith(/已发布/).isVisible().catch(() => false)), "手动检查的结果只在设置页显示");
}, () => p);

await R.test("U04", "关掉自动检查写进 config；检查失败时说原因，已知的新版本仍在", async ({ check, shot }) => {
  const sec = p.locator("#update");
  await sec.getByTestId("update-auto").uncheck();
  await p.waitForTimeout(600);
  const cfg = await api("/api/config");
  check(cfg.checkUpdates === false, "config checkUpdates=false：" + cfg.checkUpdates);
  const before = await hits();
  const r = await apiRaw("/api/update/check", { method: "POST", body: "{}" });
  check(r.ok && (await hits()) === before, "自动检查关了，定时检查不问 GitHub");
  await setLatest(null);
  await sec.getByRole("button", { name: "检查更新" }).click();
  await sec.getByTestId("update-error").waitFor({ timeout: 8000 }).catch(() => {});
  const err = await sec.getByTestId("update-error").innerText().catch(() => "");
  check(/还没有找到已发布的版本/.test(err), "说明失败原因：" + err);
  check(await sec.getByText("新版本 99.0.1").isVisible().catch(() => false), "上次查到的新版本仍显示");
  await shot("settings-error");
  check(p.errors.length === 0, "页面无未捕获异常：" + p.errors.join(" | "));
}, () => p);

await b.close();
await finish();
