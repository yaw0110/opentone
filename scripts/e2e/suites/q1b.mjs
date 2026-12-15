// Q1 补充：「播放这组」先跳到该组第一首；手机上的队列在全屏「正在播放」里。不需要假模型。
import { URL0, SHOTS, sleep, check, finish, launchBrowser } from "../lib/harness.mjs";
import { seed } from "../lib/queue-seed.mjs";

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

{
  // jump: read the first state change right after Enter (fake songs cannot play and get skipped later)
  await seed();
  const { ctx, p } = await open("warm-white", { width: 1280, height: 800 });
  await openDrawer(p);
  const d = p.getByRole("dialog", { name: "播放队列" });
  await d.getByRole("button", { name: "播放这组：我的通勤歌单" }).focus();
  await p.keyboard.press("Enter");
  let first = "";
  for (let i = 0; i < 40 && !first; i++) { first = await d.locator("li.active .name").innerText().catch(() => ""); if (first === "热歌二") first = ""; await sleep(25); }
  check(first === "通勤一", `播放这组先跳到该组第一首（${first}）`);
  await ctx.close();
}
{
  // phone: queue lives in the full-screen now-playing view
  await seed();
  const { ctx, p } = await open("ink-black", { width: 390, height: 844 });
  await p.getByText("热歌二").last().click(); await sleep(1200);
  await p.screenshot({ path: `${SHOTS}/phone-nowplaying.png` });
  const qb = p.getByRole("button", { name: "播放队列", exact: true });
  const n = await qb.count();
  check(n > 0, `手机：正在播放页有队列按钮（${n}）`);
  if (n) {
    await qb.last().click(); await sleep(800);
    const d = p.getByRole("dialog", { name: "播放队列" });
    const vis = await d.isVisible().catch(() => false);
    check(vis, "手机：队列抽屉能打开");
    if (vis) {
      const heads = await d.locator(".gh").count();
      check(heads === 3, `手机：3 个组标题（${heads}）`);
      const box = await d.boundingBox();
      check(box && box.x >= 0 && box.x + box.width <= 390, `手机：抽屉在屏幕内（${box?.x}+${box?.width}）`);
    }
    await p.screenshot({ path: `${SHOTS}/phone-queue.png` });
  }
  check(p.errs.length === 0, `手机：无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}
await b.close();
finish();
