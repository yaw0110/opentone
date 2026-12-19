// 首次启动引导（O1d / R7 + R9 + R10）：出现条件与内容、引进来的 zip 一次配完并进入 Agent 模式、
// 跳过后不再出现且设置里能重开、已有数据的环境不出现、本机音乐、随包 Jamendo（首启自带/手动装/取消/不弹设置框）、
// 本机模型「使用」、外部客户端（隔离 HOME 里预置了 Claude Desktop 与 Cursor 的别的条目）一键全部接入、手机视口。
// 环境：S_SOURCES=0、S_MODEL=none、S_DETECT=1、S_SEED=1（只在这个套件让 sidecar 首启装 Jamendo）；
// 假本机模型起在 FAKE_PORT，探测地址由 --agent-detect-ollama 指过去。不搜索、不开榜单，sidecar 不会访问 jamendo.com。
// 不联网：假音源不声明 @hosts，音频与导入的模型都指向本机假服务器。
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import { fileURLToPath } from "node:url";
import { launch, runner, setMode, URL0, api, FAKE_PORT, HOME_DIR, finish, sleep, overflowsX } from "../lib/harness.mjs";
import { demoPlugin } from "../fake/plugins.mjs";

const kind = process.argv[2] || "chromium";
const R = runner(kind);
const HOOK = `http://127.0.0.1:${FAKE_PORT}`;
const AUTH = "sk-e2e-welcome-0123456789";
const HERE = path.dirname(fileURLToPath(import.meta.url));
const MUSIC = path.join(HOME_DIR, "Music");
const CLAUDE = path.join(HOME_DIR, "Library", "Application Support", "Claude", "claude_desktop_config.json");
const CURSOR = path.join(HOME_DIR, ".cursor", "mcp.json");
const OTHER = { mcpServers: { other: { command: "/bin/echo", args: ["hello"] } }, keepMe: 7 };
const OTHER_CURSOR = { mcpServers: { existing: { command: "/bin/true" } }, keepCursor: "yes" };

// 隔离的 HOME 里：有一个 ~/Music（引导页才显示「加为本地音乐文件夹」），以及已有别的条目的
// Claude Desktop 与 Cursor 配置（外部客户端一项才出现）。都在 sidecar 的 HOME 里，不碰开发者的真实目录。
if (!HOME_DIR) throw new Error("OT_HOME 未设置：请经 scripts/e2e/run.sh 运行");
fs.mkdirSync(MUSIC, { recursive: true });
fs.copyFileSync(path.resolve(HERE, "../../../sidecar/internal/local/testdata/tagged.mp3"), path.join(MUSIC, "晴天.mp3"));
fs.mkdirSync(path.dirname(CLAUDE), { recursive: true });
fs.writeFileSync(CLAUDE, JSON.stringify(OTHER, null, 2));
fs.mkdirSync(path.dirname(CURSOR), { recursive: true });
fs.writeFileSync(CURSOR, JSON.stringify(OTHER_CURSOR, null, 2));
const CLAUDE_ORIGINAL = fs.readFileSync(CLAUDE);
const CURSOR_ORIGINAL = fs.readFileSync(CURSOR);

/* ---- 一个 stored zip：清单 + 3 个假音源 + 带模型的 .env（沿用 setup 套件的写法） ---- */
function local(bufs, name, body) {
  const raw = Buffer.isBuffer(body) ? body : Buffer.from(body, "utf8");
  const nm = Buffer.from(name, "utf8");
  const crc = zlib.crc32(raw) >>> 0;
  const lh = Buffer.alloc(30);
  lh.writeUInt32LE(0x04034b50, 0); lh.writeUInt16LE(20, 4); lh.writeUInt16LE(0x0800, 6);
  lh.writeUInt16LE(0, 8); lh.writeUInt16LE(0, 10); lh.writeUInt16LE(0, 12);
  lh.writeUInt32LE(crc, 14); lh.writeUInt32LE(raw.length, 18); lh.writeUInt32LE(raw.length, 22);
  lh.writeUInt16LE(nm.length, 26); lh.writeUInt16LE(0, 28);
  return { parts: [lh, nm, raw], nm, crc, size: raw.length, offset: bufs.reduce((n, x) => n + x.length, 0) };
}
function makeZip(files) {
  const bufs = [], centrals = [];
  for (const [name, body] of Object.entries(files)) {
    const e = local(bufs, name, body);
    bufs.push(...e.parts);
    const ch = Buffer.alloc(46);
    ch.writeUInt32LE(0x02014b50, 0); ch.writeUInt16LE(20, 4); ch.writeUInt16LE(20, 6); ch.writeUInt16LE(0x0800, 8);
    ch.writeUInt16LE(0, 10); ch.writeUInt16LE(0, 12); ch.writeUInt16LE(0, 14);
    ch.writeUInt32LE(e.crc, 16); ch.writeUInt32LE(e.size, 20); ch.writeUInt32LE(e.size, 24);
    ch.writeUInt16LE(e.nm.length, 28); ch.writeUInt16LE(0, 30); ch.writeUInt16LE(0, 32);
    ch.writeUInt16LE(0, 34); ch.writeUInt16LE(0, 36); ch.writeUInt32LE(0, 38); ch.writeUInt32LE(e.offset, 42);
    centrals.push(ch, e.nm);
  }
  const cd = Buffer.concat(centrals);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0); eocd.writeUInt16LE(0, 4); eocd.writeUInt16LE(0, 6);
  eocd.writeUInt16LE(centrals.length / 2, 8); eocd.writeUInt16LE(centrals.length / 2, 10);
  eocd.writeUInt32LE(cd.length, 12); eocd.writeUInt32LE(bufs.reduce((n, x) => n + x.length, 0), 16); eocd.writeUInt16LE(0, 20);
  return Buffer.concat([...bufs, cd, eocd]);
}

const IDS = [["e2ew1", "引导音源一"], ["e2ew2", "引导音源二"], ["e2ew3", "引导音源三"]];
const BUNDLE = makeZip({
  "manifest.json": JSON.stringify({
    desc: "引导页的一套音源",
    plugins: IDS.map(([id], i) => ({ name: `清单第 ${i + 1} 个`, url: `./plugins/${id}.js`, version: "1.0.0" })),
  }),
  "models.env": `OPENAI_API_KEY=${AUTH}\nOPENAI_BASE_URL=${HOOK}/v1\n`,
  ...Object.fromEntries(IDS.map(([id, name], i) => [`plugins/${id}.js`, demoPlugin(FAKE_PORT, { id, name, tag: `W${i + 1}` })])),
});

let { b, p } = await launch(kind);
const page = () => p;
const T = (id, title, fn) => R.test(id, title, fn, page);
const guide = () => p.getByRole("dialog", { name: "欢迎使用 OpenTone" });
const plugins = async () => (await api("/api/plugins")).plugins;
const agentConfig = () => api("/api/agent/config");
const putState = (k, v) => api("/api/state/" + k, { method: "PUT", body: JSON.stringify(v) });

/** 设置 → 重新打开引导（welcome_done 已经写过的环境里，这是唯一入口）。 */
async function openGuide(phone = false) {
  await p.goto(URL0 + "#/settings");
  await sleep(1200);
  // a fresh environment opens the guide by itself (it covers the settings page): use that one
  if (await guide().isVisible().catch(() => false)) return;
  if (!phone) await setMode(p, "App");
  const btn = p.getByRole("button", { name: "重新打开首次启动引导" });
  await btn.waitFor({ timeout: 20000 });
  await btn.scrollIntoViewIfNeeded();
  await btn.click();
  await guide().waitFor({ timeout: 10000 });
  await sleep(800);
}

async function reload() {
  await p.reload();
  await sleep(1800);
}

async function waitLocal(count) {
  for (let i = 0; i < 80; i++) {
    const s = await api("/api/local");
    if (!s.scanning && s.count === count) return s;
    await sleep(250);
  }
  return api("/api/local");
}

await p.goto(URL0);
await sleep(1800);

await T("W00", "全新环境：已自带 Jamendo，仍没有模型与本地文件夹 → 引导页出现，内容自上而下齐全", async ({ check, shot }) => {
  const g = guide();
  await g.waitFor({ timeout: 20000 });
  const list = await plugins();
  check(
    list.length === 1 && list[0].id === "jamendo-cc" && list[0].origin === "builtin" && list[0].createdBy === "system" && list[0].enabled,
    "全新环境：随包的 Jamendo 只有它、由 system 装上、来源 builtin、已启用：" + JSON.stringify(list.map((x) => [x.id, x.origin, x.createdBy, x.enabled])),
  );
  const platforms = await api("/api/platforms");
  check(platforms.some((x) => x.id === "jamendo-cc"), "/api/platforms 含 jamendo-cc：" + JSON.stringify(platforms.map((x) => x.id)));
  const local = await api("/api/local");
  check(local.homeMusic === MUSIC && local.folders.length === 0, "有 ~/Music 可加、但没有本地文件夹：" + JSON.stringify(local));
  const t = await g.innerText();
  check(/OpenTone 自带 Jamendo 的 CC 音乐/.test(t), "开头一句是新文案：" + t.replace(/\n/g, " ").slice(0, 140));
  check(/有别人给你的配置文件？选它，一次配完/.test(t), "导入配置的说明（最显眼的一项）");
  for (const name of ["选择文件", "粘贴文本", "从链接"]) {
    check(await g.getByRole("button", { name, exact: true }).isVisible(), `导入控件应有「${name}」`);
  }
  check(await g.getByRole("button", { name: /把 ~\/Music 加为本地音乐文件夹/ }).isVisible(), "有「把 ~/Music 加为本地音乐文件夹」");
  const music = g.locator("section.item").filter({ has: p.getByRole("heading", { name: "在线音乐" }) });
  const musicText = await music.innerText();
  check(/已自带/.test(musicText), "在线音乐一项显示已自带：" + musicText.replace(/\n/g, " "));
  check(/设置 → 音源/.test(musicText), "说明可以在设置里停用或卸载");
  check((await g.getByRole("button", { name: /装上 Jamendo|更新 Jamendo/ }).count()) === 0, "已自带：没有「装上 Jamendo」按钮");
  check(/助手用你自己的模型服务/.test(t), "有模型一项（SetupGuide）");
  check(await g.getByText(/已经在用别的 AI 客户端/).isVisible().catch(() => false), "预置了 Claude Desktop 与 Cursor 配置 → 外部客户端一项出现");
  check(t.includes(CLAUDE) && t.includes(CURSOR), "这一节列出两个客户端的配置文件路径");
  check(await g.getByRole("button", { name: "全部接入" }).isVisible(), "有一个「全部接入」按钮");
  check(await g.getByRole("button", { name: "跳过，以后在设置里配" }).isVisible(), "有跳过");
  check(await g.getByRole("button", { name: "进入", exact: true }).isVisible(), "有进入");
  await shot("guide");
});

await T("W01", "本机模型：探到 Ollama 的 2 个模型 →「使用」一键配好并设为在用（R6/R9 → Agent 模式）", async ({ check, shot }) => {
  const g = guide();
  const row = g.locator(".local-row").filter({ hasText: `127.0.0.1:${FAKE_PORT}/v1` });
  await row.waitFor({ timeout: 12000 });
  check(/本机有 .*2 个模型/.test(await row.innerText()), "应显示本机模型数：" + (await row.innerText()).replace(/\n/g, " "));
  await row.getByRole("button", { name: "使用" }).click();
  await sleep(3000);
  const cfg = await agentConfig();
  const svc = cfg.services?.[0] || {};
  check(!!svc.id && cfg.active === svc.id, "应保存一个服务并设为在用：" + JSON.stringify(cfg.services));
  check(svc.baseURL === HOOK + "/v1" && !!svc.model, "地址是探测到的本机地址、模型有名字：" + JSON.stringify(svc));
  check((await api("/api/state/ui_mode")) === "agent", "从未选过界面模式 → 配好模型就进入 Agent 模式并写 kv（R9）");
  check(await g.getByText("已完成").first().isVisible(), "模型一项显示已完成");
  check(await g.isVisible(), "引导页仍在，不强制跳走");
  await shot("local-model");
});

await T("W02", "Jamendo：卸掉自带的 → 引导里出现「装上 Jamendo」→ 取消不装 → 确认装上、启用、不弹设置框（R10）", async ({ check, shot }) => {
  const g = guide();
  const sec = g.locator("section.item").filter({ has: p.getByRole("heading", { name: "在线音乐" }) });
  check((await plugins()).some((x) => x.id === "jamendo-cc"), "自带的 Jamendo 先在（W00 已确认）");
  const del = await api("/api/plugins/jamendo-cc", { method: "DELETE" });
  check(del?.ok === true, "经接口卸掉 Jamendo：" + JSON.stringify(del));
  // the guide reads the plugins store; refresh it the way the settings page does after an event
  await p.evaluate(async () => {
    const { usePluginsStore } = await import("/src/stores/plugins.ts");
    await usePluginsStore().refresh();
  });
  await sleep(500);
  check((await plugins()).length === 0, "卸掉后一个音源都没有");

  await sec.getByRole("button", { name: "装上 Jamendo（CC 音乐）" }).click();
  let dlg = p.getByRole("dialog", { name: "导入 1 个音源" });
  await dlg.waitFor({ timeout: 15000 });
  check(/Jamendo/.test(await dlg.innerText()), "确认框里应有 Jamendo");
  await dlg.getByRole("button", { name: "取消" }).click();
  await sleep(1200);
  check((await plugins()).length === 0, "取消确认后没有装");

  await sec.getByRole("button", { name: "装上 Jamendo（CC 音乐）" }).click();
  dlg = p.getByRole("dialog", { name: "导入 1 个音源" });
  await dlg.waitFor({ timeout: 15000 });
  await dlg.getByRole("button", { name: /^导入所选（1）$/ }).click();
  await sleep(2000);
  const list = await plugins();
  check(list.length === 1 && list[0].id === "jamendo-cc" && list[0].enabled, "装好并启用：" + JSON.stringify(list.map((x) => [x.id, x.enabled])));
  check(list[0]?.origin === "builtin", "来源记为 builtin：" + list[0]?.origin);
  check((await p.getByRole("dialog", { name: /Jamendo.*的设置$/ }).count()) === 0, "装好后不弹设置框");
  check(/已完成/.test(await sec.innerText()), "这一项显示已完成：" + (await sec.innerText()).replace(/\n/g, " "));
  check((await g.getByRole("button", { name: /装上 Jamendo|更新 Jamendo/ }).count()) === 0, "已装且同版本：入口消失");
  await shot("jamendo");
});

await T("W03", "导入配置：选 zip → 确认框 3+1 → 3 个音源启用、模型在用 → 进入 Agent 模式 → 刷新后不再出现", async ({ check, shot }) => {
  const g = guide();
  const chooser = p.waitForEvent("filechooser", { timeout: 12000 }).catch(() => null);
  await g.getByRole("button", { name: "选择文件", exact: true }).click();
  const ch = await chooser;
  check(!!ch, "「选择文件」应打开系统文件选择器");
  if (ch) await ch.setFiles({ name: "welcome.zip", mimeType: "application/zip", buffer: BUNDLE });
  const dlg = p.getByRole("dialog", { name: /^导入 3 个音源、1 个模型$/ });
  await dlg.waitFor({ timeout: 20000 });
  await dlg.getByLabel(/的模型名$/).fill("fake-mini");
  await sleep(300);
  await dlg.getByRole("radio", { name: /设为当前使用/ }).check();
  check((await dlg.getByRole("button", { name: /^导入所选（4）$/ }).innerText()) === "导入所选（4）", "3 个音源 + 1 个模型");
  await shot("confirm");
  await dlg.getByRole("button", { name: /^导入所选（4）$/ }).click();
  await sleep(3000);

  const list = await plugins();
  const mine = list.filter((x) => x.id.startsWith("e2ew"));
  check(mine.length === 3 && mine.every((x) => x.enabled), "三个音源都装好并启用：" + JSON.stringify(list.map((x) => [x.id, x.enabled])));
  check(list.some((x) => x.id === "jamendo-cc" && x.enabled), "先前装好的 Jamendo 仍在、仍启用");
  const cfg = await agentConfig();
  const svc = cfg.services.find((x) => x.model === "fake-mini");
  check(!!svc && cfg.active === svc.id && svc.hasKey === true, "导入的模型已保存并设为在用：" + JSON.stringify(cfg.services.map((x) => [x.model, x.id === cfg.active])));
  check((await api("/api/state/ui_mode")) === "agent", "界面模式是 Agent（R9）");
  check(await p.locator(".shell.agent").isVisible(), "窗口已切到 Agent 模式");
  check(/已完成/.test(await g.innerText()), "导入配置一项显示已完成");
  await g.getByRole("button", { name: "进入", exact: true }).click();
  await sleep(600);
  check(!(await g.isVisible().catch(() => false)), "「进入」关闭引导页");
  check((await api("/api/state/welcome_done")) === true, "关闭即写 welcome_done");

  await reload();
  check(!(await guide().isVisible().catch(() => false)), "刷新后不再出现引导页");
  check(await p.locator(".shell.agent").isVisible(), "Agent 模式仍保持着");
});

await T("W04", "跳过：设置里重新打开 → 跳过 → 刷新都不再出现；数据都在时（welcome_done 清掉）也不出现", async ({ check, shot }) => {
  await openGuide();
  check(await guide().isVisible(), "设置里的「重新打开首次启动引导」能打开它");
  await guide().getByRole("button", { name: "跳过，以后在设置里配" }).click();
  await guide().waitFor({ state: "hidden", timeout: 5000 }).catch(() => {}); // the closing transition
  check(!(await guide().isVisible().catch(() => false)), "跳过关闭引导页");
  await reload();
  check(!(await guide().isVisible().catch(() => false)), "跳过后刷新不再出现");

  // 已有音源/模型/本地文件夹：把 welcome_done 清成 null（GET 仍是 null），刷新仍不该出现
  await putState("welcome_done", null);
  await reload();
  check(!(await guide().isVisible().catch(() => false)), "已有数据的环境即使 welcome_done 未设也不出现");
});

await T("W05", "本机音乐：加 ~/Music → 走现有扫描、显示首数、这一项显示已完成", async ({ check, shot }) => {
  await openGuide();
  const g = guide();
  const add = g.getByRole("button", { name: /把 ~\/Music 加为本地音乐文件夹/ });
  await add.waitFor({ timeout: 10000 });
  await add.click();
  const st = await waitLocal(1);
  check(st.folders.includes(MUSIC), "文件夹已加入：" + JSON.stringify(st.folders));
  check(st.count === 1, "扫到 1 首：" + st.count);
  await sleep(1800); // the store's own poll catches up with the scan
  const sec = g.locator("section.item").filter({ has: p.getByRole("heading", { name: "本机音乐" }) });
  check(/已完成/.test(await sec.innerText()), "这一项显示已完成");
  check(/扫到 1 首/.test(await sec.innerText()), "显示扫描到的首数：" + (await sec.innerText()).replace(/\n/g, " "));
  const cfg = await api("/api/config");
  check(cfg.localFolders?.includes(MUSIC), "写进了 localFolders");
  check(cfg.platformOrder?.[0] === "local", "本地音乐排到优先级第一：" + JSON.stringify(cfg.platformOrder));
  await shot("local-music");
  await g.getByRole("button", { name: "进入", exact: true }).click();
  await sleep(500);
});

await T("W06", "外部客户端：预置两份配置 → 一次「全部接入」→ 两份都写入、原有条目与未知键保留、总开关开、下载仍关、不弹确认框", async ({ check, shot }) => {
  await openGuide();
  const g = guide();
  const sec = g.locator("section.item").filter({ has: p.getByRole("heading", { name: "已经在用别的 AI 客户端？" }) });
  await sec.waitFor({ timeout: 10000 });
  const before = await sec.innerText();
  check(/Claude Desktop/.test(before) && /Cursor/.test(before), "两个检测到的客户端都列出：" + before.replace(/\n/g, " ").slice(0, 160));
  check(before.includes(CLAUDE) && before.includes(CURSOR), "列出各自的配置文件路径");
  check(/加一条 opentone/.test(before) && /不能下载/.test(before), "说明会往这些文件里写什么、下载权限不变");
  check(/总开关/.test(before) && /一并打开/.test(before), "总开关关着时说明会一并打开");
  // 不点这个按钮：两份配置文件一个字节都不变（W00-W05 一路开着引导页也没有写过）
  check(
    fs.readFileSync(CLAUDE).equals(CLAUDE_ORIGINAL) && fs.readFileSync(CURSOR).equals(CURSOR_ORIGINAL),
    "不点「全部接入」时两份配置文件字节不变",
  );
  check((await api("/api/config")).mcp?.enabled !== true, "接入前外部 agent 总开关是关的");
  check((await sec.getByRole("button", { name: "一键接入" }).count()) === 0, "不再逐个「一键接入」");

  await sec.getByRole("button", { name: "全部接入" }).click();
  await sleep(300);
  check((await p.getByRole("dialog", { name: /接入/ }).count()) === 0, "点「全部接入」直接执行，不弹确认框");
  await sleep(2500);

  const claude = JSON.parse(fs.readFileSync(CLAUDE, "utf8"));
  check(claude.mcpServers?.other?.command === "/bin/echo", "Claude Desktop 的其它条目原样保留：" + JSON.stringify(claude.mcpServers));
  check(claude.keepMe === 7, "Claude Desktop 条目外未知键也保留");
  check(!!claude.mcpServers?.opentone, "Claude Desktop 多了 OpenTone 条目");
  const cursor = JSON.parse(fs.readFileSync(CURSOR, "utf8"));
  check(cursor.mcpServers?.existing?.command === "/bin/true", "Cursor 的其它条目原样保留：" + JSON.stringify(cursor.mcpServers));
  check(cursor.keepCursor === "yes", "Cursor 条目外未知键也保留");
  check(!!cursor.mcpServers?.opentone, "Cursor 多了 OpenTone 条目");

  const hub = await api("/api/config");
  check(hub.mcp?.enabled === true, "外部 agent 总开关变为开");
  check(hub.mcp?.allowDownload !== true, "下载权限仍是关");
  const after = await sec.innerText();
  check(/已完成/.test(after), "全部接入后这一节显示已完成：" + after.replace(/\n/g, " ").slice(0, 120));
  check(/已接入/.test(after) && /重启 Claude Desktop/.test(after), "逐个列出结果，并保留重启 Claude Desktop 的提示");
  await shot("mcp-all");
  await g.getByRole("button", { name: "进入", exact: true }).click();
  await sleep(500);
});

await T("W07", "手机视口（390 × 844）：引导页与导入确认框可用、底部弹层、不横向溢出", async ({ check, shot }) => {
  await putState("ui_mode", "app");
  await p.setViewportSize({ width: 390, height: 844 });
  await openGuide(true);
  const g = guide();
  check(await g.isVisible(), "手机宽度下引导页出现");
  check(!(await overflowsX(p)), "引导页不横向溢出");
  const box = await g.boundingBox();
  check(!!box && box.width >= 380, "底部弹层占满宽度：" + JSON.stringify(box));
  await shot("phone-guide");

  const chooser = p.waitForEvent("filechooser", { timeout: 12000 }).catch(() => null);
  await g.getByRole("button", { name: "选择文件", exact: true }).click();
  const ch = await chooser;
  check(!!ch, "手机上也能打开文件选择器");
  if (ch) await ch.setFiles({ name: "welcome.zip", mimeType: "application/zip", buffer: BUNDLE });
  const dlg = p.getByRole("dialog", { name: /^导入 3 个音源、1 个模型$/ });
  await dlg.waitFor({ timeout: 20000 });
  check(await dlg.getByRole("button", { name: /^导入所选/ }).isVisible(), "确认框的按钮常驻可见");
  check(!(await overflowsX(p)), "确认框不横向溢出");
  await shot("phone-confirm");
  await dlg.getByRole("button", { name: "取消" }).click();
  await sleep(500);
  await p.getByRole("button", { name: "跳过，以后在设置里配" }).click().catch(() => {});
  await sleep(300);
});

await b.close().catch(() => {});
await finish();
