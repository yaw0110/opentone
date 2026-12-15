// Agent 模式界面的公共操作（h1c / h1d / h1e / h1f / prod 用）。
import { URL0, sleep } from "./harness.mjs";

/** 开一个新页面（指定主题与视口），进入 Agent 模式。p.errs 收集页面异常。 */
export async function open(b, theme = "feishu", viewport = { width: 1280, height: 800 }) {
  const ctx = await b.newContext({ viewport });
  await ctx.addInitScript((t) => localStorage.setItem("mh:theme", t), theme);
  const p = await ctx.newPage();
  p.errs = [];
  p.on("pageerror", (e) => p.errs.push(String(e)));
  await p.goto(URL0); await sleep(2500);
  const r = p.getByRole("radio", { name: "Agent", exact: true });
  if (await r.count() && !(await r.isChecked())) { await r.click(); await sleep(1200); }
  else if (!(await r.count())) { const t = p.getByRole("button", { name: "Agent", exact: true }); if (await t.count()) { await t.first().click(); await sleep(1200); } }
  return { ctx, p };
}
export const box = (p) => p.getByRole("textbox", { name: "消息" });
export async function say(p, text) { await box(p).fill(text); await box(p).press("Enter"); }
export async function newChat(p) {
  const nb = p.getByRole("button", { name: /新对话|新建对话/ }).first();
  if (await nb.count()) { await nb.click().catch(() => {}); await sleep(500); }
}
/** 先等回合开始（「停止」出现），再等它结束（消失）。返回是否在 ms 内结束。 */
export async function waitIdle(p, ms = 30000) {
  const t0 = Date.now();
  for (let i = 0; i < 20 && !(await p.getByRole("button", { name: "停止" }).count()); i++) await sleep(150);
  while (Date.now() - t0 < ms) { if (!(await p.getByRole("button", { name: "停止" }).count())) return true; await sleep(300); }
  return false;
}
export async function waitText(p, t, ms = 60000) {
  for (let i = 0; i < ms / 300; i++) { if (await p.getByText(t).count()) return true; await sleep(300); }
  return false;
}
export const pageText = (p) => p.locator("main, body").first().innerText();
