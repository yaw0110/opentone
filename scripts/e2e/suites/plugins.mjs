// 音源插件（P2）：设置里导入、确认框、设置项、搜索与播放、停用、AI 安装必弹确认框、卸载、手机宽度。
// 手动安装（从文件 / 粘贴文本 / 从链接）从 O1b 起走设置导入的控件与确认框（SetupImportDialog，标题「导入 1 个音源」；
// 这里只验它能装上，导入本身的细节在 setup 套件）；AI 安装仍用 PluginInstallDialog。
// 测试插件只有假数据（fake/plugins.mjs）；音频来自本机假服务器，所以 sidecar 带 --plugin-allow-loopback（run.sh 的 S_LOOP）。
import { launch, runner, setMode, URL0, api, FAKE_PORT, finish, sleep, overflowsX } from "../lib/harness.mjs";
import { say, waitText } from "../lib/agent-ui.mjs";
import { demoPlugin, multiSourcePlugin } from "../fake/plugins.mjs";

const kind = process.argv[2] || "chromium";
const R = runner(kind);
await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
let { b, ctx, p } = await launch(kind);
const page = () => p;
const T = (id, title, fn) => R.test(id, title, fn, page);
const NAME = "E2E 测试音源";
const SRC = demoPlugin(FAKE_PORT);
const PACK_NAME = "E2E 测试音源包";
const PACK = multiSourcePlugin(FAKE_PORT);
const section = () => p.locator('section[aria-labelledby="plugins-h"]');
const plugins = async () => (await api("/api/plugins")).plugins;

async function settingsPage() {
  await p.goto(URL0 + "#/settings");
  await setMode(p, "App");
  await section().waitFor({ timeout: 15000 });
  await sleep(600);
}
async function chooseFile(text, name = "e2edemo.js") {
  const chooser = p.waitForEvent("filechooser");
  await section().getByRole("button", { name: "添加音源" }).click();
  await p.getByRole("menuitem", { name: "从文件" }).click();
  await (await chooser).setFiles({ name, mimeType: "text/javascript", buffer: Buffer.from(text) });
}
const installDialog = (title) => p.getByRole("dialog", { name: title });
/** 手动导入的确认框（导入控件 → 设置导入的确认框）：一个插件就是「导入 1 个音源」。 */
const importDialog = () => p.getByRole("dialog", { name: "导入 1 个音源" });
async function search(q) {
  await p.goto(URL0 + "#/search");
  const box = p.getByRole("textbox", { name: "搜索歌名、歌手、歌单…" });
  await box.fill(q);
  await box.press("Enter");
  await sleep(2500);
}

await p.goto(URL0);
await sleep(1500);

await T("P00", "一个音源都没有：搜索、榜单、歌单广场都引导去导入音源", async ({ check, shot }) => {
  await setMode(p, "App");
  for (const [hash, name] of [["#/search", "search"], ["#/toplist", "toplist"], ["#/playlists", "playlists"]]) {
    await p.goto(URL0 + hash);
    await sleep(1500);
    const main = await p.locator("main").innerText();
    check(/还没有音源/.test(main) && /不自带商业音乐平台/.test(main), `${name}：应提示还没有音源：` + main.replace(/\n/g, " ").slice(0, 160));
    check(await p.getByRole("button", { name: "导入音源" }).isVisible(), `${name}：应有「导入音源」（就地打开导入控件）`);
    check(await p.getByRole("link", { name: "或者去设置里管理音源" }).isVisible(), `${name}：应有去设置页的入口`);
    await shot("no-sources-" + name);
  }
  await p.getByRole("link", { name: "或者去设置里管理音源" }).click();
  await section().waitFor({ timeout: 10000 });
  check(/#\/settings/.test(p.url()), "去设置的链接应打开设置：" + p.url());
});

await T("P01", "设置里有「音源」一节，排在「平台」之前；没装时是空的，添加菜单有三项（都走同一个导入控件）", async ({ check, shot }) => {
  await settingsPage();
  const heads = await p.locator("main section h2").allInnerTexts();
  check(heads.indexOf("音源") >= 0 && heads.indexOf("音源") < heads.indexOf("平台"), "「音源」应在「平台」之前：" + heads.join(","));
  check(/还没有音源插件/.test(await section().innerText()), "空列表应提示还没有音源插件");
  // P00 came here through 「或者去设置里管理音源」 (#plugin-import), which opens the menu on arrival: open it only if it is closed
  const ab = section().getByRole("button", { name: "添加音源" });
  if ((await ab.getAttribute("aria-expanded")) !== "true") await ab.click();
  await p.getByRole("menuitem").first().waitFor({ timeout: 5000 }).catch(() => {});
  const items = await p.getByRole("menuitem").allInnerTexts();
  check(items.join(",") === "从文件,粘贴文本,从链接,装上 Jamendo（CC 音乐）", "添加菜单：" + items.join(","));
  await shot("empty");
  await p.keyboard.press("Escape");
  await sleep(300);
});

await T("P02", "从文件导入：确认框写明名称、版本、设置项与第三方警示；取消不装，导入后出现在列表", async ({ check, shot }) => {
  await settingsPage();
  await chooseFile(SRC);
  const dlg = importDialog();
  await dlg.waitFor({ timeout: 10000 });
  const t = await dlg.innerText();
  check(t.includes(NAME) && /1\.0\.0/.test(t), "应有名称与版本：" + t.replace(/\n/g, " ").slice(0, 200));
  check(/不联网/.test(t), "没声明 @hosts 的插件应写「不联网」");
  check(/需要填写：Token/.test(t), "应列出要填的设置项：" + t.replace(/\n/g, " ").slice(0, 300));
  check(/第三方代码，OpenTone 不提供也不审核/.test(t), "应有第三方警示");
  check(!/秒内不操作/.test(t), "手动导入没有倒计时");
  check((await importDialog().getByRole("button", { name: /^导入所选（1）$/ }).count()) === 1, "一行、按钮「导入所选（1）」");
  await dlg.getByRole("button", { name: "更多" }).first().click();
  await sleep(200);
  const more = await dlg.innerText();
  check(/OpenTone e2e/.test(more) && /本机文件/.test(more) && /校验码/.test(more), "「更多」里有作者、来源（本机文件）与校验码：" + more.replace(/\n/g, " ").slice(0, 300));
  await sleep(500); // let the fade-in finish before the picture
  await shot("confirm");
  await dlg.getByRole("button", { name: "取消" }).click();
  await sleep(500);
  check((await plugins()).length === 0, "取消后不应安装");
  await chooseFile(SRC);
  await importDialog().getByRole("button", { name: /^导入所选（1）$/ }).click();
  await sleep(1200);
  const list = await plugins();
  check(list.length === 1 && list[0].id === "e2edemo" && list[0].enabled && list[0].running && list[0].createdBy === "user", "应已安装并启用：" + JSON.stringify(list.map((x) => [x.id, x.enabled, x.running, x.createdBy])));
  const row = await section().innerText();
  check(row.includes(NAME) && row.includes("1.0.0") && row.includes("待填写"), "列表应显示名称、版本与「待填写」：" + row.replace(/\n/g, " ").slice(0, 200));
  await shot("installed");
  // a link must be https
  await section().getByRole("button", { name: "添加音源" }).click();
  await p.getByRole("menuitem", { name: "从链接" }).click();
  await section().getByRole("textbox", { name: "配置文件的链接" }).fill("http://plugins.example.com/x.js"); // 非本机的 http：无论回环开关都被拒（回环 http 只在测试开关下放行，订阅套件靠它）
  await section().getByRole("button", { name: "识别" }).click();
  await sleep(800);
  check(/https/.test(await section().locator('[role="alert"]').innerText().catch(() => "")), "http 链接应被拒绝并提示 https");
  await section().locator("button", { hasText: "收起" }).click();
});

await T("P03", "平台列表里插件带「插件 版本」标记，并默认启用", async ({ check }) => {
  await settingsPage();
  const plat = p.locator("main section", { has: p.getByRole("heading", { name: "平台" }) });
  const row = plat.locator("li", { hasText: NAME });
  check((await row.count()) === 1, "平台列表应有插件");
  check(/插件 1\.0\.0/.test(await row.innerText()), "应带「插件 1.0.0」标记");
  check(await row.getByRole("checkbox").isChecked(), "装好默认启用（勾选）");
  const infos = await api("/api/platforms");
  const me = infos.find((x) => x.id === "e2edemo");
  check(me && me.plugin === true && me.version === "1.0.0", "/api/platforms 带 plugin 与 version");
});

const TOKEN = `tok-${kind}-${Date.now() % 100000}`;
await T("P04", "设置项：填 Token（密码框）与地区，保存后只显示「已填写」，接口不回值", async ({ check, shot }) => {
  await settingsPage();
  await section().getByRole("button", { name: `${NAME} 的更多操作` }).click();
  await p.getByRole("menuitem", { name: "设置" }).click();
  const dlg = p.getByRole("dialog", { name: `${NAME} 的设置` });
  await dlg.waitFor();
  await dlg.getByLabel("Token").fill(TOKEN);
  await dlg.getByRole("combobox", { name: "地区" }).selectOption("global");
  await sleep(700); // let the fade-in finish before the picture
  await shot("settings");
  await dlg.getByRole("button", { name: "保存" }).click();
  await sleep(800);
  check(!(await dlg.isVisible()), "保存后关闭");
  const got = await api("/api/plugins/e2edemo/settings");
  const tok = got.settings.find((s) => s.key === "token");
  const reg = got.settings.find((s) => s.key === "region");
  check(tok.set === true && tok.value === undefined, "Token 只回「已填写」不回值");
  check(reg.value === "global", "地区应保存为 global");
  check(!JSON.stringify(await plugins()).includes(TOKEN), "插件列表里不应有 Token 的值");
  await section().getByRole("button", { name: `${NAME} 的更多操作` }).click();
  await p.getByRole("menuitem", { name: "设置" }).click();
  await dlg.getByText("已填写").waitFor({ timeout: 5000 }).catch(() => {});
  check(/已填写/.test(await dlg.innerText()), "再打开时显示「已填写」");
  check(!(await dlg.innerText()).includes(TOKEN), "不回显 Token");
  await dlg.getByRole("button", { name: "取消" }).click();
  check(!/待填写/.test(await section().innerText()), "填好后不再显示「待填写」");
});

await T("P05", "搜索出插件的歌并能播放；播放请求带着插件给的请求头（用户填的 Token）", async ({ check, shot }) => {
  await api("/api/config", { method: "PUT", body: JSON.stringify({ platforms: ["e2edemo"] }) });
  await p.goto(URL0); await sleep(1500);
  await search("晴天");
  const row = p.locator("main .songs .row", { hasText: "晴天（E2E）" }).first();
  check((await row.count()) === 1, "搜索结果应有插件的歌「晴天（E2E）」");
  await shot("search");
  await row.locator("button[aria-label^='播放 ']").click();
  await sleep(3500);
  // The player's <audio> is not in the DOM: read the store (dev build).
  const a = await p.evaluate(async () => {
    const { usePlayerStore } = await import("/src/stores/player.ts");
    const s = usePlayerStore();
    return { t: s.currentTime, playing: s.playing, song: s.currentSong && s.currentSong.name, src: s.currentSong && s.currentSong.source };
  });
  check(a.playing && a.t > 0.5 && a.song === "晴天（E2E）" && a.src === "e2edemo", "应在播放插件的音频：" + JSON.stringify(a));
  const last = await (await fetch(`http://127.0.0.1:${FAKE_PORT}/plugin-audio-last`)).json();
  check(last["x-e2e-token"] === TOKEN, "上游应收到插件的请求头 X-E2E-Token = 用户填的值：" + last["x-e2e-token"]);
  check(/e2edemo-1\.wav/.test(last.path || ""), "请求的是插件给的地址：" + last.path);
  const pause = p.getByRole("button", { name: "暂停" });
  if (await pause.isVisible().catch(() => false)) await pause.click();
});

await T("P06", "停用后不运行、搜索不再出现；再启用恢复", async ({ check }) => {
  await settingsPage();
  await section().getByRole("checkbox", { name: `启用 ${NAME}`, exact: true }).uncheck();
  await sleep(800);
  const off = (await plugins())[0];
  check(!off.enabled && !off.running, "停用后 enabled/running 都应为 false");
  check(!(await api("/api/platforms")).some((x) => x.id === "e2edemo"), "停用后 /api/platforms 不再有它");
  await search("晴天");
  check((await p.locator("main .songs .row", { hasText: "（E2E）" }).count()) === 0, "停用后搜索不应出现插件的歌");
  await settingsPage();
  await section().getByRole("checkbox", { name: `启用 ${NAME}`, exact: true }).check();
  await sleep(800);
  check((await plugins())[0].running, "再启用后在运行");
});

await T("P06b", "一个插件两个音源：确认框列出两个，设置里一张卡两行、各自开关，搜索两个平台都出结果", async ({ check, shot }) => {
  await settingsPage();
  await chooseFile(PACK, "e2epack.js");
  const dlg = importDialog();
  await dlg.waitFor({ timeout: 10000 });
  const t = await dlg.innerText();
  check(t.includes(PACK_NAME + "·甲") && t.includes(PACK_NAME + "·乙"), "确认框应列出两个音源：" + t.replace(/\n/g, " ").slice(0, 300));
  check((t.match(/不联网/g) || []).length >= 2, "两个音源都不联网，应各写一次");
  check(/导入所选（1）/.test(t), "一个插件只算一行：「导入所选（1）」");
  await sleep(500);
  await shot("pack-confirm");
  await dlg.getByRole("button", { name: /^导入所选（1）$/ }).click();
  await sleep(1200);
  const pack = (await plugins()).find((x) => x.id === "e2epack");
  check(pack && pack.sources?.length === 2 && pack.sources[0].id === "e2epacka" && pack.sources[1].id === "e2epackb", "/api/plugins 应带两个音源：" + JSON.stringify(pack && pack.sources?.map((s) => s.id)));

  await settingsPage();
  const card = section().locator('[data-testid="plugin-row"]', { hasText: PACK_NAME });
  check((await card.count()) === 1, "一张卡一个插件");
  check((await card.locator('[data-testid="plugin-source-row"]').count()) === 2, "卡里应有两行音源");
  const onA = card.getByRole("checkbox", { name: `启用 ${PACK_NAME}·甲`, exact: true });
  const onB = card.getByRole("checkbox", { name: `启用 ${PACK_NAME}·乙`, exact: true });
  check((await onA.isChecked()) && (await onB.isChecked()), "装好两个音源都默认开启");
  await onB.uncheck();
  await sleep(900);
  const cfg = await api("/api/config");
  check(cfg.platforms.includes("e2epacka") && !cfg.platforms.includes("e2epackb"), "各自开关：关掉乙只影响乙：" + JSON.stringify(cfg.platforms));
  await onB.check();
  await sleep(900);
  await shot("pack-list");

  await search("双源");
  // The three sources return same-title songs; 「合并重复」 (on by default) merges them into one row.
  // Read each platform tab's count, then open the tab to see its own song.
  const tabTexts = (await p.locator("main .tabs button").allInnerTexts()).map((t) => t.replace(/\s+/g, " ").trim());
  // e2edemo always returns two songs (the query itself and 夜曲); the packaged sources return one each.
  // Only that each tab has results matters here; the rows themselves are checked in their own tabs below.
  for (const label of [NAME, `${PACK_NAME}·甲`, `${PACK_NAME}·乙`]) {
    const tab = tabTexts.find((t) => t.startsWith(`${label} `));
    check(tab && Number(tab.slice(label.length + 1)) >= 1, `${label} 页签应有结果：` + tabTexts.join(","));
  }
  await p.locator("main .tabs button", { hasText: `${PACK_NAME}·甲` }).click();
  await sleep(400);
  check((await p.locator("main .songs .row", { hasText: "双源（e2epacka）" }).count()) === 1, "甲音源页签应出它的歌");
  await p.locator("main .tabs button", { hasText: `${PACK_NAME}·乙` }).click();
  await sleep(400);
  check((await p.locator("main .songs .row", { hasText: "双源（e2epackb）" }).count()) === 1, "乙音源页签应出它的歌");
  await shot("pack-search");
});

await T("P06c", "多音源：某个音源那一行点「设置」能打开并保存，保存后该行的「待填写」消失", async ({ check, shot }) => {
  await settingsPage();
  const card = section().locator('[data-testid="plugin-row"]', { hasText: PACK_NAME });
  const rowA = () => card.locator('[data-testid="plugin-source-row"][data-source="e2epacka"]');
  check(await rowA().getByText("待填写").isVisible(), "甲音源还没填 Token，应在本行标「待填写」");
  await rowA().getByRole("button", { name: "设置" }).click();
  const dlg = p.getByRole("dialog", { name: `${PACK_NAME} · ${PACK_NAME}·甲 的设置` });
  await dlg.waitFor({ timeout: 10000 });
  await dlg.getByLabel("Token").fill(`pack-${kind}`);
  await shot("pack-source-settings");
  await dlg.getByRole("button", { name: "保存" }).click();
  await sleep(1000);
  check((await rowA().getByText("待填写").count()) === 0, "填好后甲音源那一行不应再有「待填写」");
});

await T("P06d", "整体停用多音源插件：两个音源都从搜索消失，再启用恢复", async ({ check }) => {
  await settingsPage();
  const card = section().locator('[data-testid="plugin-row"]', { hasText: PACK_NAME });
  await card.getByRole("checkbox", { name: `启用 ${PACK_NAME}`, exact: true }).uncheck();
  await sleep(900);
  const off = (await plugins()).find((x) => x.id === "e2epack");
  check(off && !off.enabled && !off.running, "停用后 enabled/running 都应为 false");
  check(!(await api("/api/platforms")).some((x) => x.id === "e2epacka" || x.id === "e2epackb"), "停用后两个音源都不在 /api/platforms");
  await search("双源");
  const names = (await p.locator("main .tabs button").allInnerTexts()).map((t) => t.replace(/\s+/g, " ").trim());
  check(!names.some((t) => t.includes(PACK_NAME)), "停用后搜索里不应有音源包的页签：" + names.join(","));
  await settingsPage();
  const again = section().locator('[data-testid="plugin-row"]', { hasText: PACK_NAME });
  await again.getByRole("checkbox", { name: `启用 ${PACK_NAME}`, exact: true }).check();
  await sleep(900);
  const on = (await plugins()).find((x) => x.id === "e2epack");
  check(on && on.running, "再启用后插件在运行");
});

await T("P07", "AI 安装：审批是「自动」也一定弹安装确认框；取消则不装，确认才装", async ({ check, shot }) => {
  await setMode(p, "Agent");
  await sleep(800);
  await say(p, "安装测试插件");
  const dlg = installDialog("安装音源「AI 装的测试音源」");
  await dlg.waitFor({ timeout: 20000 });
  const t = await dlg.innerText();
  check(/助手请求安装/.test(t), "应写明是助手请求安装");
  check(/秒内不操作视为拒绝/.test(t), "AI 安装有倒计时");
  check(/AI 提交的代码/.test(t), "来源：AI 提交的代码");
  await sleep(700); // let the fade-in finish before the picture
  await shot("ai-confirm");
  await dlg.getByRole("button", { name: "取消" }).click();
  check(await waitText(p, "没有装上", 20000), "取消后助手应说没有装上");
  check(!(await plugins()).some((x) => x.id === "e2eai"), "取消后不应安装");
  await sleep(1500);
  await say(p, "安装测试插件");
  await dlg.waitFor({ timeout: 20000 });
  await dlg.getByRole("button", { name: "安装", exact: true }).click();
  check(await waitText(p, "测试音源装好了。", 20000), "确认后助手应说装好了");
  const ai = (await plugins()).find((x) => x.id === "e2eai");
  check(ai && ai.running && ai.createdBy !== "user" && ai.origin === "text", "应已安装，created_by 是会话：" + JSON.stringify(ai && [ai.createdBy, ai.origin]));
  await setMode(p, "App");
  await settingsPage();
  check((await section().innerText()).includes("AI 装的测试音源"), "设置页列表应自动出现 AI 装的插件（plugins 事件）");
});

await T("P08", "卸载：确认条里点「卸载」后从列表与平台里消失", async ({ check, shot }) => {
  await settingsPage();
  for (const name of ["AI 装的测试音源", NAME, PACK_NAME]) {
    const more = section().getByRole("button", { name: `${name} 的更多操作` });
    await more.scrollIntoViewIfNeeded();
    await sleep(300); // a click that scrolls the page would close the just-opened menu
    await more.click();
    await p.getByRole("menuitem", { name: "卸载" }).waitFor({ timeout: 5000 });
    await p.getByRole("menuitem", { name: "卸载" }).click();
    const bar = p.getByRole("alertdialog");
    await bar.waitFor();
    check((await bar.innerText()).includes(name), "确认条应写插件名");
    await bar.getByRole("button", { name: "卸载" }).click();
    await sleep(1000);
  }
  check((await plugins()).length === 0, "两个插件都已卸载");
  check(!(await api("/api/platforms")).some((x) => x.plugin), "平台里不再有插件");
  check(/还没有音源插件/.test(await section().innerText()), "列表回到空");
  await shot("uninstalled");
});

await b.close();
({ b, ctx, p } = await launch(kind, { viewport: { width: 400, height: 860 }, ctx: { hasTouch: true, isMobile: kind !== "webkit" ? true : undefined } }));
p.on("pageerror", () => {});
await T("P09", "手机宽度：「音源」一节不溢出，从文件导入的确认框是底部面板，装好后可卸载", async ({ check, shot }) => {
  await p.goto(URL0 + "#/settings"); await sleep(1500);
  await section().waitFor();
  check(!(await overflowsX(p)), "设置页不应横向溢出");
  await chooseFile(SRC);
  const dlg = importDialog();
  await dlg.waitFor({ timeout: 10000 });
  await sleep(600); // the pop animation starts at scale(0.98)
  const box = await dlg.boundingBox();
  check(box && Math.abs(box.y + box.height - 860) < 4 && box.width >= 396, "确认框应贴底、满宽：" + JSON.stringify(box));
  check(!(await overflowsX(p)), "确认框打开时不应横向溢出");
  await shot("phone-confirm");
  await dlg.getByRole("button", { name: /^导入所选（1）$/ }).click();
  await sleep(1200);
  check((await plugins()).length === 1, "手机上也能装上");
  check(!(await overflowsX(p)), "列表不应横向溢出");
  await shot("phone-list");

  // 多音源的卡片同样要在手机宽度下放得下：不横向溢出，每行的开关留在屏幕里
  await chooseFile(PACK, "e2epack.js");
  const packDlg = importDialog();
  await packDlg.waitFor({ timeout: 10000 });
  await sleep(600);
  check(!(await overflowsX(p)), "多音源确认框打开时不应横向溢出");
  await shot("phone-pack-confirm");
  await packDlg.getByRole("button", { name: /^导入所选（1）$/ }).click();
  await sleep(1200);
  const packCard = section().locator('[data-testid="plugin-row"]', { hasText: PACK_NAME });
  check((await packCard.locator('[data-testid="plugin-source-row"]').count()) === 2, "手机上应显示两行音源");
  await sleep(4200); // the two import toasts last 5 s; the picture should show the card, not them
  await packCard.scrollIntoViewIfNeeded();
  await sleep(300);
  const sw = await packCard.locator('[data-testid="plugin-source-row"] input.switch').first().boundingBox();
  check(sw && sw.x >= 0 && sw.x + sw.width <= 400, "音源开关不应被挤出屏幕：" + JSON.stringify(sw));
  check(!(await overflowsX(p)), "多音源的卡片不应横向溢出");
  await shot("phone-pack");

  // 第三个确认框：AI 安装（PluginInstallDialog）在手机宽度下也贴底、不溢出。
  // 手机上没有桌面那个 Agent radio：写 kv 后整页进入 Agent。
  await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("agent") });
  await p.goto(URL0);
  await sleep(2000);
  // A new conversation: the same session would replay the identical install_plugin call from P07
  // (the runtime's idempotency key is session + arguments), and no confirmation would be asked.
  await p.getByRole("button", { name: "新对话" }).first().click();
  await sleep(600);
  await say(p, "安装测试插件");
  const aiDlg = installDialog("安装音源「AI 装的测试音源」");
  await aiDlg.waitFor({ timeout: 20000 });
  await sleep(700); // let the fade-in finish before the picture (the dialog enters at opacity 0)
  const aiBox = await aiDlg.boundingBox();
  check(aiBox && aiBox.x >= 0 && aiBox.x + aiBox.width <= 400, "AI 安装确认框不应横向溢出：" + JSON.stringify(aiBox));
  check(!(await overflowsX(p)), "AI 安装确认框打开时页面不应横向溢出");
  await shot("phone-ai-confirm");
  await aiDlg.getByRole("button", { name: "取消" }).click();
  await sleep(1000);
  await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
  await p.goto(URL0);
  await sleep(1000);

  await api("/api/plugins/e2epack", { method: "DELETE" });
  await api("/api/plugins/e2edemo", { method: "DELETE" });
});

await b.close();
finish();
