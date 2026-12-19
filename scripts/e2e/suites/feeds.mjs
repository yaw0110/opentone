// 订阅音源：设置 →「订阅」一节、订阅确认框、订阅来的插件只在内存里（不落盘、不停用/卸载）、刷新、新增网站要重新确认、取消订阅、手机宽度。
// 订阅服务器是本套件自己在随机端口起的 http 服务（sidecar 带 --plugin-allow-loopback，回环 http 才放行；真实使用要 https）。
// 重启后重新获取、退出时清缓存、订阅地址不出现在响应与日志里这些由 Go 测试覆盖（internal/api 的 feeds_test.go）。
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import { launch, runner, setMode, URL0, api, DATA, finish, sleep, overflowsX } from "../lib/harness.mjs";

const kind = process.argv[2] || "chromium";
const R = runner(kind);
await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
let { b, ctx, p } = await launch(kind);
const page = () => p;
const T = (id, title, fn) => R.test(id, title, fn, page);

const SECRET = "tok-e2e-7c1f9a";
const plugins_ = {}; // id -> source: what the subscription serves right now
const hits = [];
const server = http.createServer((req, res) => {
  hits.push(req.url);
  const m = req.url.match(/^\/feed\/[^/]+\/(.+)$/);
  if (!req.url.includes(SECRET) || !m) { res.writeHead(404); res.end("no"); return; }
  if (m[1] === "plugins.json") {
    const items = Object.keys(plugins_).map((id) => ({ name: id, url: `http://127.0.0.1:${server.address().port}/feed/${SECRET}/${id}.js` }));
    res.writeHead(200, { "content-type": "application/json" });
    res.end(JSON.stringify({ desc: "e2e 订阅", plugins: items }));
    return;
  }
  const id = m[1].replace(/\.js$/, "");
  if (!plugins_[id]) { res.writeHead(404); res.end("no"); return; }
  res.writeHead(200, { "content-type": "text/javascript" });
  res.end(plugins_[id]);
});
await new Promise((r) => server.listen(0, "127.0.0.1", r));
const FEED_URL = () => `http://127.0.0.1:${server.address().port}/feed/${SECRET}/plugins.json`;

function feedPlugin(id, version, hosts = "") {
  return `// ==OpenTonePlugin==
// @id          ${id}
// @name        订阅音源 ${id}
// @version     ${version}
// @api         1
// @author      OpenTone e2e
${hosts ? `// @hosts       ${hosts}\n` : ""}// @description 订阅来的假音源
// ==/OpenTonePlugin==
module.exports = {
  async search(q, page) {
    if (page > 1) return { songs: [], hasMore: false };
    return { songs: [{ id: "${id}-1", name: q + "（订阅${id}）", artist: "订阅歌手", duration: 30 }], hasMore: false };
  },
};
`;
}
const reset = () => {
  for (const k of Object.keys(plugins_)) delete plugins_[k];
  plugins_.feeda = feedPlugin("feeda", "1.0.0", "api.one.example");
  plugins_.feedb = feedPlugin("feedb", "1.0.0");
};
reset();

const section = () => p.locator('[data-testid="feed-section"]');
const block = () => p.locator('[data-testid="feed-block"]');
const dialog = () => p.locator('[data-testid="feed-dialog"]');
const plugins = async () => (await api("/api/plugins")).plugins;
const feeds = async () => (await api("/api/feeds")).feeds;
async function settingsPage() {
  await p.goto(URL0 + "#/settings");
  await setMode(p, "App");
  await section().waitFor({ timeout: 15000 });
  await sleep(600);
}
async function addFeed(url) {
  await section().getByTestId("feed-add").click();
  await section().getByTestId("feed-url").fill(url);
  await section().getByTestId("feed-url-submit").click();
}
async function waitFor(fn, ms = 10000) {
  const end = Date.now() + ms;
  for (;;) {
    const v = await fn();
    if (v) return v;
    if (Date.now() > end) return v;
    await sleep(150);
  }
}

await p.goto(URL0);
await sleep(1500);

await T("F00", "设置里有「订阅」一节：一个订阅都没有时是空的，有「添加订阅」", async ({ check, shot }) => {
  await settingsPage();
  check(await section().getByTestId("feed-add").isVisible(), "应有「添加订阅」");
  check((await block().count()) === 0, "还没有订阅块");
  check((await feeds()).length === 0 && (await plugins()).length === 0, "后端也没有订阅和插件");
  await shot("feeds-empty");
});

await T("F01", "不是 https 的地址（也不是本机）被拒，说明原因，不弹确认框", async ({ check }) => {
  await addFeed("http://example.com/feed.json");
  const err = section().getByTestId("feed-error");
  await err.waitFor({ timeout: 10000 });
  check(/https/.test(await err.innerText()), "应说必须是 https：" + (await err.innerText()));
  check((await dialog().count()) === 0, "不应弹确认框");
  await section().getByTestId("feed-url-cancel").click();
});

await T("F02", "确认框列出每个插件与要访问的网站、说明订阅只放内存；取消不订阅", async ({ check, shot }) => {
  await addFeed(FEED_URL());
  await dialog().waitFor({ timeout: 15000 });
  const t = await dialog().innerText();
  check(/订阅 127\.0\.0\.1/.test(t), "标题应写 host：" + t.slice(0, 80));
  check((await dialog().getByTestId("feed-dialog-plugin").count()) === 2, "应列出 2 个插件");
  check(t.includes("api.one.example"), "应列出 feeda 要访问的网站");
  check(t.includes("只放在内存里") && t.includes("每次启动都会重新获取"), "应说明订阅怎么保存");
  check(!t.includes("新增"), "第一次订阅不标「新增」");
  check(!t.includes(SECRET), "确认框里不应出现订阅地址");
  await shot("feeds-confirm");
  await dialog().getByTestId("feed-dialog-cancel").click();
  await sleep(500);
  check((await block().count()) === 0 && (await feeds()).length === 0 && (await plugins()).length === 0, "取消后什么也没装");
});

await T("F03", "确认后订阅成功：插件在内存里载入，行上标「订阅」，没有停用开关与卸载，也没有落盘", async ({ check, shot }) => {
  await addFeed(FEED_URL());
  await dialog().waitFor({ timeout: 15000 });
  await dialog().getByTestId("feed-dialog-confirm").click();
  await block().first().waitFor({ timeout: 15000 });
  check(await waitFor(async () => /已载入 2 个音源/.test(await block().first().innerText())), "应显示已载入 2 个音源：" + (await block().first().innerText()));
  const list = await plugins();
  check(list.length === 2 && list.every((x) => x.origin === "feed" && x.running && !x.sourceUrl), "两个插件都是订阅来的、在运行、没有来源地址：" + JSON.stringify(list.map((x) => [x.id, x.origin])));
  const dir = path.join(DATA || "", "plugins");
  let files = [];
  try { files = fs.readdirSync(dir).filter((f) => f.endsWith(".js")); } catch { /* no directory: nothing written */ }
  check(files.length === 0, "不应往 plugins 目录写文件：" + files.join(","));
  const rows = p.locator('[data-testid="plugin-row"][data-origin="feed"]');
  check((await rows.count()) === 2, "插件列表里应有 2 行订阅来的");
  check((await rows.first().getByTestId("plugin-feed-tag").innerText()).includes("订阅"), "行上应有「订阅」标签");
  check((await rows.first().getByRole("switch").count()) === 0, "订阅来的插件不应有启用开关");
  await rows.first().getByRole("button", { name: /的更多操作$/ }).click();
  check((await p.getByRole("menuitem", { name: "卸载" }).count()) === 0, "菜单里不应有「卸载」");
  await p.keyboard.press("Escape");
  const page_ = await p.evaluate(() => document.body.innerText + JSON.stringify({ ...localStorage }) + location.href);
  check(!page_.includes(SECRET), "订阅地址不应出现在页面、localStorage 或地址栏里");
  await shot("feeds-loaded");
});

await T("F04", "订阅来的音源能搜到歌，也出现在平台里", async ({ check }) => {
  await p.goto(URL0 + "#/search");
  const box = p.getByRole("textbox", { name: "搜索歌名、歌手、歌单…" });
  await box.fill("晴天");
  await box.press("Enter");
  // 两个订阅音源各出一首同名同歌手同时长的歌，搜索把它们合并成一条（「合并重复 1」），每个音源的分组计数都是 1
  const found = await waitFor(async () => {
    const t = (await p.locator("main").innerText()).replace(/\s+/g, " ");
    return /订阅音源 feeda 1/.test(t) && /订阅音源 feedb 1/.test(t) && t.includes("晴天（订阅");
  }, 15000);
  check(found, "应搜到订阅音源的歌：" + (await p.locator("main").innerText()).replace(/\n/g, " ").slice(0, 300));
  check((await api("/api/platforms")).filter((x) => x.plugin).length === 2, "平台列表里应有 2 个插件");
});

await T("F05", "刷新：订阅方更新了插件，点刷新后版本变了（没有下载安装）", async ({ check }) => {
  await settingsPage();
  plugins_.feedb = feedPlugin("feedb", "1.1.0");
  await block().first().getByTestId("feed-refresh").click();
  check(await waitFor(async () => (await plugins()).find((x) => x.id === "feedb")?.version === "1.1.0"), "feedb 应是 1.1.0");
  check((await block().first().getAttribute("data-state")) !== "error", "不应报错");
});

await T("F06", "订阅方给插件加了新网站：刷新后不载入、提示要确认；重新确认后标出新增并载入", async ({ check, shot }) => {
  plugins_.feeda = feedPlugin("feeda", "1.2.0", "api.one.example, evil.example");
  await block().first().getByTestId("feed-refresh").click();
  await block().first().getByTestId("feed-attention").waitFor({ timeout: 15000 });
  check(!(await plugins()).some((x) => x.id === "feeda"), "未确认的 feeda 不应在运行");
  check((await plugins()).some((x) => x.id === "feedb" && x.running), "没问题的 feedb 照常载入");
  await shot("feeds-attention");
  await block().first().getByTestId("feed-reconfirm").click();
  await dialog().waitFor({ timeout: 15000 });
  const t = await dialog().innerText();
  check(/重新确认订阅/.test(t), "标题应是重新确认：" + t.slice(0, 40));
  check((await dialog().locator(".fresh").innerText()).includes("evil.example"), "应标出新增的网站 evil.example");
  await shot("feeds-reconfirm");
  await dialog().getByTestId("feed-dialog-confirm").click();
  check(await waitFor(async () => (await plugins()).some((x) => x.id === "feeda" && x.running && x.version === "1.2.0")), "确认后 feeda 应载入 1.2.0");
});

await T("F07", "取消订阅：底部确认条确认后，订阅块与它的所有音源都没了", async ({ check }) => {
  await block().first().getByTestId("feed-remove").click();
  const bar = p.getByRole("alertdialog");
  await bar.waitFor();
  check(/会移除它提供的所有音源/.test(await bar.innerText()), "确认条应说明会移除所有音源");
  await bar.getByRole("button", { name: "取消订阅" }).click();
  check(await waitFor(async () => (await feeds()).length === 0 && (await plugins()).length === 0), "订阅与插件都应没了");
  check(await waitFor(async () => (await block().count()) === 0, 8000), "订阅块应消失：" + (await section().innerText()).replace(/\n/g, " ").slice(0, 200));
  check(!(await api("/api/platforms")).some((x) => x.plugin), "平台里不应再有插件");
});

await b.close();
({ b, ctx, p } = await launch(kind, { viewport: { width: 400, height: 860 }, ctx: { hasTouch: true, isMobile: kind !== "webkit" ? true : undefined } }));
p.on("pageerror", () => {});
await T("F08", "手机宽度：「订阅」一节不溢出，确认框是底部面板", async ({ check, shot }) => {
  reset();
  await p.goto(URL0 + "#/settings"); await sleep(1500);
  await section().waitFor();
  check(!(await overflowsX(p)), "设置页不应横向溢出");
  await addFeed(FEED_URL());
  await dialog().waitFor({ timeout: 15000 });
  await sleep(600);
  const box = await dialog().boundingBox();
  check(box && Math.abs(box.y + box.height - 860) < 4 && box.width >= 396, "确认框应贴底、满宽：" + JSON.stringify(box));
  check(!(await overflowsX(p)), "确认框打开时不应横向溢出");
  await shot("feeds-phone-confirm");
  await dialog().getByTestId("feed-dialog-confirm").click();
  await block().first().waitFor({ timeout: 15000 });
  await sleep(800);
  check(!(await overflowsX(p)), "订阅块不应横向溢出");
  await shot("feeds-phone-list");
  const id = (await feeds())[0].id;
  await api(`/api/feeds/${id}`, { method: "DELETE" });
});

await b.close();
server.close();
finish();
