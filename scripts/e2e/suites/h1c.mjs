// H1c：回合中插话（待发送条、合并、撤回、被取走、接续回合）、步数用完后的「继续」、Esc 停止时待发送文字退回输入框、三套主题/手机宽度外观。
// 需要：假模型（多步任务 / 无限任务 剧情）。
import { URL0, SHOTS, api, sleep, check, finish, launchBrowser, overflowsX } from "../lib/harness.mjs";
import { open, newChat, box, say, waitIdle, pageText } from "../lib/agent-ui.mjs";

await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("Agent") });
const b = await launchBrowser();
const queued = (p) => p.locator(".queued .q-text");

// 1. queue, merge, withdraw, consume
{
  const { ctx, p } = await open(b);
  await newChat(p);
  await say(p, "多步任务");
  await sleep(1500);
  await say(p, "只要现场版");
  await sleep(600);
  check((await queued(p).innerText().catch(() => "")).includes("只要现场版"), "运行中回车出现待发送条");
  await say(p, "最好是演唱会");
  await sleep(600);
  const merged = await queued(p).innerText().catch(() => "");
  check(merged.includes("只要现场版") && merged.includes("最好是演唱会"), `两条合并：${merged}`);
  await p.screenshot({ path: `${SHOTS}/queued.png` });
  await p.getByRole("button", { name: "撤回" }).click({ timeout: 5000 }).catch(() => check(false, "撤回按钮可点（已被取走？）")); await sleep(600);
  check(!(await queued(p).count()), "撤回后待发送条消失");
  const back = await box(p).inputValue();
  check(back.includes("只要现场版"), `撤回的文字回到输入框：${back}`);
  await box(p).fill("只要现场版"); await box(p).press("Enter"); await sleep(400);
  const ok = await waitIdle(p, 40000);
  check(ok, "回合结束");
  const txt = await pageText(p);
  check(txt.includes("收到的补充：只要现场版"), "模型收到了插话（最终回答里有）");
  check(!(await queued(p).count()), "被取走后待发送条消失");
  const n = (txt.match(/只要现场版/g) || []).length;
  check(n >= 2, `插话以用户气泡出现（出现 ${n} 次：气泡 + 回答）`);
  await p.screenshot({ path: `${SHOTS}/consumed.png` });
  check(p.errs.length === 0, `场景1 无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}
// 2. chain: queue during the final slow answer → next turn starts by itself
{
  const { ctx, p } = await open(b);
  await newChat(p);
  await say(p, "多步任务");
  // wait until the final text starts streaming
  for (let i = 0; i < 80; i++) { if ((await pageText(p)).includes("完成了。收到的补充")) break; await sleep(250); }
  await say(p, "顺便讲讲这首歌");
  await sleep(500);
  const ok = await waitIdle(p, 40000);
  check(ok, "接续回合结束");
  const txt = await pageText(p);
  check(txt.includes("顺便讲讲这首歌"), "接续：插话出现在对话里");
  const sess = await api("/api/agent/sessions");
  const id = (sess.sessions || sess)[0]?.id;
  const detail = await api(`/api/agent/sessions/${id}`);
  const users = detail.messages.filter((m) => m.role === "user").map((m) => m.text);
  check(users.includes("顺便讲讲这首歌"), `接续：插话落库为用户消息（${users.join(" / ")}）`);
  await p.reload(); await sleep(2500);
  const after = await pageText(p);
  const n = (after.match(/顺便讲讲这首歌/g) || []).length;
  check(n >= 1, `刷新后插话仍在（${n}）`);
  await p.screenshot({ path: `${SHOTS}/chained.png` });
  check(p.errs.length === 0, `场景2 无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}
// 3. limit → 继续
{
  const { ctx, p } = await open(b);
  await newChat(p);
  await say(p, "无限任务");
  const ok = await waitIdle(p, 60000);
  check(ok, "无限任务停下");
  const txt = await pageText(p);
  check(txt.includes("这一轮步数用完了，已先停下"), "出现步数用完提示");
  const cont = p.getByRole("button", { name: "继续", exact: true });
  check((await cont.count()) === 1, "出现「继续」按钮");
  await p.screenshot({ path: `${SHOTS}/limit.png` });
  await p.reload(); await sleep(2500);
  check((await cont.count()) === 1, "刷新后「继续」仍在");
  await cont.click(); await sleep(500);
  await waitIdle(p, 20000);
  check((await pageText(p)).includes("好的，接着做完了。"), "点「继续」发出并得到回答");
  check((await cont.count()) === 0, "继续后按钮消失");
  check(p.errs.length === 0, `场景3 无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}
// 5. Esc: stop means stop, the queued text goes back to the input box
{
  const { ctx, p } = await open(b);
  await newChat(p);
  await say(p, "多步任务"); await sleep(1200);
  await say(p, "只要现场版"); await sleep(500);
  const had = await queued(p).count();
  await box(p).press("Escape").catch(() => {});
  if (await p.getByRole("button", { name: "停止" }).count()) await p.getByRole("button", { name: "停止" }).click().catch(() => {});
  await waitIdle(p, 15000); await sleep(1500);
  const back = await box(p).inputValue();
  check(had === 1 && !(await queued(p).count()), "Esc：停就是停，待发送条消失");
  check(back.includes("只要现场版"), `Esc：待发送的文字回到输入框（${back}）`);
  const running = await p.getByRole("button", { name: "停止" }).count();
  check(running === 0, "Esc：没有自动开新回合");
  await p.screenshot({ path: `${SHOTS}/esc.png` });
  check(p.errs.length === 0, `Esc 场景无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}
// 4. themes + phone: pending bar look
for (const [theme, vp] of [["ink-black", { width: 1280, height: 800 }], ["warm-white", { width: 1280, height: 800 }], ["ink-black", { width: 390, height: 844 }]]) {
  const { ctx, p } = await open(b, theme, vp);
  await newChat(p);
  await say(p, "多步任务"); await sleep(1500);
  await say(p, "只要现场版，而且最好是演唱会的录音，不要录音室版本");
  await sleep(700);
  const vis = await queued(p).isVisible().catch(() => false);
  check(vis, `${theme} ${vp.width}px：待发送条可见`);
  check(!(await overflowsX(p)), `${theme} ${vp.width}px：无横向滚动`);
  await p.screenshot({ path: `${SHOTS}/${theme}-${vp.width}-queued.png` });
  await p.getByRole("button", { name: "停止" }).click().catch(() => {});
  await waitIdle(p, 15000);
  await sleep(800);
  await p.screenshot({ path: `${SHOTS}/${theme}-${vp.width}-afterstop.png` });
  await ctx.close();
}
await b.close();
finish();
