import { launch, runner, setMode, URL0, api, finish } from "../lib/harness.mjs";
const kind = process.argv[2] || "chromium";
const R = runner(kind);
await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
let { b, ctx, p } = await launch(kind, { viewport: { width: 400, height: 860 }, ctx: { hasTouch: true, isMobile: kind !== "webkit" ? true : undefined } });
const page = () => p;
const T = (id, title, fn) => R.test(id, title, fn, page);
await p.goto(URL0); await p.waitForTimeout(1500);

/** The drawer's x: 0 when out, negative when in. */
const drawerX = () => p.evaluate(() => Math.round(document.querySelector(".phone-drawer").getBoundingClientRect().left));
const drawerOut = async () => (await drawerX()) >= 0;

await T("C01", "手机 App：没有底部标签栏，菜单按钮打开左侧抽屉，抽屉里导航", async ({ check, shot }) => {
  await p.goto(URL0 + "#/search"); await p.waitForTimeout(1000);
  const nav = await p.evaluate(() => [...document.querySelectorAll("nav")].filter((e) => { const r = e.getBoundingClientRect(); return r.height > 0 && r.top > 600 && getComputedStyle(e).display !== "none"; }).map((e) => e.innerText));
  check(nav.length === 0, "不应再有底部标签栏：" + JSON.stringify(nav));
  const head = await p.evaluate(() => { const h = document.querySelector("main .page-head"); const r = h.getBoundingClientRect(); return { top: Math.round(r.top), h: Math.round(r.height), pos: getComputedStyle(h).position, t: h.innerText }; });
  check(head.top === 0 && head.pos === "sticky" && head.h >= 52, "页头应粘顶且至少 52px：" + JSON.stringify(head));
  check(/搜索/.test(head.t), "搜索页页头应有标题「搜索」");
  const menu = p.getByRole("button", { name: "打开导航" });
  check(await menu.isVisible(), "页头左侧应有菜单按钮");
  check(!(await drawerOut()), "抽屉起初收着");
  await menu.click(); await p.waitForTimeout(500);
  check(await drawerOut(), `点菜单后抽屉应拉出 x=${await drawerX()}`);
  const dw = await p.locator(".phone-drawer").boundingBox();
  check(dw && dw.width <= 344 && dw.width >= 300, `抽屉宽 min(88vw,344px)：${dw && dw.width}`);
  const items = await p.locator(".phone-drawer").innerText();
  check(["搜索", "发现", "我的", "下载", "新对话", "我的歌单", "设置"].every((w) => items.includes(w)), "抽屉应含主入口、Agent 与歌单分组、设置：" + items.replace(/\n/g, " "));
  await shot("drawer");
  await p.locator(".phone-drawer").getByText("发现", { exact: true }).click(); await p.waitForTimeout(800);
  check(p.url().includes("#/playlists"), "点「发现」应跳到发现页：" + p.url());
  check(!(await drawerOut()), "选了以后抽屉收起");
  // Discover's tabs are its head: pills beside the menu button.
  const tabs = await p.evaluate(() => { const t = document.querySelector("main .tab-row"); const r = t.getBoundingClientRect(); return { top: Math.round(r.top), pos: getComputedStyle(t).position }; });
  check(tabs.top === 0 && tabs.pos === "sticky", "发现页的分区标签应作为页头粘顶：" + JSON.stringify(tabs));
  const ov = await p.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  check(ov <= 0, `页面不应横向溢出 ${ov}px`);
  await shot("discover");
  await p.goto(URL0 + "#/search"); await p.waitForTimeout(600);
});

await T("C02", "手机搜索：平台行单行横向滚动、「更多」走底部面板", async ({ check, shot }) => {
  const box = p.getByRole("textbox", { name: "搜索歌名、歌手、歌单…" });
  await box.fill("晴天"); await box.press("Enter");
  await p.locator("main .songs .row").first().waitFor({ timeout: 30000 }); await p.waitForTimeout(3000);
  const info = await p.evaluate(() => {
    const g = document.querySelector('[aria-label="搜索这些平台"]');
    const tops = [...g.querySelectorAll("button")].map((x) => Math.round(x.getBoundingClientRect().top));
    let sc = g; while (sc && !(sc.scrollWidth > sc.clientWidth + 2)) sc = sc.parentElement;
    return { lines: new Set(tops).size, scrollable: !!sc && sc !== document.documentElement && sc !== document.body };
  });
  check(info.lines === 1, `平台胶囊应单行，实际 ${info.lines}`);
  check(info.scrollable, "平台行应可横向滚动");
  await shot("search");
  const row = p.locator("main .songs .row").first();
  const more = row.locator(".icon-btn.more");
  check(await more.isVisible(), "手机列表应有「更多」");
  await more.click(); await p.waitForTimeout(600);
  const sheet = p.locator(".scrim .sheet-actions, .scrim [aria-label$=' 的操作']").first();
  check(await sheet.isVisible(), "「更多」应为底部面板");
  const sb = await p.locator("[aria-label$=' 的操作']").boundingBox();
  check(sb && sb.y + sb.height >= 860 - 4, `面板应贴底 bottom=${sb && Math.round(sb.y + sb.height)}`);
  await shot("more-sheet");
  // The system back (Android asks __otBack) closes the sheet first.
  check(await p.evaluate(() => window.__otBack()) === true, "返回键：有底部面板时由页面处理");
  await p.waitForTimeout(400);
  check(!(await p.locator(".scrim").isVisible().catch(() => false)), "返回键关闭底部面板");
  // The player floats as a card above the bottom edge.
  const pl = await p.locator("footer.player").boundingBox();
  check(pl && pl.y + pl.height <= 860 - 8 && pl.x >= 8, `播放条应是离开底边的浮起卡片 ${JSON.stringify(pl)}`);
});

await T("C03", "手机 Agent：从抽屉开新对话，全屏对话与音乐区抽屉，会话回到抽屉里", async ({ check, shot }) => {
  await p.getByRole("button", { name: "打开导航" }).click(); await p.waitForTimeout(400);
  await p.locator(".phone-drawer").getByText("新对话", { exact: true }).click(); await p.waitForTimeout(1200);
  const tb = p.getByRole("textbox", { name: "消息" });
  check(await tb.isVisible(), "应进入 Agent 对话");
  check(await p.getByRole("button", { name: "打开导航" }).isVisible(), "Agent 页头也有菜单按钮");
  const ov = await p.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  check(ov <= 0, `Agent 页面不应横向溢出 ${ov}px`);
  await tb.fill("找几首周杰伦的歌"); await tb.press("Enter");
  await p.locator(".thread .foot").last().waitFor({ timeout: 40000 }); await p.waitForTimeout(800);
  await shot("agent-chat");
  const tw = (await p.locator(".thread").boundingBox()).width;
  check(tw >= 380, `对话应占满宽度 ${tw}`);
  const title = await p.locator(".phone-title").innerText();
  check(title.length > 0 && title !== "全部会话", "页头应显示这次对话的标题：" + title);
  await p.getByRole("button", { name: "音乐区" }).first().click(); await p.waitForTimeout(800);
  const ws = p.locator('aside[aria-label="音乐区"]');
  const wb = await ws.boundingBox();
  check(wb && wb.width >= 380, `音乐区抽屉应全宽 ${wb && wb.width}`);
  // It stops above the floating player card instead of covering it.
  const card = await p.locator("footer.player").boundingBox();
  check(wb && card && wb.y + wb.height <= card.y + 1, `音乐区底边应在播放卡片之上：音乐区底 ${wb && Math.round(wb.y + wb.height)}，卡片顶 ${card && Math.round(card.y)}`);
  await shot("agent-ws");
  check(await p.evaluate(() => window.__otBack()) === true, "返回键：音乐区开着时由页面处理");
  await p.waitForTimeout(600);
  const wb2 = await ws.boundingBox().catch(() => null);
  check(!wb2 || wb2.x >= 399 || !(await ws.isVisible()), "返回键关闭音乐区抽屉");
  await p.getByRole("button", { name: "打开导航" }).click(); await p.waitForTimeout(400);
  const listed = await p.locator(".phone-drawer .pd-row.sub.here").count();
  check(listed === 1, "抽屉的 Agent 分组里应有当前对话并高亮");
  await p.locator(".phone-drawer .pd-all").click(); await p.waitForTimeout(800);
  check((await p.locator(".phone-title").innerText()) === "全部会话", "抽屉「全部」打开会话列表");
  await shot("agent-sessions");
});

await T("C04", "抽屉跟手：在页面中间向右拉开、向左推回；竖向滑动不拉", async ({ check, shot }) => {
  if (kind === "webkit") { console.log("INFO WebKit 无触摸注入，跟手手势只在 Chromium 测"); check(true, "跳过（WebKit）"); return; }
  const cdp = await ctx.newCDPSession(p);
  const touch = async (pts) => {
    await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: pts[0][0], y: pts[0][1] }] });
    for (const [x, y] of pts.slice(1)) { await cdp.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x, y }] }); await p.waitForTimeout(16); }
    await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    await p.waitForTimeout(500);
  };
  await p.goto(URL0 + "#/settings"); await p.waitForTimeout(800);
  const steps = (x0, x1, y0 = 500, y1 = 500, n = 12) => Array.from({ length: n + 1 }, (_, i) => [x0 + ((x1 - x0) * i) / n, y0 + ((y1 - y0) * i) / n]);
  await touch(steps(120, 125, 500, 700));
  check(!(await drawerOut()), "竖向滑动不应拉出抽屉");
  await touch(steps(120, 330, 500, 520, 20));
  check(await drawerOut(), `从页面中间向右拉应拉出抽屉 x=${await drawerX()}`);
  await shot("pulled");
  await touch(steps(300, 60, 400, 410, 20));
  check(!(await drawerOut()), `向左推应收回抽屉 x=${await drawerX()}`);
  await cdp.detach();
});

await T("C05", "返回键：抽屉 → 页面 → 交还 WebView", async ({ check }) => {
  await p.goto(URL0 + "#/search"); await p.waitForTimeout(600);
  await p.getByRole("button", { name: "打开导航" }).click(); await p.waitForTimeout(400);
  check(await p.evaluate(() => window.__otBack()) === true, "抽屉开着时返回键由页面处理");
  await p.waitForTimeout(400);
  check(!(await drawerOut()), "返回键收起抽屉");
  check(await p.evaluate(() => window.__otBack()) === false, "什么都没开时交还 WebView（后退一页或退到后台）");
});

await T("C06", "Fastctx 的样子：暖白、墨黑的底色与衬线字体，Android 设置只列这两套与跟随系统", async ({ check, shot }) => {
  for (const [id, rgb] of [["warm-white", "rgb(248, 248, 246)"], ["ink-black", "rgb(10, 11, 11)"]]) {
    await p.evaluate((t) => localStorage.setItem("mh:theme", t), id);
    await p.goto(URL0 + "#/search"); await p.reload(); await p.waitForTimeout(1200);
    const st = await p.evaluate(() => ({ bg: getComputedStyle(document.body).backgroundColor, font: getComputedStyle(document.body).fontFamily, theme: document.documentElement.dataset.theme }));
    check(st.theme === id && st.bg === rgb, `${id} 底色 ${rgb}：${JSON.stringify(st)}`);
    check(/OT Serif/.test(st.font), `${id} 用衬线拉丁字体：${st.font}`);
    await shot("theme-" + id);
  }
  // Pretend to be Android: the picker lists Fastctx's looks and 跟随系统 only.
  await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
  const ua = await p.evaluate(() => navigator.userAgent);
  const actx = await b.newContext({ viewport: { width: 400, height: 860 }, userAgent: ua + " Android 16", hasTouch: true });
  const ap = await actx.newPage();
  await ap.goto(URL0 + "#/settings");
  await ap.locator(".theme-option").first().waitFor({ timeout: 15000 }); await ap.waitForTimeout(300);
  const names = await ap.locator('[role="radiogroup"][aria-label="界面风格"] .theme-label').allInnerTexts();
  check(JSON.stringify(names) === JSON.stringify(["跟随系统", "暖白", "墨黑"]), "界面风格只列 跟随系统/暖白/墨黑：" + JSON.stringify(names));
  const applied = await ap.evaluate(() => document.documentElement.dataset.theme);
  check(applied === "warm-white" || applied === "ink-black", "Android 默认跟随系统，落在暖白或墨黑：" + applied);
  // An older theme is not carried over: it follows the system.
  await p.evaluate(() => localStorage.setItem("mh:theme", "warm-black"));
  await p.reload(); await p.waitForTimeout(800);
  check(["warm-white", "ink-black"].includes(await p.evaluate(() => document.documentElement.dataset.theme)), "存过的旧主题不迁移，按跟随系统显示");
  await actx.close();
  await p.evaluate(() => localStorage.setItem("mh:theme", "auto"));
});

await T("D01", "深色主题总览（Agent / App）", async ({ check, shot }) => {
  await p.setViewportSize({ width: 1280, height: 800 });
  await p.goto(URL0 + "#/settings"); await p.waitForTimeout(800);
  await setMode(p, "App").catch(() => {});
  await p.goto(URL0 + "#/settings"); await p.waitForTimeout(800);
  await p.getByRole("radio", { name: "墨黑" }).check({ force: true }); await p.waitForTimeout(600);
  await p.goto(URL0 + "#/search"); await p.waitForTimeout(500);
  const box = p.getByRole("textbox", { name: "搜索歌名、歌手、歌单…" });
  await box.fill("晴天"); await box.press("Enter"); await p.waitForTimeout(8000);
  await shot("dark-app");
  await setMode(p, "Agent"); await p.waitForTimeout(1500);
  await shot("dark-agent");
  const bg = await p.evaluate(() => getComputedStyle(document.body).backgroundColor);
  check(/rgb\((\d+), (\d+), (\d+)\)/.test(bg) && bg.match(/\d+/g).slice(0, 3).every((x) => +x < 80), "深色背景 " + bg);
  await setMode(p, "App");
  await p.goto(URL0 + "#/settings"); await p.waitForTimeout(800);
  await p.getByRole("radio", { name: "跟随系统" }).check({ force: true }); await p.waitForTimeout(400);
});
finish();
await b.close();
