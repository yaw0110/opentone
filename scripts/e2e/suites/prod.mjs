// 生产构建检查：浏览器里打开「已构建」的前端，用假的 Tauri invoke 指向临时 sidecar，
// 逐页打开、搜索、榜单追加队列、Agent 卡片。由 `run.sh prod` 先构建前端并用 vite preview 开在 1420。
import { URL0, SHOTS, API, TOKEN, sleep, check, finish, launchBrowser } from "../lib/harness.mjs";

const b = await launchBrowser();
const ctx = await b.newContext({ viewport: { width: 1280, height: 800 } });
await ctx.addInitScript(([url, token]) => {
  const cbs = {}; let n = 1;
  window.__TAURI_INTERNALS__ = {
    invoke: async (cmd) => (cmd === "sidecar_info" ? { url, token } : null),
    transformCallback: (cb) => { const id = n++; cbs[id] = cb; return id; },
    unregisterCallback: (id) => { delete cbs[id]; },
    metadata: { currentWindow: { label: "main" }, currentWebview: { label: "main", windowLabel: "main" } },
    convertFileSrc: (p) => p,
  };
  window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener: () => {} };
}, [API, TOKEN]);
const p = await ctx.newPage();
const errs = []; p.on("pageerror", (e) => errs.push(String(e).slice(0, 160)));
// 不算失败的：离开页面时被中止的请求（流式搜索、SSE）；封面代理 /api/cover（上游图超过 5 MB 上限时 sidecar
// 故意返回 502，Chrome 报 ERR_BLOCKED_BY_ORB）。其余（连接被拒、CORS 被拦等）才算。
const failedReq = [];
p.on("requestfailed", (r) => {
  if (!r.url().startsWith(API) || r.url().startsWith(API + "/api/cover")) return;
  const why = r.failure()?.errorText || "";
  if (/ERR_ABORTED|cancel|abort/i.test(why)) return;
  failedReq.push(`${r.url().slice(API.length).split("?")[0]} [${why}]`);
});
await p.goto(URL0); await sleep(3000);
const app = p.getByRole("radio", { name: "App", exact: true });
if (await app.count() && !(await app.isChecked())) { await app.click(); await sleep(1000); }
const routes = [["search", "#/search"], ["discover-playlists", "#/playlists"], ["toplist", "#/toplist"], ["library", "#/library"], ["recent", "#/recent"], ["downloads", "#/downloads"], ["source-maps", "#/source-maps"], ["settings", "#/settings"]];
for (const [name, hash] of routes) {
  const before = errs.length;
  await p.goto(URL0 + hash); await sleep(2500);
  const txt = (await p.locator("body").innerText()).length;
  check(errs.length === before && txt > 50, `${name}：页面打开、无脚本错误（文字 ${txt}）`);
  await p.screenshot({ path: `${SHOTS}/${name}.png` });
}
// search really returns songs through the sidecar
await p.goto(URL0 + "#/search"); await sleep(800);
const box = p.getByRole("textbox", { name: "搜索歌名、歌手、歌单…" });
await box.fill("晴天"); await box.press("Enter");
await p.locator("main .songs .row").first().waitFor({ timeout: 30000 }).catch(() => {});
check(await p.locator("main .songs .row").count() > 0, "搜索：sidecar 返回结果");
// toplist append + queue groups
await p.goto(URL0 + "#/toplist");
await p.locator("main .songs .row").first().waitFor({ timeout: 30000 }).catch(() => {});
await p.getByRole("button", { name: "追加到播放队列" }).click().catch(() => {}); await sleep(800);
await p.getByRole("button", { name: "播放队列", exact: true }).first().click().catch(() => {}); await sleep(800);
check(await p.locator(".gh").count() >= 1 || await p.getByRole("dialog", { name: "播放队列" }).locator("li").count() > 0, "榜单追加后队列有分组");
await p.screenshot({ path: `${SHOTS}/queue.png` });
await p.keyboard.press("Escape");
// Agent mode with the fake model: card with suggested actions
const ag = p.getByRole("radio", { name: "Agent", exact: true });
await ag.click().catch(() => {}); await sleep(1200);
await p.getByRole("button", { name: /新对话/ }).first().click().catch(() => {}); await sleep(500);
const msg = p.getByRole("textbox", { name: "消息" });
await msg.fill("卡片任务"); await msg.press("Enter");
for (let i = 0; i < 120 && !(await p.getByText("给你列好了").count()); i++) await sleep(300);
check(await p.getByRole("group", { name: "助手的建议操作" }).count() === 1, "Agent：歌曲卡片与建议操作显示");
await p.screenshot({ path: `${SHOTS}/agent.png` });
check(errs.length === 0, `全程无脚本错误 ${errs.join(" | ")}`);
check(failedReq.length === 0, `没有失败的 sidecar 请求 ${failedReq.slice(0, 5).join(" ")}`);
await b.close();
finish();
