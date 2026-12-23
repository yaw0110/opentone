// 本地音乐（P4）：设置里加文件夹、扫描、「我的 → 本地音乐」、搜索里的本地结果与优先级、播放与封面、
// 本地歌没有下载按钮、删文件后重新扫描、移出文件夹、手机宽度。
// 音频是 sidecar/internal/local/testdata 里的 3 秒测试音（复制到本套环境的临时目录）；浏览器里没有系统文件夹选择框，走手填路径。
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { launch, runner, setMode, URL0, api, DATA, finish, sleep, overflowsX } from "../lib/harness.mjs";

const kind = process.argv[2] || "chromium";
const R = runner(kind);
const HERE = path.dirname(fileURLToPath(import.meta.url));
const FIX = path.resolve(HERE, "../../../sidecar/internal/local/testdata");
const MUSIC = path.resolve(DATA || "/tmp", "..", "music");
fs.rmSync(MUSIC, { recursive: true, force: true });
fs.mkdirSync(path.join(MUSIC, "专辑"), { recursive: true });
fs.copyFileSync(path.join(FIX, "tagged.mp3"), path.join(MUSIC, "晴天.mp3"));
fs.copyFileSync(path.join(FIX, "cbr.mp3"), path.join(MUSIC, "陈奕迅 - 十年.mp3"));
fs.copyFileSync(path.join(FIX, "tagged.m4a"), path.join(MUSIC, "专辑", "b.m4a"));
fs.writeFileSync(path.join(MUSIC, "陈奕迅 - 十年.lrc"), "[00:00.50]十年 本地歌词\n");

await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("app") });
let { b, ctx, p } = await launch(kind);
const page = () => p;
const T = (id, title, fn) => R.test(id, title, fn, page);
const section = () => p.locator('section[aria-labelledby="local-h"]');
const status = () => api("/api/local");
async function waitScanned(count) {
  for (let i = 0; i < 60; i++) {
    const s = await status();
    if (!s.scanning && s.count === count) return s;
    await sleep(250);
  }
  return status();
}
async function settingsPage(phone = false) {
  await p.goto(URL0 + "#/settings");
  if (!phone) await setMode(p, "App"); // on the phone the mode switch is in the drawer
  await section().waitFor({ timeout: 15000 });
  await sleep(500);
}

await p.goto(URL0);
await sleep(1500);

await T("L01", "设置「本地音乐」：没有文件夹；浏览器里手填路径；错路径报错；加上后扫描出 3 首", async ({ check, shot }) => {
  await settingsPage();
  const heads = await p.locator("main section h2").allInnerTexts();
  // 「音源」后面跟着它的「订阅」小节，再才是「本地音乐」
  check(heads.indexOf("订阅") === heads.indexOf("音源") + 1 && heads.indexOf("本地音乐") === heads.indexOf("订阅") + 1, "「本地音乐」紧跟「音源」「订阅」：" + heads.join(","));
  check(/还没有添加文件夹/.test(await section().innerText()), "没有文件夹时应提示");
  await section().getByRole("button", { name: "添加文件夹" }).click();
  const box = section().getByRole("textbox", { name: "文件夹路径" });
  check(await box.isVisible(), "浏览器里没有选择框，应出现路径输入框");
  await box.fill(MUSIC + "/不存在");
  await section().getByRole("button", { name: "添加", exact: true }).click();
  await sleep(800);
  check(/文件夹不存在/.test(await section().innerText()), "不存在的路径应报错");
  await box.fill(MUSIC);
  await section().getByRole("button", { name: "添加", exact: true }).click();
  const st = await waitScanned(3);
  check(st.count === 3 && st.folders.length === 1, "应扫描出 3 首：" + JSON.stringify(st));
  await sleep(1800);
  const t = await section().innerText();
  check(t.includes(MUSIC) && /共 3 首/.test(t), "列表与状态：" + t.replace(/\n/g, " ").slice(0, 200));
  const cfg = await api("/api/config");
  check(cfg.platformOrder?.[0] === "local", "本地音乐应排到优先级第一：" + JSON.stringify(cfg.platformOrder));
  await shot("added");
});

await T("L02", "我的 → 本地音乐：列出、筛选、封面、没有下载按钮、播放", async ({ check, shot }) => {
  await p.goto(URL0 + "#/local");
  await p.locator("main .songs .row").first().waitFor({ timeout: 10000 });
  await sleep(800);
  check((await p.locator("main .songs .row").count()) === 3, "应列出 3 首");
  check((await p.locator("main .songs .row .icon-btn.dl").count()) === 0, "本地歌不应有下载按钮");
  const loaded = await p.locator("main .songs .row img").evaluateAll((imgs) => imgs.filter((i) => i.naturalWidth > 0).length);
  check(loaded >= 2, `带封面的歌应显示封面（${loaded}）`);
  await shot("list");
  await p.getByRole("searchbox", { name: "筛选本地音乐" }).fill("十年");
  await sleep(900);
  const rows = await p.locator("main .songs .row").allInnerTexts();
  check(rows.length === 1 && /十年/.test(rows[0]) && /陈奕迅/.test(rows[0]), "筛选「十年」：" + rows.join(" | "));
  await p.getByRole("button", { name: "播放全部" }).click();
  // The first second shows after 1.3–1.6 s in WebKit: wait for it instead of reading once at a fixed time.
  let bar = "";
  for (let i = 0; i < 50 && !/0:0[1-3]\s*\/\s*0:03/.test(bar); i++) {
    await sleep(100);
    bar = await p.locator("footer, [role=contentinfo]").first().innerText();
  }
  check(/十年/.test(bar), "播放条应显示「十年」：" + bar.slice(0, 80));
  // The 3-second file really plays: the elapsed time moved and the length came from the file.
  const m = bar.match(/(\d+):(\d\d)\s*\/\s*(\d+):(\d\d)/);
  check(m && Number(m[2]) >= 1 && m[3] === "0" && m[4] === "03", "播放时间应在走、总长 0:03：" + bar.replace(/\n/g, " ").slice(0, 80));
  const pause = p.getByRole("button", { name: "暂停" });
  if (await pause.isVisible().catch(() => false)) await pause.click();
  await shot("playing");
});

await T("L03", "搜索：本地结果在里面，平台行第一个是「本地音乐」", async ({ check, shot }) => {
  await p.goto(URL0 + "#/search");
  const box = p.getByRole("textbox", { name: "搜索歌名、歌手、歌单…" });
  await box.fill("晴天");
  await box.press("Enter");
  await p.locator("main .songs .row").first().waitFor({ timeout: 15000 });
  await sleep(2500);
  const chips = await p.getByRole("group", { name: "搜索这些平台" }).getByRole("button").allInnerTexts();
  check(chips[0] === "本地音乐", "平台行第一个应是本地音乐：" + chips.join(","));
  const tabs = await p.locator("main .tab-row.tabs button").allInnerTexts();
  check(tabs.some((t) => /本地音乐\s*2/.test(t)), "本地音乐一格应有 2 首：" + tabs.join(" | "));
  await shot("search");
});

await T("L04", "删掉一个文件后重新扫描：少一首；移出文件夹：本地音乐消失、页面回到空状态", async ({ check, shot }) => {
  fs.rmSync(path.join(MUSIC, "晴天.mp3"));
  await p.goto(URL0 + "#/local");
  await sleep(1200);
  await p.getByRole("button", { name: "重新扫描" }).click();
  const st = await waitScanned(2);
  check(st.count === 2 && st.removed === 1, "重新扫描后应剩 2 首：" + JSON.stringify(st));
  await sleep(1500);
  check((await p.locator("main .songs .row").count()) === 2, "列表应自动刷新成 2 首");
  await settingsPage();
  await section().getByRole("button", { name: `移出 ${MUSIC}` }).click();
  const after = await waitScanned(0);
  check(after.count === 0 && after.folders.length === 0, "移出后应没有本地歌曲：" + JSON.stringify(after));
  const plats = await api("/api/platforms");
  check(!plats.some((x) => x.id === "local"), "本地音乐不再是音源");
  await p.goto(URL0 + "#/local");
  await sleep(1200);
  check(/还没有本地音乐/.test(await p.locator("main").innerText()), "本地音乐页应回到空状态");
  await shot("empty");
});

await T("L05", "手机宽度：设置一节与本地音乐页不溢出", async ({ check, shot }) => {
  await p.setViewportSize({ width: 390, height: 844 });
  await settingsPage(true);
  await section().getByRole("button", { name: "添加文件夹" }).click();
  await section().getByRole("textbox", { name: "文件夹路径" }).fill(MUSIC);
  await section().getByRole("button", { name: "添加", exact: true }).click();
  await waitScanned(2);
  await sleep(1500);
  check(!(await overflowsX(p)), "设置页不应横向溢出");
  await shot("settings-phone");
  await p.goto(URL0 + "#/local");
  await sleep(1500);
  check((await p.locator("main .songs .row").count()) === 2, "手机上也列出 2 首");
  check(!(await overflowsX(p)), "本地音乐页不应横向溢出");
  await shot("local-phone");
  check(p.errors.length === 0, "页面无未捕获异常：" + p.errors.join(";"));
});

await b.close();
finish();
