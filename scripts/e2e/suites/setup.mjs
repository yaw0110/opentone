// 设置导入（O1b / R4）：可复用的导入控件、全应用唯一的导入确认框、设置页「添加音源」走同一流程、
// 还没有音源时直接打开导入控件。不依赖引导页（O1d）。
// 环境：S_SOURCES=0（一个音源都没有），S_MODEL=fake（环境里只有一个假模型服务，导入的那些不是它），S_LOOP=1。
// 文件经真实的文件选择器交给控件（Playwright 的 setFiles，字节原样到达，两内核实测过）。「从链接」不联网：只验
// http 被拒与取不到时说得出原因；取回清单与 zip 的成功路径由 Go 测试（internal/api、internal/setup）覆盖。
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import zlib from "node:zlib";
import { launch, runner, setMode, URL0, api, FAKE_PORT, finish, sleep, overflowsX, DATA } from "../lib/harness.mjs";
import { demoPlugin } from "../fake/plugins.mjs";
// zip 用 Node 自带的 zlib 现场拼（stored，不压缩）。

/** storedZip 的一行指令：名、内容、本地头偏移、CRC 与长度（中央目录要）。 */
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

/** makeZip: stored（不压缩）的小 zip；UTF-8 名字，中央目录从真实的局部头偏移算起。 */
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

const kind = process.argv[2] || "chromium";
const R = runner(kind);
const HOOK = `http://127.0.0.1:${FAKE_PORT}`;
const AUTH = "sk-e2e-setup-auth-0123456789"; // 只在请求里出现，断言它不出现在任何响应与日志里

const plugins = async () => (await api("/api/plugins")).plugins;
const agentConfig = () => api("/api/agent/config");
const platforms = () => api("/api/platforms");
/** 设置页的「音源」一节（p 是旧的变量时也取页面上当前的那一个）。 */
const section = () => p.locator('section[aria-labelledby="plugins-h"]');
const dialog = (p, title) => p.getByRole("dialog", { name: title });
const importBtn = (p) => p.getByRole("button", { name: /^导入所选（\d+）$/ });

/** 一次 zip 里的三样东西：清单（相对路径指向包内插件）、3 个假音源、一份带模型的 .env（没有模型名：待选）。 */
const BUNDLE_IDS = [["e2ez1", "打包音源一"], ["e2ez2", "打包音源二"], ["e2ez3", "打包音源三"]];
const MANIFEST_JSON = JSON.stringify({
  desc: "e2e 的一套音源",
  plugins: BUNDLE_IDS.map(([id], i) => ({ name: `清单第 ${i + 1} 个`, url: `./plugins/${id}.js`, version: "1.0.0" })),
});
const MODELS_ENV = `# e2e 的模型\nOPENAI_API_KEY=${AUTH}\nOPENAI_BASE_URL=${HOOK}/v1\n`;
const bundlePlugin = (id, name, tag) => demoPlugin(FAKE_PORT, { id, name, tag });
/** 那个 zip：清单 + 3 个假音源 + 一份带模型的 .env（没有模型名：待选）。两次填出来，字节相同。 */
function makeBundle() {
  const files = { "manifest.json": MANIFEST_JSON, "models.env": MODELS_ENV };
  BUNDLE_IDS.forEach(([id, name], i) => (files[`plugins/${id}.js`] = bundlePlugin(id, name, `Z${i + 1}`)));
  return makeZip(files);
}
const BUNDLE = makeBundle();
const ENV_TEXT = `OPENAI_API_KEY=${AUTH}\nOPENAI_BASE_URL=${HOOK}/v1\n`;

let { b, ctx, p } = await launch(kind);
const page = () => p;
p.on("pageerror", (e) => console.log("INFO pageerror " + String(e).slice(0, 400)));
/**
 * 第几遍：两个内核共用一套环境，第二个内核（PHASE=bare）把整个过程重走一遍（数据是第一个内核留下的）。
 */
const PHASE = process.env.PHASE || "";
let progress = "";
const T = (id, title, fn) =>
  R.test(id, title, ({ check, shot }) => {
    checkHelper = check;
    progress = id + ": start";
    return fn({ check, shot });
  }, page);
/** 当前用例的 check（辅助函数里用；每个用例开始前由 T 换成那一条的）。 */
let checkHelper = () => true;
/** 上一件事留下的确认框（S02 起的，S03 取消它）。 */
let pending = null;
/** 第二个内核（PHASE=bare）接着第一遍的数据：S00 先跳过，S04 导入之后由 S00b 再看空状态。 */
const BARE = process.env.PHASE === "bare";

/** 设置页的「音源」一节。 */
async function settingsPage() {
  await p.goto(URL0 + "#/settings");
  await setMode(p, "App");
  await p.locator('section[aria-labelledby="plugins-h"]').waitFor({ state: "attached", timeout: 15000 });
  await pluginsSection();
  await sleep(400);
}

/** 「添加音源」菜单里选一路：三项都打开同一个导入控件。 */
async function addBy(way) {
  await waitAddEnabled();
  await section().getByRole("button", { name: "添加音源" }).click();
  await p.getByRole("menuitem", { name: way }).click();
  await sleep(400);
}

/** 「添加音源」在控件收起后的一小会儿是灰的（列表正在重载）：等它能点，别在一个灰按钮上点。 */
async function waitAddEnabled() {
  const addBtn = section().getByRole("button", { name: "添加音源" });
  for (let i = 0; i < 50; i++) {
    if (await addBtn.isEnabled().catch(() => false)) return;
    await sleep(200);
  }
}

async function pickFile(buf, name, shot) {
  const chooser = p.waitForEvent("filechooser", { timeout: 12000 }).catch(() => null);
  // 用户不会在控件刚消失、列表还在重载时再点一下：等「添加音源」能点
  await waitAddEnabled();
  const item = p.getByRole("menuitem", { name: "从文件" });
  // 菜单挂到 body 上（Teleport）：一整页去找那一项。手机宽度下上一路刚收起时第一下偶尔落空，再点一次
  for (let i = 0; i < 2 && !(await item.isVisible().catch(() => false)); i++) {
    await section().getByRole("button", { name: "添加音源" }).click({ timeout: 20000 });
    await item.waitFor({ timeout: 3000 }).catch(() => {});
  }
  try {
    await item.click({ timeout: 5000 });
  } catch {
    // 手机宽度下菜单偶尔在点下去的那一刻被重排（Chromium）：关掉重开再点一次
    await p.keyboard.press("Escape");
    await sleep(300);
    await section().getByRole("button", { name: "添加音源" }).click({ timeout: 20000 });
    await item.click({ timeout: 10000 });
  }
  await shot?.(`control-${name}`);
  const c = await chooser;
  if (!c) {
    checkHelper(false, "「从文件」直接打开系统文件选择器");
    return;
  }
  const mimeType = name.endsWith(".zip") ? "application/zip" : "text/plain";
  await c.setFiles({ name, mimeType, buffer: Buffer.from(buf) });
}

/** 收起控件：打开着的时候再选一次同一路就收起了（控件回到「选择文件」）。 */
async function openControl(way) {
  await addBy(way);
  await section().getByRole("button", { name: "选择文件" }).waitFor({ timeout: 10000 });
}

await p.goto(URL0);
await sleep(1500);
setInterval(() => { if (progress) console.log("INFO at " + progress + " hash=" + (p.url().split("#")[1] || "")); }, 3000).unref();

await T("S00", "从零开始：还没有音源，三个空状态（搜索、榜单、歌单广场）都引导去导入音源", async ({ check, shot }) => {
  await setMode(p, "App");
  if (BARE) {
    // 第二个内核：第一遍已经装上、导入了，空状态不在了（这一遍在 S04 之后由 S00b 再验一次）
    check((await platforms()).length > 0, "第二个内核接着第一遍的数据：已经有音源，空状态不出现");
    return;
  }
  check((await platforms()).length === 0, "环境从零开始：一个音源都没有");
  for (const [hash, name] of [["#/search", "search"], ["#/toplist", "toplist"], ["#/playlists", "playlists"]]) {
    await p.goto(URL0 + hash);
    await sleep(1200);
    const main = await p.locator("main").innerText().catch(() => "");
    check(/还没有音源/.test(main), `${name}：应提示还没有音源：` + main.replace(/\n/g, " ").slice(0, 160));
    check(await p.getByRole("button", { name: "导入音源" }).isVisible(), `${name}：应有「导入音源」`);
    await shot("no-sources-" + name);
  }
});

await T("S00b", "空状态里的「导入音源」就地打开导入控件（选文件 / 粘贴文本 / 从链接），粘贴文本与从链接各展开各自的一路；收起不关掉控件", async ({ check, shot }) => {
  await p.goto(URL0 + "#/search");
  await sleep(1200);
  await p.getByRole("button", { name: "导入音源" }).click();
  const box = p.locator(".no-sources .import");
  await box.waitFor({ timeout: 5000 });
  for (const name of ["选择文件", "粘贴文本", "从链接"]) {
    check(await box.getByRole("button", { name, exact: true }).isVisible(), `控件里应有「${name}」`);
  }
  check(/认得的：/.test(await p.locator(".no-sources").innerText()), "控件应列出认得的格式");
  await shot("no-sources-open");
  // 粘贴文本：多行输入框展开，「收起」把它收起来
  await box.getByRole("button", { name: "粘贴文本", exact: true }).click();
  check(await box.getByRole("textbox", { name: "粘贴配置文本" }).isVisible(), "「粘贴文本」应展开多行输入框");
  await box.locator("button", { hasText: "收起" }).click();
  check(!(await box.getByRole("textbox", { name: "粘贴配置文本" }).isVisible()), "「收起」把输入框收起来");
  check(await box.getByRole("button", { name: "选择文件", exact: true }).isVisible(), "收起之后控件还在（回到选择文件），没有关掉");
  // 从链接：链接输入框
  await box.getByRole("button", { name: "从链接", exact: true }).click();
  check(await box.getByRole("textbox", { name: "配置文件的链接" }).isVisible(), "「从链接」应展开链接输入框");
  await box.getByRole("button", { name: "从链接", exact: true }).click();
  check(!(await box.getByRole("textbox", { name: "配置文件的链接" }).isVisible()), "再点一次收起这一路");
  // 旁边去设置的入口
  check(await p.getByRole("link", { name: "或者去设置里管理音源" }).isVisible(), "应有去设置页的入口");
});

/** 音源一节真的显示了：它的 vue-tsc 类型在时调的 plugins.load() 完成才显示（不看到它就去点「添加音源」，那一下落在空页面上）。 */
async function pluginsSection() {
  const ready = section().locator(".blurb");
  for (let i = 0; i < 40 && !(await ready.isVisible().catch(() => false)); i++) await sleep(250);
}

await T("S01", "设置页「添加音源」：从文件直接开系统文件选择器，粘贴文本与从链接打开同一个控件", async ({ check, shot }) => {
  // 新开一次浏览器：上一个用例（空状态）的窗口里正在刷新设置，同一个页面上换上下文会被那一次刷新打架
  await b.close();
  await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
  ({ b, ctx, p } = await launch(kind));
  p.on("pageerror", (e) => console.log("INFO pageerror " + String(e).slice(0, 300)));
  await p.goto(URL0 + "#/settings");
  await p.getByRole("radio", { name: "App", exact: true }).waitFor({ timeout: 20000 });
  await sleep(1500);
  await settingsPage();
  await section().getByRole("button", { name: "添加音源" }).click();
  await sleep(500);
  const items = await p.getByRole("menuitem").allInnerTexts();
  check(items.join(",") === "从文件,粘贴文本,从链接,装上 Jamendo（CC 音乐）", "添加菜单：" + items.join(","));
  await shot("menu");
  await p.keyboard.press("Escape"); // close the menu: addBy opens it again
  await sleep(300);
  const watcher = p.waitForEvent("filechooser", { timeout: 10000 }).catch(() => null);
  await addBy("从文件");
  const ch = await watcher;
  if (!ch) console.log("INFO S01: no picker; menus now " + JSON.stringify(await p.getByRole("menuitem").allInnerTexts().catch(() => "?")) + " url " + p.url());
  check(!!ch, "「从文件」应直接打开文件选择器");
  await section().getByRole("button", { name: "选择文件" }).waitFor({ timeout: 10000 });
  const accept = await section().getByLabel("选择要导入的文件").getAttribute("accept");
  check([".js", ".json", ".zip", ".toml", ".yaml", ".yml", ".env", ".txt"].every((x) => accept.split(",").includes(x)), "accept 应含 .js/.json/.zip/.toml/.yaml/.yml/.env/.txt：" + accept);
  try {
    if (ch) await ch.setFiles([]);
  } catch (e) {
    console.log("INFO S01: closing the picker: " + String(e).slice(0, 120));
  }
  await sleep(400);
  // 从另一项打开：同一个控件（同一个文件输入框），文件选择器不弹
  await addBy("粘贴文本");
  check(await section().getByRole("textbox", { name: "粘贴配置文本" }).isVisible(), "「粘贴文本」打开的是同一个控件");
  check((await section().getByLabel("选择要导入的文件").count()) === 1, "页面上只有一个导入控件");
  await addBy("从链接");
  check(await section().getByRole("textbox", { name: "配置文件的链接" }).isVisible(), "「从链接」也是同一个控件");
  await shot("control");
  // 收起这一路：控件回到「选择文件」，没有关掉
  await section().locator("button", { hasText: "收起" }).click();
  check(await section().getByRole("button", { name: "选择文件", exact: true }).isVisible(), "收起之后控件还在");
});

await T("S02", "选一个 zip（清单 + 3 个音源 + 带模型的 .env）：确认框列出 3+1，新音源全勾、没有模型名的服务不能勾", async ({ check, shot }) => {
  await settingsPage();
  await pickFile(BUNDLE, "bundle.zip", shot);
  const dlg = dialog(p, /^导入 3 个音源、1 个模型/);
  await dlg.waitFor({ timeout: 20000 });
  pending = dlg;
  const t = await dlg.innerText();
  check(/e2e 的一套音源/.test(t), "导入的名字取包内清单的 desc：" + t.replace(/\n/g, " ").slice(0, 160));
  check(["打包音源一", "打包音源二", "打包音源三"].every((n) => t.includes(n)), "三个音源以插件头里的名字为准");
  check(/带 Key/.test(t) && /需要填写：Token/.test(t), "每个音源要填的设置项（Token）与模型的「带 Key」");
  check(!t.includes(AUTH), "确认框里不应出现 Key");
  check(/第三方代码，OpenTone 不提供也不审核/.test(t), "应有第三方警示");
  check(!/没认出的/.test(t), "这一包里的文件都认得出来：" + t.replace(/\n/g, " ").slice(-200));
  const boxes = dlg.getByRole("checkbox");
  check((await boxes.count()) === 4, "应有 4 个勾选框：" + (await boxes.count()));
  check((await boxes.nth(0).isChecked()) && (await boxes.nth(1).isChecked()) && (await boxes.nth(2).isChecked()), "三个新音源默认都勾上");
  check(!(await boxes.nth(3).isChecked()) && (await boxes.nth(3).isDisabled()), "没有模型名的服务不勾、不能勾");
  check((await importBtn(p).innerText()) === "导入所选（3）", "计数 3：" + (await importBtn(p).innerText()));
  await dlg.getByLabel(/的模型名$/).pressSequentially("fake-mini");
  await sleep(300);
  check((await boxes.nth(3).isChecked()) && (await importBtn(p).innerText()) === "导入所选（4）", "填了模型名就勾上、计入 4：" + (await importBtn(p).innerText()));
  await dlg.getByRole("checkbox", { name: "导入 打包音源二" }).uncheck();
  check((await importBtn(p).innerText()) === "导入所选（3）", "取消一项后 3：" + (await importBtn(p).innerText()));
  await dlg.getByRole("checkbox", { name: "导入 打包音源二" }).check();
  await sleep(300);
  check((await importBtn(p).innerText()) === "导入所选（4）", "再勾上回到 4");
  await shot("confirm");
});

await T("S03", "取消：什么都没装（音源仍是 0，也没多出模型服务）", async ({ check, shot }) => {
  let dlg = pending;
  if (!dlg || !(await dlg.isVisible())) {
    // 没有留着的确认框（例如单独跑 S03）：自己起一个
    await settingsPage();
    await pickFile(BUNDLE, "bundle.zip", shot);
    dlg = dialog(p, /^导入 3 个音源、1 个模型/);
    await dlg.waitFor({ timeout: 20000 });
  }
  pending = null;
  const before = (await agentConfig()).services.length;
  await dlg.getByRole("button", { name: "取消" }).click();
  await sleep(1200);
  check((await plugins()).length === 0, "取消后没有音源");
  check((await agentConfig()).services.length === before, "取消后没有多出模型服务");
  check(!(await section().innerText()).includes("打包音源"), "设置页列表里也没有");
});

await T("S04", "导入：3 个音源装好并启用，模型保存并设为在用；结果与设置页都说得清楚", async ({ check, shot }) => {
  await settingsPage();
  await pickFile(BUNDLE, "bundle.zip", shot);
  const dlg = dialog(p, /^导入 3 个音源、1 个模型/);
  await dlg.waitFor({ timeout: 20000 });
  check(/现在没有任何服务在用才会自动使用第一个/.test(await dlg.innerText()), "确认框应说明没有服务在用时自动使用第一个");
  await dlg.getByLabel(/的模型名$/).pressSequentially("fake-mini");
  await sleep(300);
  // 单选「设为当前使用」：环境里本来就有一个在用的服务（假模型），不选它就不会换成导入的这个
  await dlg.getByRole("radio", { name: /设为当前使用/ }).check();
  // 可选的「测试」：用导入暂存里的 Key 连一次（Key 不出 sidecar）
  await dlg.getByRole("button", { name: "测试" }).click();
  const testLine = dlg.locator(".test-line [role=status]");
  await testLine.waitFor({ timeout: 20000 }).catch(() => {});
  const testText = await testLine.innerText().catch(() => "");
  check(/连得上/.test(testText), "「测试」应说这个服务连得上：" + testText);
  check((await importBtn(p).innerText()) === "导入所选（4）", "4 项");
  await importBtn(p).click();
  await sleep(2500);
  // 结果：toast 与设置页列出什么（先看，再刷新页面）
  const toastText = await p.locator(".toasts").innerText().catch(() => "");
  const sec = await section().innerText();
  const list = await plugins();
  const mine = list.filter((x) => x.id.startsWith("e2ez"));
  check(mine.length === 3 && mine.every((x) => x.enabled && x.running), "三个音源都装好并启用：" + JSON.stringify(list.map((x) => [x.id, x.enabled, x.running])));
  check(mine.every((x) => x.createdBy === "user"), "安装人是 user");
  check(mine.every((x) => x.origin === "file"), "来源是本机文件：" + JSON.stringify(mine.map((x) => x.origin)));
  const cfg = await agentConfig();
  const svc = cfg.services.find((x) => x.model === "fake-mini");
  check(svc && cfg.active === svc.id && cfg.services.some((x) => x.model === "fake-e2e"), "导入的模型服务已保存并设为在用（环境自带的那个仍保存着、不再在用）：" + JSON.stringify(cfg.services.map((x) => [x.model, x.id === cfg.active])));
  check(svc && svc.baseURL === `${HOOK}/v1`, "服务地址与选定的模型名：" + JSON.stringify(svc));
  check(svc && svc.hasKey === true, "带上了 Key（只回 hasKey）");
  const plats = await platforms();
  check(["e2ez1", "e2ez2", "e2ez3"].every((id) => plats.some((x) => x.id === id && x.plugin)), "平台列表里三个都在（插件）");
  check(/已导入 3 个音源、1 个模型/.test(toastText), "应有一条成功 toast：" + toastText.replace(/\n/g, " "));
  check(/刚导入的/.test(sec) && /（Token）/.test(sec) && /还要填写设置才能用/.test(sec), "设置页应提示哪些音源还要填设置：" + sec.replace(/\n/g, " ").slice(0, 300));
  check(await dlg.isHidden().catch(() => true), "确认框已关闭");
  await shot("imported");
  // 这个套件一开始就 PUT 了 ui_mode=app（用户选过），所以导入带模型也不会自动切 Agent（O1d R9 只动没选过的用户）
  check(await p.getByRole("radio", { name: "App", exact: true }).isChecked(), "导入之后界面模式不变（仍是 App）");
  // 结果不被再显示一遍：设置页再来一次时只列出已装的音源，没有「刚导入的」
  await p.reload();
  await sleep(1500);
  await settingsPage();
  const again = await section().innerText();
  check(!/刚导入的/.test(again), "重新进设置页时不再提示「刚导入的」（结果只属于那一次导入）：" + again.replace(/\n/g, " ").slice(0, 200));
});

await T("S05", "同一个服务被再次导入时不新增、旧 Key 保留：只带地址的一份 →「将更新已有服务」「不带 Key」，测试仍连得上", async ({ check }) => {
  await p.reload();
  await sleep(1500);
  await settingsPage();
  const box5 = section().getByRole("textbox", { name: "粘贴配置文本" });
  if (!(await box5.isVisible().catch(() => false))) await openControl("粘贴文本");
  // 同地址同模型名的一份，不带 Key：地址与模型名照 S04 导入的那个来（OPENAI_* 是 OpenAI 自己的服务，
  // 用别的键名要 XXX_BASE_URL / XXX_MODEL 成对）
  await box5.fill(`# 没有 Key 的一份\nBUNDLE_BASE_URL=${HOOK}/v1\nBUNDLE_MODEL=fake-mini\n`);
  await section().getByRole("button", { name: "识别" }).click();
  const dlg = dialog(p, "导入 1 个模型");
  await dlg.waitFor({ timeout: 20000 });
  await sleep(500);
  if (await dlg.getByLabel(/的模型名$/).count()) await dlg.getByLabel(/的模型名$/).pressSequentially("fake-mini");
  await sleep(800); // 勾上之后「设为当前使用」才出现
  const t = await dlg.innerText();
  check(t.includes("将更新已有服务"), "同地址同模型名：标「将更新已有服务」");
  // 本机服务（回环地址）从来不需要 Key：确认框写的是更要紧的那一句
  check(t.includes("不带 Key") || t.includes("不需要 Key"), "这一份没带 Key：" + t);
  await dlg.getByRole("button", { name: "测试" }).click();
  const testLine = dlg.locator(".test-line [role=status]");
  await testLine.waitFor({ timeout: 20000 }).catch(() => {});
  const testText = await testLine.innerText().catch(() => "");
  check(/连得上/.test(testText), "旧 Key 保留着（这份不带 Key，用它仍连得上）：" + testText);
  await importBtn(p).click();
  await sleep(2500);
  const cfg = await agentConfig();
  check(cfg.services.filter((x) => x.model === "fake-mini").length === 1 && cfg.services.some((x) => x.model === "fake-mini" && x.hasKey), "没有新增重复服务，Key 还在：" + JSON.stringify(cfg.services.map((x) => [x.model, x.hasKey])));
  const kept = (await plugins()).filter((x) => x.id.startsWith("e2ez"));
  check(kept.length === 3 && kept.every((x) => x.enabled), "三个音源仍启用（刷新后仍在）");
});

await T("S06", "Key 不外露：sidecar 日志、接口响应里都没有 Key（只有 hasKey）", async ({ check }) => {
  const logFile = path.join(DATA, "logs", "sidecar.log");
  const log = fs.existsSync(logFile) ? fs.readFileSync(logFile, "utf8") : "";
  check(log.length > 0, "应找到 sidecar 日志：" + logFile);
  check(!log.includes(AUTH), "sidecar 日志里不应出现导入的 Key");
  const batch = log.split("\n").find((l) => /setup: imported 3\/3 plugins, 1\/1 models by user/.test(l)) ?? "";
  check(batch !== "", "日志只记导入了几项、谁确认的：" + batch.slice(0, 120));
  const cfgText = JSON.stringify(await agentConfig());
  check(!cfgText.includes(AUTH) && /"hasKey":true/.test(cfgText), "GET /api/agent/config 只有 hasKey，没有 Key");
  check(!JSON.stringify(await plugins()).includes(AUTH), "插件列表里没有 Key");
});

await T("S07", "再导入一遍同样的包：确认框里是「重新安装」，默认勾上；点「取消」什么都不装", async ({ check, shot }) => {
  await settingsPage();
  await pickFile(BUNDLE, "bundle.zip", shot);
  const dlg = dialog(p, /^导入 3 个音源、1 个模型/);
  await dlg.waitFor({ timeout: 20000 });
  const t = await dlg.innerText();
  check((t.match(/重新安装/g) || []).length === 3, "三个音源都标「重新安装」：" + t.replace(/\n/g, " ").slice(0, 200));
  check(await dlg.getByRole("checkbox").first().isChecked(), "重新安装默认勾上");
  await shot("reinstall");
  const before = { plugins: (await plugins()).length, services: (await agentConfig()).services.length };
  await dlg.getByRole("button", { name: "取消" }).click();
  await sleep(1200);
  check((await plugins()).length === before.plugins && (await agentConfig()).services.length === before.services, "取消后数量不变");
});

await T("S08", "合并文件（3 个音源在一个 .js 里）：确认框列出 3 个，导入后装好并启用", async ({ check, shot }) => {
  const merged = ["e2em1", "e2em2", "e2em3"].map((id, i) => demoPlugin(FAKE_PORT, { id, name: `合并音源${i + 1}`, tag: `M${i + 1}` })).join("\n");
  await settingsPage();
  await pickFile(Buffer.from(merged, "utf8"), "merged.js", shot);
  const dlg = p.getByRole("dialog", { name: /^导入 3 个音源$/ });
  await dlg.waitFor({ timeout: 20000 });
  const t = await dlg.innerText();
  check(["合并音源1", "合并音源2", "合并音源3"].every((n) => t.includes(n)), "应列出三个音源：" + t.replace(/\n/g, " ").slice(0, 200));
  check((await dlg.getByRole("checkbox").count()) === 3, "3 个勾选框");
  await shot("merged");
  await importBtn(p).click();
  await sleep(2500);
  const got = (await plugins()).filter((x) => x.id.startsWith("e2em"));
  check(got.length === 3 && got.every((x) => x.enabled && x.running), "确认后三个都装好并启用：" + JSON.stringify(got.map((x) => [x.id, x.running])));
  check(!(await agentConfig()).services.some((x) => /^merged/.test(x.name ?? "")), "这次没有带模型，服务没多");
});

await T("S09", "从链接：http 被拒；https 但取不到时说得出原因、什么都不装", async ({ check, shot }) => {
  await settingsPage();
  // 独立跑也成立：控件开着就用它的「从链接」，没开就打开；两处都从链接输入框清空开始
  const linkBox = () => section().getByRole("textbox", { name: "配置文件的链接" });
  if (!(await linkBox().isVisible().catch(() => false))) {
    if (await section().getByRole("textbox", { name: "粘贴配置文本" }).isVisible().catch(() => false)) await section().locator("button", { hasText: "收起" }).click();
    await openControl("从链接");
  }
  const box2 = linkBox();
  // http 先被拒（只收 https）：错误出现在控件里
  await box2.fill("http://plugins.example.com/x.js"); // 非本机的 http：无论回环开关都被拒
  await section().getByRole("button", { name: "识别" }).click();
  const alert = section().locator(".import [role=alert]");
  try {
    await alert.waitFor({ timeout: 20000 });
  } catch (e) {
    console.log("INFO S09 no alert: " + String(e).slice(0, 120));
  }
  check(/https/.test(await alert.innerText().catch(() => "")), "http 链接被拒并说要 https：" + (await alert.innerText().catch(() => "")));
  // 真的去下载：一条解析不到的链接（*.invalid，RFC 2606，DNS 必失败）给出原因，不是导入
  await box2.fill("https://nowhere.invalid/x.js");
  await section().getByRole("button", { name: "识别" }).click();
  await sleep(3000);
  const dnsErr = await section().locator('[role="alert"]').last().innerText().catch(() => "");
  check(/下载|解析|host|失败|取不到|连不上/.test(dnsErr), "下载不到时说得出原因：" + dnsErr);
  await shot("link-error");
  check((await plugins()).filter((x) => x.id.startsWith("e2elink")).length === 0, "取不到就什么都没装");
});

await T("S10", "粘贴文本（.env，只有地址和 Key、没有模型名）：needsModel 未选不能勾；「从服务取模型名」用导入的 Key 拿到名单；选中后可导入", async ({ check, shot }) => {
  await settingsPage();
  await openControl("粘贴文本");
  await section().getByRole("textbox", { name: "粘贴配置文本" }).fill(ENV_TEXT);
  await section().getByRole("button", { name: "识别" }).click();
  const dlg = dialog(p, "导入 1 个模型");
  await dlg.waitFor({ timeout: 20000 });
  await sleep(400);
  const nameBox = dlg.getByLabel(/的模型名$/);
  check(await nameBox.isVisible(), "模型名应可以手填");
  const cb = dlg.getByRole("checkbox").first();
  check(!(await cb.isChecked()), "没选模型名时不勾");
  check(await cb.isDisabled(), "没选模型名时勾选框不能用");
  check(await importBtn(p).isDisabled(), "没选模型名时「导入所选（0）」不能点");
  check((await importBtn(p).innerText()) === "导入所选（0）", "计数为 0：" + (await importBtn(p).innerText()));
  // 取模型名：POST /api/agent/models，用导入暂存里的 Key（假服务器记下它收到的 Authorization）
  await dlg.getByRole("button", { name: /取模型名/ }).click();
  await sleep(2000);
  const last = await fetch(`http://127.0.0.1:${FAKE_PORT}/models-last-auth`).then((r) => r.json());
  check(last.authorization === `Bearer ${AUTH}`, "列模型名用的是导入带的那把 Key（Key 不出 sidecar）：" + JSON.stringify(last));
  check((await nameBox.getAttribute("list")) !== null, "取到名单后模型名有候选");
  await shot("needs-model");
  await nameBox.fill("");
  await sleep(200);
  check(!(await cb.isChecked()) && (await importBtn(p).innerText()) === "导入所选（0）", "清空模型名又回到不能导入");
  await nameBox.fill("fake-mini");
  await sleep(300);
  check(await cb.isChecked(), "填了模型名就勾上");
  check((await importBtn(p).innerText()) === "导入所选（1）", "计数为 1：" + (await importBtn(p).innerText()));
  await importBtn(p).click();
  await sleep(2500);
  const cfg = await agentConfig();
  const svc = cfg.services.find((s) => s.baseURL === `${HOOK}/v1` && s.model === "fake-mini");
  check(!!svc, "模型名用手填的那个保存了");
  check(svc && cfg.active === svc.id, "并设为在用");
});

await T("S11", "没认出：垃圾文本给出说人话的原因，并列出认得的格式", async ({ check, shot }) => {
  await settingsPage();
  if (!(await section().getByRole("textbox", { name: "粘贴配置文本" }).isVisible().catch(() => false))) await openControl("粘贴文本");
  const form = section().locator("form.paste");
  await form.waitFor({ timeout: 10000 });
  await section().getByRole("textbox", { name: "粘贴配置文本" }).fill("这是一篇普通的文章，没有任何配置。");
  await form.evaluate((el) => el.requestSubmit()); // like pressing Enter in the box
  const alert = section().locator('[role="alert"]');
  await alert.waitFor({ timeout: 20000 }).catch(() => {});
  const err = await alert.innerText().catch(() => "");
  check(/没认出/.test(err) && /认得的格式/.test(err), "应说明没认出与认得的格式：" + err);
  await shot("unrecognised");
});

await b.close();
await T("S12", "手机视口：设置页打开导入控件、选 zip，确认框是底部面板、列表可滚、按钮常驻底部、不横向溢出", async ({ check, shot }) => {
  // 新开一次手机宽度的浏览器（上一个用例是桌面宽度的）
  await b.close();
  ({ b, ctx, p } = await launch(kind, { viewport: { width: 400, height: 860 }, ctx: { hasTouch: true, isMobile: kind !== "webkit" ? true : undefined } }));
  p.on("pageerror", (e) => console.log("INFO pageerror " + String(e).slice(0, 300)));
  // 手机上侧栏收在抽屉里（模式开关随侧栏一起）：模式直接写 state，等于用户之前在桌面上选过 App
  await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
  await p.goto(URL0 + "#/settings");
  await section().waitFor({ timeout: 15000 });
  await sleep(600);
  check(!(await overflowsX(p)), "设置页不应横向溢出");
  // 粘贴文本：「添加音源」菜单一项、同一个控件、多行输入框
  await addBy("粘贴文本");
  check(await section().getByRole("textbox", { name: "粘贴配置文本" }).isVisible(), "手机上的「粘贴文本」是同一个控件");
  check(!(await overflowsX(p)), "导入控件在手机上不横向溢出");
  await shot("phone-control");
  // 收起这一路：控件回到「选择文件」，不往下走
  await section().locator("button", { hasText: "收起" }).click();
  await sleep(300);
  // 「从文件」：选择器弹出、控件挂上（从文件这一路在这里就用的它）
  await pickFile(BUNDLE, "bundle.zip", shot);
  const dlg = dialog(p, /^导入 3 个音源、1 个模型/);
  await dlg.waitFor({ timeout: 20000 });
  await sleep(600); // the pop animation starts at scale(0.98)
  const box = await dlg.boundingBox();
  check(box && Math.abs(box.y + box.height - 860) < 4 && box.width >= 396, "确认框应贴底、满宽：" + JSON.stringify(box));
  const btn = await importBtn(p).boundingBox();
  check(btn && btn.y + btn.height <= 861 && btn.y > 860 - 160, "按钮应在底部一屏内：" + JSON.stringify(btn));
  const scrollable = await dlg.locator(".body").evaluate((el) => el.scrollHeight > el.clientHeight + 1);
  check(scrollable, "列表应可滚动");
  check(!(await overflowsX(p)), "确认框打开时不应横向溢出");
  await shot("phone-confirm");
  await importBtn(p).click();
  await sleep(2500);
  check((await plugins()).filter((x) => x.id.startsWith("e2ez")).length === 3, "手机上也能装上（没填模型名，这次是 3 个音源）");
  check(!(await overflowsX(p)), "装完不横向溢出");
  const toastText = await p.locator(".toasts").innerText().catch(() => "");
  check(/已导入 3 个音源/.test(toastText), "手机上也给出结果：" + toastText.replace(/\n/g, " "));
});

await b.close();
finish();
