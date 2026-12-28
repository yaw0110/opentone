// opentone:// 链接与剪贴板：链接只把地址送到应用已有的确认框（订阅 / 导入），不点确认什么也不装。
// 浏览器里没有系统把链接交过来，用页面上的同一道门 __otOpenUrl（platform.ts onOpenUrl）；系统登记与唤起在真机上验。
// 订阅清单与模型配置文件由本套件在随机端口起的 http 服务提供（sidecar 带 --plugin-allow-loopback）。
import http from "node:http";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { launch, runner, setMode, URL0, api, finish, sleep } from "../lib/harness.mjs";

const kind = process.argv[2] || "chromium";
const R = runner(kind);
await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
let { b, ctx, p } = await launch(kind);
const page = () => p;
const T = (id, title, fn) => R.test(id, title, fn, page);

const SIDECAR = process.env.OT_SIDECAR_BIN || path.join(process.env.E2E_WORK || "/tmp/opentone-e2e", "bin/opentone-sidecar");
const SECRET = "tok-e2e-link-51c2";
const KEY = "sk-e2e-link-key-0123456789";
const hits = [];
const plugin = (id) => `// ==OpenTonePlugin==
// @id          ${id}
// @name        链接音源 ${id}
// @version     1.0.0
// @api         1
// @author      OpenTone e2e
// @description 链接订阅来的假音源
// ==/OpenTonePlugin==
module.exports = { async search() { return { songs: [], hasMore: false }; } };
`;
const server = http.createServer((req, res) => {
  hits.push(req.url);
  const m = req.url.match(/^\/([a-z]+)\/[^/]+\/(.+)$/);
  if (!req.url.includes(SECRET) || !m) { res.writeHead(404); res.end("no"); return; }
  const port = server.address().port;
  if (m[2] === "plugins.json") {
    const ids = m[1] === "two" ? ["linkc"] : ["linka", "linkb"];
    res.writeHead(200, { "content-type": "application/json" });
    res.end(JSON.stringify({ desc: "e2e", plugins: ids.map((id) => ({ name: id, url: `http://127.0.0.1:${port}/${m[1]}/${SECRET}/${id}.js` })) }));
    return;
  }
  if (m[2] === "models.env") {
    res.writeHead(200, { "content-type": "text/plain" });
    res.end(`OPENAI_API_KEY=${KEY}\nOPENAI_BASE_URL=https://models.example.org/v1\nOPENAI_MODEL=link-model\n`);
    return;
  }
  res.writeHead(200, { "content-type": "text/javascript" });
  res.end(plugin(m[2].replace(/\.js$/, "")));
});
await new Promise((r) => server.listen(0, "127.0.0.1", r));
const base = () => `http://127.0.0.1:${server.address().port}`;
const FEED = () => `${base()}/one/${SECRET}/plugins.json`;
const FEED2 = () => `${base()}/two/${SECRET}/plugins.json`;
const ENV = () => `${base()}/cfg/${SECRET}/models.env`;
const link = (action, url) => `opentone://${action}?url=${encodeURIComponent(url)}`;

const feedDialog = () => p.locator('[data-testid="feed-dialog"]');
const importDialog = () => p.getByRole("dialog", { name: /^导入 / });
const feeds = async () => (await api("/api/feeds")).feeds;
const services = async () => (await api("/api/agent/config")).services ?? [];
const toastText = () => p.locator(".toasts").innerText().catch(() => "");
const open = (l) => p.evaluate((x) => window.__otOpenUrl(x), l);
async function waitFor(fn, ms = 10000) {
  const end = Date.now() + ms;
  for (;;) {
    const v = await fn();
    if (v || Date.now() > end) return v;
    await sleep(150);
  }
}
async function home() {
  await p.goto(URL0 + "#/search");
  await setMode(p, "App");
  await waitFor(() => p.evaluate(() => typeof window.__otOpenUrl === "function"));
  await sleep(800);
}

await home();

await T("K00", "订阅链接：不在设置页也直接弹订阅确认框；取消什么也不装", async ({ check, shot }) => {
  await open(link("subscribe", FEED()));
  await feedDialog().waitFor({ timeout: 15000 });
  const t = await feedDialog().innerText();
  check((await feedDialog().getByTestId("feed-dialog-plugin").count()) === 2, "应列出 2 个插件");
  check(!t.includes(SECRET), "确认框里不应出现订阅地址");
  check(!p.url().includes("settings"), "人还在原来的页面：" + p.url());
  await shot("links-subscribe");
  await feedDialog().getByTestId("feed-dialog-cancel").click();
  await sleep(500);
  check((await feeds()).length === 0, "取消后没有订阅");
});

await T("K01", "订阅链接：确认后订阅成功并提示载入了几个音源", async ({ check }) => {
  await open(link("subscribe", FEED()));
  await feedDialog().waitFor({ timeout: 15000 });
  await feedDialog().getByTestId("feed-dialog-confirm").click();
  check(await waitFor(async () => (await feeds()).length === 1), "应有 1 个订阅");
  check(await waitFor(async () => /已订阅，载入 2 个音源/.test(await toastText())), "应提示载入 2 个音源：" + (await toastText()));
  check(!(await toastText()).includes(SECRET), "提示里不应出现订阅地址");
});

await T("K02", "导入链接：弹导入确认框，列出模型服务；确认后保存，Key 不回到页面", async ({ check, shot }) => {
  const before = (await services()).length;
  await open(link("import", ENV()));
  const dlg = importDialog();
  await dlg.waitFor({ timeout: 15000 });
  const t = await dlg.innerText();
  check(/1 个模型/.test(t) && t.includes("models.example.org"), "应列出模型服务的主机：" + t.slice(0, 120));
  check(!t.includes(KEY), "确认框里不应出现 Key");
  await shot("links-import");
  await dlg.getByRole("button", { name: /^导入所选（\d+）$/ }).click();
  check(await waitFor(async () => (await services()).length === before + 1), "应多出 1 个模型服务");
  const svc = (await services()).find((s) => s.model === "link-model");
  check(svc && svc.hasKey, "保存了模型名并带 Key：" + JSON.stringify(svc));
  check(!JSON.stringify(await services()).includes(KEY), "接口不返回 Key");
  await importDialog().waitFor({ state: "detached", timeout: 5000 }); // 淡出完再往下
});

await T("K03", "组合链接 setup：先订阅确认框，确认后再弹导入确认框", async ({ check }) => {
  await open(`opentone://setup?subscribe=${encodeURIComponent(FEED2())}&import=${encodeURIComponent(ENV())}`);
  await feedDialog().waitFor({ timeout: 15000 });
  check((await importDialog().count()) === 0, "两个确认框不同时出现");
  await feedDialog().getByTestId("feed-dialog-confirm").click();
  await importDialog().waitFor({ timeout: 15000 });
  check((await feeds()).length === 2, "第二个订阅已加上");
  await importDialog().getByRole("button", { name: "关闭" }).click();
  check(await importDialog().waitFor({ state: "detached", timeout: 5000 }).then(() => true, () => false), "关掉导入确认框");
});

await T("K03b", "配置码：不联网弹导入确认框；整段聊天文字粘进导入控件也认得", async ({ check }) => {
  const n = hits.length;
  const env = (model) => `# 给小明\nOPENAI_API_KEY=${KEY}\nOPENAI_BASE_URL=https://inline.example.org/v1\nOPENAI_MODEL=${model}\n`;
  const code = (model) => execFileSync(SIDECAR, ["share", "-"], { input: env(model), stdio: ["pipe", "pipe", "ignore"] }).toString().split("\n")[0];
  check(/^OTC1_[\w-]+$/.test(code("x")), "share 打印配置码");
  await open(`opentone://setup?code=${code("inline-model")}`);
  await importDialog().waitFor({ timeout: 15000 });
  const t = await importDialog().innerText();
  check(t.includes("inline.example.org") && !t.includes(KEY), "列出服务主机，不显示 Key：" + t.slice(0, 160));
  await importDialog().getByRole("button", { name: /^导入所选（\d+）$/ }).click();
  check(await waitFor(async () => (await services()).some((s) => s.model === "inline-model" && s.hasKey)), "模型已保存并带 Key");
  await importDialog().waitFor({ state: "detached", timeout: 5000 });
  check(hits.length === n, "没有取任何文件");
  await p.goto(URL0 + "#/settings");
  const sec = p.locator('section[aria-labelledby="plugins-h"]');
  await sec.getByRole("button", { name: "添加音源" }).click();
  await p.getByRole("menuitem", { name: "粘贴文本" }).click();
  await sec.getByRole("textbox", { name: "粘贴配置文本" }).fill(`小明，用这条：${code("inline-two")} 就行`);
  await sec.locator('form.paste button[type="submit"]').click();
  await importDialog().waitFor({ timeout: 15000 });
  check((await importDialog().innerText()).includes("inline-two"), "粘贴的链接弹出同一个确认框");
  await importDialog().getByRole("button", { name: "关闭" }).click();
  await importDialog().waitFor({ state: "detached", timeout: 5000 });
});

await T("K04", "读不懂的链接、不认识的动作、不放行的地址：说明原因，不弹确认框，不联网", async ({ check }) => {
  const n = hits.length;
  await open("opentone://play?id=1");
  check(await waitFor(async () => /还不认识/.test(await toastText())), "不认识的动作应有提示：" + (await toastText()));
  await open("opentone://subscribe?url=file:///etc/passwd");
  check(await waitFor(async () => /不完整，打不开/.test(await toastText())), "坏地址应有提示");
  await open(link("subscribe", "http://example.com/x/plugins.json"));
  check(await waitFor(async () => /没能订阅 example\.com.*https/.test(await toastText())), "非 https 被后端拒绝并说明：" + (await toastText()));
  await open(link("subscribe", "https://10.0.0.1/x/plugins.json"));
  check(await waitFor(async () => /没能订阅 10\.0\.0\.1/.test(await toastText())), "内网地址被拒：" + (await toastText()));
  check((await feedDialog().count()) === 0 && (await importDialog().count()) === 0, "都不弹确认框");
  check(hits.length === n, "没有碰订阅服务器");
  check((await feeds()).length === 2, "订阅数没变");
});

await T("K05", "首次启动引导开着时点链接：确认框盖在引导上面，能点", async ({ check, shot }) => {
  await p.goto(URL0 + "#/settings");
  await setMode(p, "App");
  const reopen = p.getByRole("button", { name: "重新打开首次启动引导" });
  await reopen.waitFor({ timeout: 15000 });
  await reopen.click();
  const guide = p.getByRole("dialog", { name: "欢迎使用 OpenTone" });
  await guide.waitFor({ timeout: 10000 });
  for (const f of await feeds()) await api(`/api/feeds/${f.id}`, { method: "DELETE" });
  await open(link("subscribe", FEED()));
  await feedDialog().waitFor({ timeout: 15000 });
  await shot("links-over-welcome");
  await feedDialog().getByTestId("feed-dialog-confirm").click({ timeout: 5000 });
  check(await waitFor(async () => (await feeds()).length === 1), "在引导之上确认，订阅成功");
  check(await guide.isVisible(), "引导还在，没有被链接关掉");
  await guide.getByRole("button", { name: "进入", exact: true }).click();
});

if (kind === "chromium") {
  await ctx.grantPermissions(["clipboard-read", "clipboard-write"], { origin: new URL(URL0).origin });
  const copy = async (text) => {
    await p.evaluate((t) => navigator.clipboard.writeText(t), text);
    await sleep(1200); // 回到前台的事件 1 秒内只算一次
    await p.evaluate(() => window.dispatchEvent(new Event("focus")));
  };
  const offer = () => p.locator(".toast").filter({ hasText: "剪贴板里有一个 OpenTone" });

  await T("K06", "剪贴板里是没订阅过的订阅地址：回到前台提示一次，点「订阅」之前不联网", async ({ check, shot }) => {
    await home();
    for (const f of await feeds()) await api(`/api/feeds/${f.id}`, { method: "DELETE" });
    await p.reload();
    await home();
    const n = hits.length;
    await copy(link("subscribe", FEED2())); // 裸地址只认 https（单元测试覆盖）；回环上的清单用链接形式
    await offer().waitFor({ timeout: 10000 });
    const t = await offer().innerText();
    check(/音源订阅链接（127\.0\.0\.1:\d+）/.test(t) && !t.includes(SECRET), "提示只写主机，不写地址：" + t);
    check(hits.length === n, "提示出现时还没有联网");
    await shot("links-clipboard");
    await offer().getByRole("button", { name: "订阅" }).click();
    await feedDialog().waitFor({ timeout: 15000 });
    await feedDialog().getByTestId("feed-dialog-confirm").click();
    check(await waitFor(async () => (await feeds()).length === 1), "订阅成功");
  });

  await T("K07", "同一内容不再提示；别的内容不提示；设置里关掉后不提示", async ({ check }) => {
    await p.reload();
    await home();
    await copy(link("subscribe", FEED2()));
    await sleep(1500);
    check((await offer().count()) === 0, "提示过的内容不再提示");
    await copy("https://example.com/just-a-page");
    await sleep(1000);
    check((await offer().count()) === 0, "普通网址不提示");
    await p.goto(URL0 + "#/settings");
    const sw = p.getByTestId("clipboard-links");
    await sw.waitFor({ timeout: 15000 });
    check(await sw.isChecked(), "开关默认开");
    await sw.uncheck();
    await sleep(500);
    check((await api("/api/state/clipboard_links")) === false, "开关写进 kv");
    await copy(link("import", ENV()));
    await sleep(1500);
    check((await offer().count()) === 0, "关掉后不提示");
    await sw.check();
    await copy(link("import", ENV()) + "&again=1");
    await offer().waitFor({ timeout: 10000 });
    check(/配置链接/.test(await offer().innerText()), "打开后，导入链接提示为「配置链接」：" + (await offer().innerText()));
  });
}

await T("K99", "全程没有未捕获的页面异常", async ({ check }) => check(p.errors.length === 0, "页面异常：" + p.errors.join(" | ")));
await sleep(300);
server.close();
await b.close();
finish();
