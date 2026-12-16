import fs from "node:fs";
import path from "node:path";
import { launch, runner, setMode, URL0, api, apiRaw, sql, sleep, FAKE_PORT, finish, info, HOME_DIR } from "../lib/harness.mjs";
const kind = process.argv[2] || "chromium";
const R = runner(kind);
let { b, ctx, p } = await launch(kind);
const page = () => p;
const PL = `E2E-${kind}-${Date.now() % 100000}`;
const T = (id, title, fn) => R.test(id, title, fn, page);
const main = () => p.locator("main");
async function search(q) {
  await p.goto(URL0 + "#/search");
  await setMode(p, "App");
  const box = p.getByRole("textbox", { name: "搜索歌名、歌手、歌单…" });
  await box.fill(q);
  await box.press("Enter");
  await p.locator("main .songs .row").first().waitFor({ timeout: 30000 });
  await p.waitForTimeout(4000);
}
const toastMod = () => p.evaluate(async () => { window.__t = await import("/src/stores/toast.ts"); return Object.keys(window.__t); });

await p.goto(URL0);
await p.waitForTimeout(1500);

await T("A01", "模式切换与持久化", async ({ check, shot }) => {
  await setMode(p, "Agent");
  await p.reload(); await p.waitForTimeout(1500);
  check(await p.getByRole("radio", { name: "Agent", exact: true }).isChecked(), "刷新后应仍为 Agent");
  check(await p.getByRole("tablist", { name: "对话与会话" }).isVisible(), "Agent 模式应有对话/会话标签");
  await setMode(p, "App");
  await p.reload(); await p.waitForTimeout(1500);
  check(await p.getByRole("radio", { name: "App", exact: true }).isChecked(), "刷新后应仍为 App");
  check(await p.getByRole("navigation", { name: "主导航" }).isVisible(), "App 模式应有主导航");
});

await T("A02", "搜索：结果、平台胶囊行横向滚动、合并重复", async ({ check, shot }) => {
  await p.setViewportSize({ width: 900, height: 800 });
  await search("晴天");
  const listH = () => p.evaluate(() => document.querySelector("main .songs").scrollHeight);
  const merged = await listH();
  const multi = await p.locator("main .songs .row").evaluateAll((rows) => rows.filter((r) => r.querySelectorAll(".plats .tag").length > 1).length);
  check(merged > 300, `应有结果，列表高 ${merged}`);
  check(multi > 0, "合并后应有多平台标签的行");
  const cb = p.getByRole("checkbox", { name: "合并重复" });
  await cb.uncheck(); await p.waitForTimeout(800);
  const unmerged = await listH();
  check(unmerged > merged, `取消合并后列表应变长（虚拟列表按总高度比）${merged} -> ${unmerged}`);
  await cb.check(); await p.waitForTimeout(500);
  // platform row: one line, horizontally scrollable
  const info = await p.evaluate(() => {
    const g = document.querySelector('[aria-label="搜索这些平台"]');
    const sc = g?.closest(".srow")?.querySelector(".track") || g;
    const tops = [...g.querySelectorAll("button")].map((x) => Math.round(x.getBoundingClientRect().top));
    return { sw: sc.scrollWidth, cw: sc.clientWidth, lines: new Set(tops).size, cls: sc.className };
  });
  check(info.lines === 1, `平台胶囊应为单行，实际 ${info.lines} 行`);
  if (info.sw > info.cw) {
    const g = p.getByRole("group", { name: "搜索这些平台" });
    const bb = await g.boundingBox();
    await p.mouse.move(bb.x + bb.width / 2, bb.y + bb.height / 2);
    await p.mouse.wheel(0, 300); await p.waitForTimeout(500);
    const sl = await p.evaluate(() => { const g = document.querySelector('[aria-label="搜索这些平台"]'); const sc = g.closest(".srow")?.querySelector(".track") || g; return sc.scrollLeft; });
    check(sl > 0, `纵向滚轮应转为横向滚动，scrollLeft=${sl}`);
  } else check(false, `900px 下平台行未溢出（sw ${info.sw} cw ${info.cw}），无法测横向滚动`);
  await shot("search-900");
  await p.setViewportSize({ width: 1280, height: 800 });
});

await T("A03", "换版本弹层（App 宽屏行内图标）", async ({ check, shot }) => {
  await search("晴天");
  const row = p.locator("main .songs .row").first();
  await row.hover();
  check(!(await row.locator(".icon-btn.more").isVisible()), "宽屏 App 列表不显示「更多」按钮（预期，平铺图标）");
  await row.locator('button[title="换版本"]').click(); await p.waitForTimeout(1000);
  const dlg = p.getByRole("dialog", { name: "换版本" });
  check(await dlg.isVisible(), "换版本弹层应出现");
  await p.waitForTimeout(6000);
  const cands = await dlg.locator('input[type=radio], [role=radio]').count();
  check(cands > 0, `应有候选版本，实际 ${cands}`);
  await shot("version-picker");
  await p.keyboard.press("Escape"); await p.waitForTimeout(400);
  check(!(await dlg.isVisible()), "Esc 应关闭换版本弹层");
});

await T("A04", "「加入歌单」菜单：锚定、新建歌单", async ({ check, shot }) => {
  await search("七里香");
  const row = p.locator("main .songs .row").first();
  await row.hover();
  const fav = row.locator(".icon-btn.fav");
  await fav.click(); await p.waitForTimeout(400);
  const m = p.locator('[aria-label="添加到歌单"]').last();
  check(await m.isVisible(), "加入歌单菜单应出现");
  const bb = await fav.boundingBox(), mb = await m.boundingBox();
  if (mb) check(Math.min(Math.abs(mb.y - (bb.y + bb.height)), Math.abs(bb.y - (mb.y + mb.height))) < 16, `菜单应贴近按钮 btn=${JSON.stringify(bb)} menu=${JSON.stringify(mb)}`);
  await shot("addto-menu");
  await m.getByText("新建歌单").click(); await p.waitForTimeout(200);
  await m.getByPlaceholder("新歌单名称").fill(PL);
  await m.getByRole("button", { name: "创建" }).click(); await p.waitForTimeout(1000);
  check(!(await m.isVisible()), "创建后菜单应关闭");
  // reopen and add second song to existing
  const row2 = p.locator("main .songs .row").nth(1);
  await row2.hover(); await row2.locator(".icon-btn.fav").click(); await p.waitForTimeout(400);
  await p.locator('[aria-label="添加到歌单"]').last().getByRole("menuitemcheckbox", { name: new RegExp("^" + PL) }).click(); await p.waitForTimeout(800);
  await shot("addto-done");
});

await T("A05", "我的 / 歌单详情", async ({ check, shot }) => {
  await p.goto(URL0 + "#/library"); await p.waitForTimeout(1500);
  const link = main().getByText(PL).first();
  check(await link.isVisible(), "我的 页应列出新建歌单");
  await link.click(); await p.waitForTimeout(1500);
  check(/playlist|id=/.test(p.url()), "应打开歌单详情 url=" + p.url());
  const rows = await main().locator(".songs .row").count();
  check(rows >= 2, `歌单详情应有 ≥2 首，实际 ${rows}`);
  await shot("playlist-detail");
});

await T("A06", "发现 / 榜单", async ({ check, shot }) => {
  await p.goto(URL0 + "#/playlists"); await p.waitForTimeout(6000);
  await shot("discover");
  const txt = await main().innerText();
  check(txt.length > 50, "发现页应有内容");
  const tabs = await main().getByRole("button").allInnerTexts();
  const tl = main().getByText("榜单", { exact: true }).first();
  if (await tl.isVisible()) { await tl.click(); await p.waitForTimeout(5000); }
  await shot("toplists");
  const card = main().locator("a, .card, .item, li").filter({ hasText: /榜/ }).first();
  check(await card.isVisible(), "应有榜单项");
  await card.click(); await p.waitForTimeout(6000);
  const rows = await main().locator(".songs .row").count();
  check(rows > 0, `点进榜单应有歌曲，实际 ${rows}，url=${p.url()}`);
  await shot("toplist-detail");
});

await T("A07", "下载页 / 待映射页 / 最近", async ({ check, shot }) => {
  await p.goto(URL0 + "#/downloads"); await p.waitForTimeout(1500);
  check((await main().innerText()).includes("下载"), "下载页应渲染");
  await shot("downloads");
  await p.goto(URL0 + "#/source-maps"); await p.waitForTimeout(1500);
  check((await main().innerText()).length > 10, "待映射页应渲染");
  await shot("source-maps");
  check(p.errors.length === 0, "页面无未捕获异常：" + p.errors.join(";"));
});

await T("A08", "设置：跟随系统 / 暖白 / 墨黑", async ({ check, shot }) => {
  await p.goto(URL0 + "#/settings"); await p.waitForTimeout(1500);
  const names = await p.locator('[role="radiogroup"][aria-label="界面风格"] .theme-label').allInnerTexts();
  check(JSON.stringify(names) === JSON.stringify(["跟随系统", "暖白", "墨黑"]), "界面风格只有 跟随系统/暖白/墨黑：" + JSON.stringify(names));
  const bgs = {};
  for (const name of ["墨黑", "暖白", "跟随系统"]) {
    await p.getByRole("radio", { name }).check({ force: true }); await p.waitForTimeout(500);
    bgs[name] = await p.evaluate(() => ({ t: document.documentElement.dataset.theme, bg: getComputedStyle(document.body).backgroundColor }));
    await shot("theme-" + name);
  }
  check(bgs["墨黑"].t === "ink-black" && bgs["暖白"].t === "warm-white", "暖白、墨黑各自生效 " + JSON.stringify(bgs));
  check(bgs["墨黑"].bg !== bgs["暖白"].bg, "深浅背景色应不同");
  check(["warm-white", "ink-black"].includes(bgs["跟随系统"].t), "跟随系统落在暖白或墨黑 " + bgs["跟随系统"].t);
  await p.reload(); await p.waitForTimeout(1000);
  check(await p.getByRole("radio", { name: "跟随系统" }).isChecked(), "刷新后仍是跟随系统");
  await p.evaluate(() => localStorage.setItem("mh:theme", "feishu-dark")); await p.reload(); await p.waitForTimeout(1000);
  check(await p.getByRole("radio", { name: "跟随系统" }).isChecked(), "旧主题（飞书深色）不再认，落回跟随系统");
  await p.evaluate(() => localStorage.setItem("mh:theme", "auto"));
});

await T("A09", "设置：MCP 开关与接入配置 / 命令行与 WorkBuddy 页签", async ({ check, shot }) => {
  await p.goto(URL0 + "#/settings"); await p.waitForTimeout(1500);
  const sw = p.getByRole("checkbox", { name: "开启" });
  await sw.scrollIntoViewIfNeeded();
  await sw.check({ force: true }); await p.waitForTimeout(1500);
  const st = await api("/api/mcp/status");
  check(st && (st.enabled === true || st.running === true || JSON.stringify(st).includes('"enabled":true')), "打开后 mcp 状态应为开启 " + JSON.stringify(st).slice(0, 200));
  const tabs = p.locator(".mcp-tabs [role=tab]");
  const names = await tabs.allInnerTexts();
  check(names.length >= 2, "应有接入配置页签 " + names.join(","));
  await shot("mcp-on");
  const pageText = await main().innerText();
  check(!pageText.includes("e2e\"") && !/"token"\s*:\s*"e2e"/.test(pageText), "接入配置里不应出现主 token");
  for (let i = 0; i < names.length; i++) {
    await tabs.nth(i).click(); await p.waitForTimeout(400);
    await shot("mcp-tab-" + i);
  }
  const cli = names.findIndex((x) => x.includes("命令行"));
  check(cli >= 0, "应有「命令行」页签 " + names.join(","));
  if (cli >= 0) { await tabs.nth(cli).click(); await p.waitForTimeout(300); check((await main().innerText()).includes("tool"), "命令行页签应含 tool 子命令示例"); }
  // WorkBuddy 页签：路径、片段、旁注、一键写入（写到隔离 HOME）与幂等文案
  const wb = tabs.filter({ hasText: "WorkBuddy" });
  check(await wb.isVisible(), "应有 WorkBuddy 页签 " + names.join(","));
  await wb.click(); await p.waitForTimeout(400);
  const wbText = await main().innerText();
  check(await main().locator("code.mono").filter({ hasText: "~/.workbuddy/mcp.json" }).isVisible().catch(() => false), "WorkBuddy 页签应显示 ~/.workbuddy/mcp.json 路径");
  const wbSnippet = await p.locator(".mcp-pre").innerText();
  check(wbSnippet.includes('"opentone"') && /"args":\s*\["mcp"(?:,|\])/.test(wbSnippet), "WorkBuddy 片段应含 opentone 与 args:[mcp]：" + wbSnippet.slice(0, 200));
  check(wbText.includes("需要 WorkBuddy 侧栏 插件 → MCP 服务器 里确认状态灯变绿"), "应显示 WorkBuddy 侧栏旁注");
  await shot("mcp-workbuddy");
  const waitMsg = async (re) => {
    for (let i = 0; i < 50; i++) {
      const t = await p.locator(".mcp-msg").first().innerText().catch(() => "");
      if (re.test(t)) return t;
      await p.waitForTimeout(100);
    }
    return await p.locator(".mcp-msg").first().innerText().catch(() => "");
  };
  // O1e: 一键接入先弹确认框（同一条里说明总开关会一并打开；下载仍关），取消则什么都没写
  const writeBtn = p.getByRole("button", { name: /一键接入|重新接入/ });
  const dlg = p.getByRole("dialog", { name: /接入 WorkBuddy/ });
  // 确认框退场有过渡动画；等它真的从 DOM 消失，否则下一次点击会落在退场中的遮罩上（被吞掉）
  const waitGone = async (loc) => {
    for (let i = 0; i < 40 && (await loc.count()) > 0; i++) await p.waitForTimeout(50);
  };
  await writeBtn.click(); await p.waitForTimeout(400);
  check(await dlg.isVisible().catch(() => false), "点一键接入应先弹确认框");
  const dlgText = await dlg.innerText().catch(() => "");
  check(dlgText.includes("接入后，WorkBuddy 可以搜索、播放和改歌单；不能下载"), "确认框应写明能做什么、不能下载：" + dlgText.replace(/\n/g, " ").slice(0, 160));
  check(dlgText.includes("保持关闭"), "下载权限关着时确认框应写明保持关闭：" + dlgText.replace(/\n/g, " ").slice(0, 200));
  check(dlgText.includes("保留其它条目与设置"), "确认框应说明保留其它条目与设置：" + dlgText.replace(/\n/g, " ").slice(0, 200));
  await shot("mcp-setup-confirm");
  check(HOME_DIR.length > 0, "run.sh 应给这套环境传隔离 HOME（OT_HOME）");
  const mcpFile = HOME_DIR ? path.join(HOME_DIR, ".workbuddy", "mcp.json") : "";
  await dlg.getByRole("button", { name: "取消" }).click(); await waitGone(dlg);
  check(!fs.existsSync(mcpFile), "取消确认框后不应写任何文件：" + mcpFile);
  await writeBtn.click(); await p.waitForTimeout(400);
  await dlg.getByRole("button", { name: /接入/ }).click();
  const okMsg = await waitMsg(/已新建|已写入|已更新/);
  check(/已新建|已写入|已更新/.test(okMsg), "点确认后应出现成功提示：" + okMsg);
  check(okMsg.includes("在 WorkBuddy 里重新连接这个 MCP 服务"), "成功后应提示在该客户端重连：" + okMsg);
  let saved = null;
  try { saved = JSON.parse(fs.readFileSync(mcpFile, "utf8")); } catch { saved = null; }
  const entry = saved && saved.mcpServers && saved.mcpServers.opentone;
  check(!!entry && typeof entry.command === "string" && entry.command.length > 0, "隔离 HOME 下应写出 mcp.json 里的 opentone.command：" + mcpFile);
  check(!!entry && Array.isArray(entry.args) && entry.args[0] === "mcp", "写出的 args 应以 mcp 开头：" + JSON.stringify(entry && entry.args));
  await shot("mcp-workbuddy-written");
  // 再点一次：确认框 → 内容已是最新；总开关已开，这次确认框不再说会打开开关
  await waitGone(dlg);
  await writeBtn.click(); await p.waitForTimeout(400);
  const againText = await dlg.innerText().catch(() => "");
  check(againText.includes("已开启，保持不动"), "总开关已开时确认框应写明保持不动：" + againText.replace(/\n/g, " ").slice(0, 160));
  check(!againText.includes("外部 agent 总开关现在是关的"), "总开关已开时确认框不应再说会打开：" + againText.replace(/\n/g, " ").slice(0, 160));
  await dlg.getByRole("button", { name: /接入/ }).click();
  const againMsg = await waitMsg(/内容已是最新/);
  check(againMsg.includes("内容已是最新"), "再点一次应提示幂等（内容已是最新）：" + againMsg);
  await waitGone(dlg);
  // Claude Desktop：隔离 HOME 里预置一份带别的条目的配置，一键接入后原条目保留、总开关与下载权限不变
  const claudeDir = HOME_DIR ? path.join(HOME_DIR, "Library", "Application Support", "Claude") : "";
  const claudeFile = claudeDir ? path.join(claudeDir, "claude_desktop_config.json") : "";
  if (claudeDir) {
    fs.mkdirSync(claudeDir, { recursive: true });
    fs.writeFileSync(claudeFile, JSON.stringify({ mcpServers: { team: { command: "/usr/bin/keep-me", args: [] } }, globalShortcut: "Cmd+Shift+Space" }, null, 2) + "\n");
  }
  // 同一哈希路由的 goto 不一定重新挂载：先回别的页再进来，让设置页重新拉 /api/mcp/clients
  await p.goto(URL0 + "#/search"); await p.waitForTimeout(500);
  await p.goto(URL0 + "#/settings");
  // 刷新后等设置页把总开关读回来：关着时整个页签区是 v-if 不渲染的
  await tabs.first().waitFor({ timeout: 15000 }).catch(() => {});
  await p.waitForTimeout(800);
  const cd = tabs.filter({ hasText: "Claude Desktop" });
  await cd.click(); await p.waitForTimeout(500);
  // /api/mcp/clients 是异步的：等这一行出现再断言
  const cdLine = main().locator(".mcp-state").first();
  await cdLine.waitFor({ timeout: 8000 }).catch(() => {});
  const cdText = await main().innerText();
  check(cdText.includes("已找到 Claude Desktop"), "已装（目录存在）时应提示已找到：" + cdText.slice(0, 200));
  await p.getByRole("button", { name: /一键接入/ }).click(); await p.waitForTimeout(400);
  const cdDlg = p.getByRole("dialog", { name: /接入 Claude Desktop/ });
  check(await cdDlg.isVisible().catch(() => false), "Claude Desktop 一键接入应弹确认框");
  const cdDlgText = await cdDlg.innerText().catch(() => "");
  await shot("mcp-setup-claude");
  await cdDlg.getByRole("button", { name: /接入/ }).click();
  await waitGone(cdDlg);
  const cdMsg = await waitMsg(/已写入|已新建|已更新/);
  check(/已写入|已新建|已更新/.test(cdMsg), "Claude Desktop 接入应成功：" + cdMsg);
  check(cdMsg.includes("重启 Claude Desktop"), "Claude Desktop 只在启动时读配置，成功提示应要求重启它：" + cdMsg);
  check(cdDlgText.includes("不能下载"), "下载权限关着时确认框应写不能下载：" + cdDlgText.replace(/\n/g, " ").slice(0, 160));
  let cdSaved = null;
  try { cdSaved = JSON.parse(fs.readFileSync(claudeFile, "utf8")); } catch { cdSaved = null; }
  check(!!cdSaved && !!cdSaved.mcpServers && !!cdSaved.mcpServers.team, "接入 Claude Desktop 后别的条目应原样保留：" + JSON.stringify(cdSaved && cdSaved.mcpServers));
  check(!!cdSaved && cdSaved.globalShortcut === "Cmd+Shift+Space", "接入后顶层其它字段应保留");
  check(!!cdSaved && !!cdSaved.mcpServers && !!cdSaved.mcpServers.opentone, "应写出 mcpServers.opentone：" + claudeFile);
  const mc = await api("/api/config");
  check(!!mc && !!mc.mcp && mc.mcp.enabled === true, "一键接入后外部 agent 总开关应为开：" + JSON.stringify(mc && mc.mcp));
  check(!!mc && !!mc.mcp && mc.mcp.allowDownload === false, "一键接入不应打开下载权限：" + JSON.stringify(mc && mc.mcp));
  const clients = await api("/api/mcp/clients");
  const cdState = clients && Array.isArray(clients.clients) && clients.clients.find((c) => c.id === "claude-desktop");
  check(!!cdState && cdState.installed === true && cdState.written === true, "/api/mcp/clients 应报告 Claude Desktop 已装且已写入：" + JSON.stringify(cdState));
  // 关掉总开关（上一段确认框都已退场）：总开关关掉后页签应隐藏
  await sw.uncheck({ force: true }); await p.waitForTimeout(1000);
  check(!(await tabs.first().isVisible().catch(() => false)), "关闭后页签应隐藏");
});

await T("A10", "设置：助手模型（Key 不回显、留空不改、非 https 远程被拒）", async ({ check, shot }) => {
  await p.goto(URL0 + "#/settings"); await p.waitForTimeout(1500);
  const sec = p.locator("section").filter({ has: p.getByRole("heading", { name: "助手模型" }) });
  const key = sec.getByLabel("API Key");
  await key.scrollIntoViewIfNeeded();
  check((await key.inputValue()) === "", "Key 输入框不应回显");
  check(/已保存/.test((await key.getAttribute("placeholder")) || ""), "占位应提示「已保存」");
  const html = await p.content();
  check(!html.includes("sk-fake"), "页面任何地方不应出现 Key 明文");
  // 不改任何东西直接「测试并保存」：Key 留空不改，仍在
  await sec.getByRole("button", { name: "测试并保存" }).click(); await p.waitForTimeout(2500);
  let cfg = await api("/api/agent/config");
  check(cfg.hasKey === true, "留空保存后 Key 应仍在");
  // 非 https 的远程地址不许保存
  await sec.getByRole("button", { name: "修改", exact: true }).click(); await p.waitForTimeout(300);
  const urlBox = sec.getByLabel("接口地址");
  await urlBox.fill("http://example.com/v1");
  await sec.getByRole("button", { name: "测试并保存" }).click(); await p.waitForTimeout(2500);
  cfg = await api("/api/agent/config");
  check(cfg.baseURL === `http://127.0.0.1:${FAKE_PORT}/v1`, "非 https 远程地址不应被保存，现为 " + cfg.baseURL);
  const txt = await sec.innerText();
  check(/https/.test(txt), "应提示请使用 https 地址：" + txt.replace(/\n/g, " ").slice(-120));
  await shot("model-http-reject");
});

await T("A11", "播放条与队列抽屉", async ({ check, shot }) => {
  await search("稻香");
  const row = p.locator("main .songs .row").first();
  await row.locator("button[aria-label^='播放 ']").click(); await p.waitForTimeout(4000);
  const bar = p.locator("footer, [role=contentinfo]").first();
  const txt = await bar.innerText();
  check(!txt.includes("未在播放"), "播放后播放条应显示歌曲：" + txt.slice(0, 60));
  await shot("playing");
  await p.getByRole("button", { name: "播放队列" }).click(); await p.waitForTimeout(600);
  const dr = p.getByRole("dialog", { name: "播放队列" }).or(p.locator(".drawer")).first();
  check(await dr.isVisible(), "队列抽屉应打开");
  const qn = await dr.locator(".row").count();
  check(qn >= 1, `队列应有歌 ${qn}`);
  await shot("queue");
  await p.keyboard.press("Escape"); await p.waitForTimeout(500);
  if (await dr.isVisible()) { check(false, "Esc 未关闭队列抽屉（已用关闭按钮）"); await dr.getByRole("button", { name: "关闭" }).first().click(); }
  // pause to stop audio
  const pause = p.getByRole("button", { name: "暂停" });
  if (await pause.isVisible().catch(() => false)) await pause.click();
});

await T("A12", "提示：自动淡出、全部清除、还有 N 条、滑动清除", async ({ check, shot }) => {
  await p.goto(URL0 + "#/search"); await p.waitForTimeout(800);
  await toastMod();
  await p.evaluate(() => window.__t.toast("E2E 提示一"));
  const t1 = p.locator(".toast-item, .toast").filter({ hasText: "E2E 提示一" }).first();
  check(await t1.isVisible(), "提示应出现");
  await p.mouse.move(5, 5);
  await p.waitForTimeout(7000);
  check(!(await t1.isVisible().catch(() => false)), "普通提示约 5.6 秒后应消失");
  await p.evaluate(() => { for (let i = 1; i <= 6; i++) window.__t.toast("E2E 堆叠 " + i, { sticky: true }); });
  await p.waitForTimeout(500);
  const stack = p.locator(".toasts");
  const st = await stack.innerText();
  check(/还有\s*2\s*条/.test(st), "6 条时应显示「还有 2 条」：" + st.replace(/\n/g, " ").slice(0, 120));
  check(st.includes("全部清除"), "应显示「全部清除」");
  await shot("toast-stack");
  // swipe the newest away with mouse drag
  const items = p.locator(".toast-item").filter({ hasText: "E2E 堆叠 6" });
  const ib = await items.first().boundingBox();
  if (ib) {
    await p.mouse.move(ib.x + 40, ib.y + ib.height / 2);
    await p.mouse.down();
    for (let dx = 0; dx <= 160; dx += 20) { await p.mouse.move(ib.x + 40 + dx, ib.y + ib.height / 2); await p.waitForTimeout(16); }
    await p.mouse.up(); await p.waitForTimeout(700);
    check(!(await items.first().isVisible().catch(() => false)), "鼠标横向拖 160px 应清除该提示");
  } else check(false, "找不到第 6 条提示");
  await p.getByText("全部清除").click();
  // Leaving toasts fade for --toast-fade (600ms): poll instead of one fixed wait, which raced it under load.
  for (let i = 0; i < 20 && (await p.locator(".toast-item").count()) > 0; i++) await p.waitForTimeout(100);
  check((await p.locator(".toast-item").count()) === 0, "全部清除后应无提示");
});

await T("A13", "歌单广场：没有启用平台时显示空状态，不请求任何平台（R-46）", async ({ check, shot }) => {
  await p.goto(URL0 + "#/search"); await p.waitForTimeout(1000);
  await setMode(p, "App");
  const keep = await p.evaluate(async () => {
    const { useSettingsStore } = await import("/src/stores/settings.ts");
    const s = useSettingsStore();
    const was = [...s.selectedPlatforms];
    s.selectedPlatforms = [];
    return was;
  });
  const asked = [];
  const onReq = (r) => { if (r.url().includes("/api/playlists/")) asked.push(r.url()); };
  p.on("request", onReq);
  try {
    await p.goto(URL0 + "#/playlists"); await p.waitForTimeout(2500);
    check(await main().getByText("还没有启用任何平台").isVisible(), "应显示「还没有启用任何平台」");
    check(await main().getByRole("link", { name: "去设置" }).isVisible(), "应有「去设置」入口");
    check(asked.length === 0, "不应请求任何平台的歌单接口：" + asked.join(" ").slice(0, 160));
    await shot("playlists-empty");
  } finally {
    p.off("request", onReq);
    await p.evaluate(async (was) => {
      const { useSettingsStore } = await import("/src/stores/settings.ts");
      useSettingsStore().selectedPlatforms = was;
    }, keep);
  }
  await p.waitForTimeout(1500);
  check(!(await main().getByText("还没有启用任何平台").isVisible().catch(() => false)), "恢复启用平台后空状态应消失");
});

await T("A14", "外部 agent（mcp）用 present_songs 把清单卡投到窗口，点存为歌单建出歌单（B1）", async ({ check, shot }) => {
  // 开外部 agent 开关（上一次设置页测完把它关了）；下载档也要开，下面要断言下载按钮在
  await api("/api/config", { method: "PUT", body: JSON.stringify({ mcp: { enabled: true, allowWrite: true, allowDownload: true } }) });
  const mcp = async (method, params) => {
    const r = await apiRaw("/mcp", { method: "POST", body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }) });
    return await r.json();
  };
  await mcp("initialize", { protocolVersion: "2025-11-25", clientInfo: { name: "WorkBuddy", version: "5.12.3" } });
  const sr = await mcp("tools/call", { name: "search_songs", arguments: { query: "晴天", limit: 2 } });
  const groups = sr.result?.structuredContent?.songs || [];
  const refs = groups.slice(0, 2).map((g) => g.versions?.[0]?.song_ref).filter(Boolean);
  check(refs.length === 2, `search_songs 应给出 2 个 song_ref，实际 ${refs.length}`);
  // 外部来源看不到 show_songs（仍是 unknown_tool / -32602）
  const bad = await mcp("tools/call", { name: "show_songs", arguments: { song_refs: refs } });
  check(bad.error?.code === -32602 && /unknown tool: show_songs/.test(bad.error?.message || ""), "mcp 调 show_songs 仍是未知工具：" + JSON.stringify(bad).slice(0, 160));

  await p.goto(URL0 + "#/search");
  await p.getByRole("radio", { name: "App", exact: true }).waitFor({ timeout: 8000 });
  await setMode(p, "App");
  const title = PL + "-外部卡";
  // 外部卡片的「存为歌单」用固定名（CARD_PLAYLIST_NAME），不拿模型给的标题当歌单名
  const PL_NAME = "推荐歌曲";
  const before = +sql(`SELECT count(*) FROM playlists WHERE name='${PL_NAME}' AND deleted_at IS NULL`);
  const pr = await mcp("tools/call", {
    name: "present_songs",
    arguments: { song_refs: refs, title, note: "外部大脑挑的两首", actions: [{ kind: "download" }] },
  });
  check(!pr.result?.isError && pr.result?.structuredContent?.shown === 2, "present_songs 应返回回执：" + JSON.stringify(pr).slice(0, 200));
  const card = p.getByRole("region", { name: title });
  await card.waitFor({ timeout: 8000 }).catch(() => {});
  check(await card.isVisible().catch(() => false), "窗口应出现清单卡（App 模式也能看到）");
  const text = await card.innerText().catch(() => "");
  check(text.includes("外部大脑挑的两首") && /2\s*首/.test(text), "卡片应显示标题、理由与首数：" + text.slice(0, 120).replace(/\n/g, " "));
  check(await p.getByText("来自 外部 agent · WorkBuddy").isVisible().catch(() => false), "卡片应写出来自哪个外部客户端");
  // 44dcc98 起卡片的内置按钮与模型的建议合成一排、同一动作只留一个：这张卡已有建议的播放（「播放这些歌」），
  // 就不再补「播放全部」。断言改成「有一个播放按钮」，不再钉具体文案。
  check(await card.getByRole("button", { name: /播放这些歌|播放全部/ }).isVisible(), "卡片有播放按钮");
  check(await card.getByRole("button", { name: "存为歌单" }).isVisible(), "卡片有存为歌单按钮");
  check(await card.getByRole("button", { name: "下载这些歌" }).isVisible(), "卡片有外部 agent 建议的下载按钮");
  await shot("present-card");
  // 用户点「存为歌单」：走现有卡片逻辑建歌单，行记名 mcp:<客户端名>
  await card.getByRole("button", { name: "存为歌单" }).click();
  for (let i = 0; i < 50 && !(await card.getByRole("button", { name: "已存为歌单" }).isVisible().catch(() => false)); i++) await sleep(150);
  check(await card.getByRole("button", { name: "已存为歌单" }).isVisible().catch(() => false), "点击后按钮变「已存为歌单」");
  // 音乐库按操作串行写库：轮询等歌单与 2 首歌真的落库，不睡固定时长
  let row = "", plId = "", by = "", n = 0;
  for (let i = 0; i < 50; i++) {
    row = sql(`SELECT id, name, created_by FROM playlists WHERE name='${PL_NAME}' AND deleted_at IS NULL ORDER BY created_at DESC LIMIT 1`);
    [plId, , by] = row ? row.split("|") : [];
    n = plId ? +(sql(`SELECT count(*) FROM playlist_songs WHERE playlist_id='${plId}' AND deleted_at IS NULL`) || 0) : 0;
    if (row && n === 2) break;
    await sleep(100);
  }
  check(!!plId && before + 1 === +sql(`SELECT count(*) FROM playlists WHERE name='${PL_NAME}' AND deleted_at IS NULL`), `应新建歌单（${row}）`);
  check(by === "mcp:WorkBuddy", `歌单 created_by 应为 mcp:WorkBuddy（${by}）`);
  check(n === 2, `歌单里应有 2 首歌，实际 ${n}`);
  check(await p.locator(".agent .thread").count() === 0, "呈现不碰会话：没有打开任何对话");
  await shot("present-saved");
  await p.getByRole("button", { name: "关闭清单卡" }).click();
  const closed = await card.waitFor({ state: "hidden", timeout: 5000 }).then(() => true).catch(() => false);
  check(closed, "关闭后清单卡消失");
});

// B1 权限边界：present_songs 是只读工具，但卡片上的建议按钮要按 [mcp] 开关过滤。
// allowDownload 关时清单照常投到窗口，只是没有下载按钮，回执里说明被隐去了什么。
await T("A15", "外部 agent 的清单卡按 [mcp] 开关隐去被禁按钮（B1）", async ({ check, shot }) => {
  await api("/api/config", { method: "PUT", body: JSON.stringify({ mcp: { enabled: true, allowWrite: true, allowDownload: false } }) });
  const mcp = async (method, params) => {
    const r = await apiRaw("/mcp", { method: "POST", body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }) });
    return await r.json();
  };
  await mcp("initialize", { protocolVersion: "2025-11-25", clientInfo: { name: "WorkBuddy", version: "5.12.3" } });
  const sr = await mcp("tools/call", { name: "search_songs", arguments: { query: "晴天", limit: 2 } });
  const groups = sr.result?.structuredContent?.songs || [];
  const refs = groups.slice(0, 2).map((g) => g.versions?.[0]?.song_ref).filter(Boolean);
  check(refs.length === 2, `search_songs 应给出 2 个 song_ref，实际 ${refs.length}`);
  await p.goto(URL0 + "#/search");
  await p.getByRole("radio", { name: "App", exact: true }).waitFor({ timeout: 8000 });
  await setMode(p, "App");
  const title = PL + "-无下载卡";
  const pr = await mcp("tools/call", {
    name: "present_songs",
    arguments: { song_refs: refs, title, note: "下载权限已关", actions: [{ kind: "download" }, { kind: "play" }] },
  });
  const rec = pr.result?.structuredContent || {};
  check(!pr.result?.isError && rec.shown === 2, "present_songs 仍应成功投卡：" + JSON.stringify(pr).slice(0, 200));
  check(JSON.stringify(rec.dropped_actions) === JSON.stringify(["download"]), "回执应说明隐去了 download：" + JSON.stringify(rec).slice(0, 240));
  check(/下载按钮已按用户的设置隐去/.test(rec.message || ""), "回执 message 应写明下载按钮已隐去：" + (rec.message || ""));
  const card = p.getByRole("region", { name: title });
  await card.waitFor({ timeout: 8000 }).catch(() => {});
  check(await card.isVisible().catch(() => false), "清单本身照常投到窗口");
  check(await card.getByRole("button", { name: "播放这些歌" }).isVisible().catch(() => false), "未受影响的建议按钮仍在（播放）");
  const hasDownload = await card.getByRole("button", { name: "下载这些歌" }).isVisible().catch(() => false);
  check(!hasDownload, "allowDownload 关时卡片上没有下载按钮");
  await shot("present-no-download");
  await p.getByRole("button", { name: "关闭清单卡" }).click();
  const closed = await card.waitFor({ state: "hidden", timeout: 5000 }).then(() => true).catch(() => false);
  check(closed, "关闭后清单卡消失");
});

finish();
await b.close();
