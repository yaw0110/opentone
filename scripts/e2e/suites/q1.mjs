// Q1：播放队列按来源分组（抽屉的组标题/高亮/省略、键盘操作、手机宽度、榜单页「追加到播放队列」）。
// 榜单用 run.sh 装上的假目录音源（不联网）。不需要假模型。
import { URL0, SHOTS, api, sleep, check, finish, launchBrowser } from "../lib/harness.mjs";
import { seed, savedPlayer } from "../lib/queue-seed.mjs";

const b = await launchBrowser();
async function open(theme, viewport) {
  const ctx = await b.newContext({ viewport });
  await ctx.addInitScript((t) => localStorage.setItem("mh:theme", t), theme);
  const p = await ctx.newPage();
  p.errs = []; p.on("pageerror", (e) => p.errs.push(String(e)));
  await p.goto(URL0 + "#/library"); await sleep(2500);
  return { ctx, p };
}
async function openDrawer(p) {
  await p.getByRole("button", { name: "播放队列", exact: true }).first().click();
  await p.getByRole("dialog", { name: "播放队列" }).waitFor({ timeout: 5000 });
  await sleep(500);
}
const toastText = async (p) => (await p.locator(".toast, [role=status]").allInnerTexts()).join(" | ");

// A: seeded groups, each theme choice
for (const theme of ["warm-white", "ink-black", "auto"]) {
  await seed();
  const { ctx, p } = await open(theme, { width: 1280, height: 800 });
  await openDrawer(p);
  const d = p.getByRole("dialog", { name: "播放队列" });
  const heads = await d.locator(".gh").count();
  check(heads === 3, `${theme}: 3 个组标题（实际 ${heads}）`);
  const here = await d.locator(".group.here .gt").innerText();
  check(here === "测试音源甲热歌榜", `${theme}: 当前组高亮是榜单（实际 ${here}）`);
  const ellipsis = await d.locator(".gt").first().evaluate((el) => el.scrollWidth > el.clientWidth);
  check(ellipsis, `${theme}: 长标题被省略`);
  const overflow = await d.evaluate((el) => el.scrollWidth > el.clientWidth + 1);
  check(!overflow, `${theme}: 抽屉没有横向溢出`);
  await p.screenshot({ path: `${SHOTS}/${theme}-drawer.png` });
  check(p.errs.length === 0, `${theme}: 无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}

// B: keyboard — Tab to 播放这组 of the playlist group, Enter; then 移除这组
{
  await seed();
  const { ctx, p } = await open("warm-white", { width: 1280, height: 800 });
  await openDrawer(p);
  const d = p.getByRole("dialog", { name: "播放队列" });
  const playBtn = d.getByRole("button", { name: "播放这组：我的通勤歌单" });
  await playBtn.focus();
  const focused = await p.evaluate(() => document.activeElement?.getAttribute("aria-label"));
  check(focused === "播放这组：我的通勤歌单", `键盘可聚焦「播放这组」（${focused}）`);
  await p.keyboard.press("Enter"); await sleep(800);
  const here = await d.locator(".group.here .gt").innerText();
  check(here === "我的通勤歌单", `Enter 播放这组后当前组变为歌单（实际 ${here}）`);
  const activeName = await d.locator("li.active .name").innerText();
  check(activeName === "通勤一", `跳到该组第一首（实际 ${activeName}）`);
  await d.getByRole("button", { name: "移除这组：测试音源甲热歌榜" }).focus();
  await p.keyboard.press("Enter"); await sleep(500);
  const heads = await d.locator(".gh").count();
  check(heads === 2, `移除一组后剩 2 组（实际 ${heads}）`);
  const saved = await savedPlayer();
  check(saved.songs.length === 5 && saved.groups.length === 2, `保存的队列同步（${saved.songs.length} 首 ${saved.groups.length} 组）`);
  await p.screenshot({ path: `${SHOTS}/after-keyboard.png` });
  await ctx.close();
}

// C（手机宽度的队列抽屉）已挪到 q1b：手机上队列按钮只在全屏「正在播放」页里，库页上没有。

// D: real toplist page — append twice (dedupe), another list, then the drawer
{
  await api("/api/state/player", { method: "PUT", body: JSON.stringify({ mode: "loop", songs: [], currentIndex: -1 }) });
  const { ctx, p } = await open("warm-white", { width: 1280, height: 800 });
  await p.goto(URL0 + "#/toplist");
  await p.locator("main .songs .row").first().waitFor({ timeout: 30000 }).catch(() => {});
  const rows = await p.locator("main .songs .row").count();
  check(rows > 0, `榜单页有歌（${rows}）`);
  if (rows > 0) {
    await p.screenshot({ path: `${SHOTS}/toplist-buttons.png` });
    const btn = p.getByRole("button", { name: "追加到播放队列" });
    await btn.click(); await sleep(800);
    const t1 = await toastText(p);
    check(/加到队列末尾/.test(t1), `第一次追加新建组：${t1}`);
    await sleep(3800);
    await btn.click(); await sleep(800);
    const t2 = await toastText(p);
    check(/已经都在队列里/.test(t2), `同一榜单再追加不重复：${t2}`);
    await sleep(3800);
    const opts = p.getByRole("option");
    const n = await opts.count();
    if (n > 1) {
      await opts.nth(1).click();
      await p.waitForTimeout(1500);
      await p.locator("main .songs .row").first().waitFor({ timeout: 30000 }).catch(() => {});
      await btn.click(); await sleep(800);
      const t3 = await toastText(p);
      check(/加到队列末尾/.test(t3), `另一个榜单新建一组：${t3}`);
    }
    await openDrawer(p);
    const d = p.getByRole("dialog", { name: "播放队列" });
    const heads = await d.locator(".gh").allInnerTexts();
    check(heads.length === 2, `抽屉里两个榜单各一组：${heads.map((h) => h.split("\n")[0]).join(" / ")}`);
    await p.screenshot({ path: `${SHOTS}/toplist-drawer.png` });
    await d.getByRole("button", { name: "关闭" }).click();
    await p.setViewportSize({ width: 390, height: 844 }); await sleep(800);
    await p.screenshot({ path: `${SHOTS}/toplist-phone.png` });
    const overflow = await p.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
    check(!overflow, "手机宽度：榜单页工具栏不撑出横向滚动");
  }
  check(p.errs.length === 0, `榜单流程无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}
await b.close();
finish();
