// README 截图（不是测试）：生产构建的前端 + 真实 sidecar + 真实音源插件 + 真模型，全部在隔离的临时数据里。
// 用法（需要真模型的环境变量，见 README「真模型套件」；SHOTS_PLUGINS 是要装的插件文件，冒号分隔）：
//   OT_KEY=… OT_UPSTREAM=… OT_MODEL=… SHOTS_PLUGINS=/path/a.js E2E_SHOTS_OUT=docs/images \
//   scripts/e2e/run.sh --browser chromium shots
// SCENES=search,agent 只跑指定的几幕（真模型每次说法不同，不满意的幕可以单独重拍）。
import path from "node:path";
import fs from "node:fs";
import { launchBrowser, URL0, API, TOKEN, api, sleep, SHOTS, finish, check, info } from "../lib/harness.mjs";

if (!process.env.OT_KEY) { console.log("SKIP shots：没有设置 OT_KEY（需要真模型）"); process.exit(0); }
const OUT = path.resolve(process.env.E2E_SHOTS_OUT || path.join(SHOTS, "readme"));
fs.mkdirSync(OUT, { recursive: true });
const WANT = process.env.SCENES ? new Set(process.env.SCENES.split(",")) : null;
const QUERY = process.env.SHOTS_QUERY || "electronic";

for (const f of (process.env.SHOTS_PLUGINS || "").split(":").filter(Boolean)) {
  const pv = await api("/api/plugins/inspect", { method: "POST", body: JSON.stringify({ text: fs.readFileSync(f, "utf8") }) });
  const r = await api("/api/plugins", { method: "POST", body: JSON.stringify({ stageId: pv.stageId }) });
  info("装了插件 " + f + " → " + JSON.stringify(r).slice(0, 80));
}

const b = await launchBrowser("chromium");
async function scene(name, opts, fn) {
  if (WANT && !WANT.has(name)) return;
  await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
  const ctx = await b.newContext({ viewport: opts.viewport, deviceScaleFactor: opts.dpr || 2, colorScheme: opts.scheme || "light", locale: "zh-CN" });
  // 生产构建的页面只从 Tauri 拿 sidecar 地址：注入一个最小的假 __TAURI_INTERNALS__（同 prod 套件）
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
  p.errors = [];
  p.on("pageerror", (e) => p.errors.push(String(e)));
  try {
    await p.goto(URL0);
    await sleep(2000);
    await p.addStyleTag({ content: ".toasts{display:none !important}" }); // 提示条会挡住内容
    await fn(p, async (file, target) => {
      await sleep(600);
      await (target || p).screenshot({ path: path.join(OUT, file) });
      info("截图 " + file);
    });
    check(p.errors.length === 0, name + " 无页面异常 " + p.errors.join(" | "));
  } catch (e) {
    check(false, name + " 失败：" + String(e.stack || e).split("\n").slice(0, 3).join(" | "));
    try { await p.screenshot({ path: path.join(OUT, "_FAIL-" + name + ".png") }); } catch {}
  }
  await ctx.close();
}

const DESKTOP = { width: 1280, height: 800 };
const PHONE = { width: 390, height: 844 };
const search = async (p, q) => {
  const box = p.getByRole("textbox", { name: "搜索歌名、歌手、歌单…" });
  await box.fill(q);
  await box.press("Enter");
  await p.locator("main .songs .row").first().waitFor({ timeout: 45000 });
  await sleep(4000); // 封面
};
const playFirst = async (p) => {
  await p.locator("main .songs .row").first().dblclick();
  await sleep(5000);
};
const agentMode = async (p) => {
  const r = p.getByRole("radio", { name: "Agent", exact: true });
  if (await r.count()) await r.click();
  await sleep(1500);
};
/** 发一句话，等回合结束；遇到审批卡就先停下来给 onApproval 一个机会（截图），再点「允许」。 */
async function say(p, text, { onApproval, ms = 240000 } = {}) {
  const box = p.getByRole("textbox", { name: "消息" });
  await box.fill(text);
  await box.press("Enter");
  const t0 = Date.now();
  let approved = false;
  while (Date.now() - t0 < ms) {
    const allow = p.getByRole("button", { name: /允许/ }).first();
    if (await allow.count() && await allow.isEnabled().catch(() => false)) {
      if (onApproval && !approved) await onApproval(p);
      approved = true;
      await allow.click();
      await sleep(1500);
    }
    const running = await p.getByRole("button", { name: "停止" }).count();
    if (!running && Date.now() - t0 > 4000) break;
    await sleep(800);
  }
  await sleep(2500);
}

await scene("search", { viewport: DESKTOP }, async (p, shot) => {
  await search(p, QUERY);
  await playFirst(p);
  await shot("search-light.png");
});
await scene("search-dark", { viewport: DESKTOP, scheme: "dark" }, async (p, shot) => {
  await search(p, QUERY);
  await playFirst(p);
  await shot("search-dark.png");
});
await scene("sources", { viewport: DESKTOP }, async (p, shot) => {
  await p.goto(URL0 + "#/settings");
  await sleep(2000);
  // 只截「音源」这一块：设置页下面的下载目录会露出临时目录的路径
  const sec = p.locator("main section").filter({ has: p.getByRole("heading", { name: "音源", exact: true }) }).first();
  await shot("sources-light.png", sec);
});
const newChat = async (p) => {
  await p.getByRole("button", { name: /新对话/ }).first().click().catch(() => {});
  await sleep(1000);
};
const scrollTop = (p) => p.evaluate(() => { const e = document.querySelector("[data-chat-scroll]"); if (e) e.scrollTop = 0; });
const scrollBottom = (p) => p.evaluate(() => { const e = document.querySelector("[data-chat-scroll]"); if (e) e.scrollTop = e.scrollHeight; });
await scene("agent", { viewport: DESKTOP }, async (p, shot) => {
  await agentMode(p);
  await newChat(p);
  await say(p, "帮我找几首适合夜跑的电子音乐，节奏稳一点，别太吵");
  await scrollTop(p);
  await shot("agent-find.png");
  await say(p, "把这几首存成歌单「夜跑」", { onApproval: async () => { await scrollBottom(p); await sleep(700); await shot("agent-approval.png"); } });
  await scrollBottom(p);
  await shot("agent-done.png");
  await p.getByRole("tab", { name: "歌单" }).first().click().catch(() => {});
  await sleep(1500);
  await shot("agent-playlist.png");
});
await scene("agent-dark", { viewport: DESKTOP, scheme: "dark" }, async (p, shot) => {
  await agentMode(p);
  await newChat(p);
  await say(p, "我想听点安静的、适合写代码的纯音乐，挑五首放进播放队列");
  await scrollBottom(p);
  await shot("agent-dark.png");
});
await scene("phone", { viewport: PHONE, dpr: 3 }, async (p, shot) => {
  await search(p, QUERY);
  await shot("phone-search.png");
});
await scene("phone-agent", { viewport: PHONE, dpr: 3, scheme: "dark" }, async (p, shot) => {
  await p.getByRole("button", { name: "打开导航" }).click();
  await sleep(700);
  await p.getByText("新对话", { exact: true }).first().click();
  await sleep(1500);
  await say(p, "给我找三首下雨天听的歌");
  await shot("phone-agent-dark.png");
});
await b.close();
finish();
