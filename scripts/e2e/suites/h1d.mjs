// H1d：show_songs 的「建议操作」卡片（点击建歌单不弹审批、created_by=user、按钮变已存、隐藏的卡片会话记录、下一次请求带上记录、回合中点卡片不插话）与外观。
// 需要：假模型（卡片任务 / 这几首怎么样 / 多步任务 剧情）、DB。
import { SHOTS, sql, sleep, check, finish, launchBrowser, overflowsX } from "../lib/harness.mjs";
import { open, newChat, say, waitText, waitIdle } from "../lib/agent-ui.mjs";

const b = await launchBrowser();
const PL = `夜跑`;
{
  const { ctx, p } = await open(b);
  await newChat(p);
  await say(p, "卡片任务");
  const ok = await waitText(p, "给你列好了");
  check(ok, "助手展示了歌曲卡片");
  await sleep(800);
  const sugg = p.getByRole("group", { name: "助手的建议操作" });
  const btns = await sugg.getByRole("button").allInnerTexts();
  check(btns.some((t) => t.includes("夜跑")) && btns.length >= 2, `建议操作按钮：${btns.join(" / ")}`);
  await p.screenshot({ path: `${SHOTS}/card.png` });
  const before = +sql(`SELECT count(*) FROM playlists WHERE name LIKE '${PL}%' AND deleted_at IS NULL`);
  await sugg.getByRole("button").filter({ hasText: "夜跑" }).first().click(); await sleep(1500);
  const approval = await p.getByText(/批准|允许|拒绝/).count();
  check(approval === 0, "ask 模式下点建议按钮不弹审批");
  const after = sql(`SELECT name, created_by FROM playlists WHERE name LIKE '${PL}%' AND deleted_at IS NULL ORDER BY created_at DESC LIMIT 1`);
  check(+sql(`SELECT count(*) FROM playlists WHERE name LIKE '${PL}%' AND deleted_at IS NULL`) === before + 1 && after.endsWith("|user"), `点击后建了歌单且 created_by=user（${after}）`);
  const label = (await sugg.getByRole("button").allInnerTexts()).join(" / ");
  check(label.includes("已存为歌单"), `按钮变为已存（${label}）`);
  const note = sql(`SELECT count(*) FROM agent_messages WHERE payload LIKE '%"kind":"card_action"%' AND deleted_at IS NULL`);
  check(+note >= 1, `会话里写了隐藏的卡片记录（${note}）`);
  await p.reload(); await sleep(2500);
  const label2 = (await p.getByRole("group", { name: "助手的建议操作" }).getByRole("button").allInnerTexts()).join(" / ");
  check(label2.includes("已存为歌单"), `刷新后状态仍在（${label2}）`);
  check(!(await p.getByText(/用户在歌曲卡片上/).count()), "隐藏记录不显示为气泡");
  await say(p, "这几首怎么样");
  const seen = await waitText(p, "我看到了：", 30000);
  await waitIdle(p, 30000); // 假模型是慢速流式输出：等整句说完再读，否则只读到开头几个字
  const reply = seen ? await p.getByText(/我看到了：/).last().innerText() : "";
  check(reply.includes("用户在歌曲卡片上"), `下一次请求带上了卡片记录（${reply.slice(0, 60)}）`);
  // a card click while a turn runs: no queued bar, the turn goes on
  await say(p, "多步任务"); await sleep(1500);
  const qbtn = p.getByRole("button", { name: "加入队列" }).first();
  await qbtn.click().catch(() => {}); await sleep(600);
  check(!(await p.locator(".queued").count()), "回合进行中点卡片不出现待发送条");
  check(await p.getByRole("button", { name: "停止" }).count() === 1, "回合没有被打断");
  for (let i = 0; i < 100 && (await p.getByRole("button", { name: "停止" }).count()); i++) await sleep(300);
  // 设计如此：回合中点卡片，隐藏记录在下一步交给模型，但不排队、不另开回合。
  // 假模型把「回合里新增的用户消息」都说成「补充」，所以最终回答里应带着这条卡片记录。
  const done = await p.getByText(/完成了。收到的补充：/).last().innerText().catch(() => "");
  check(done.includes("用户在歌曲卡片上：加入播放队列"), `回合正常完成，卡片记录在下一步交给了模型（${done.slice(0, 50)}）`);
  check(p.errs.length === 0, `无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}
for (const [theme, vp] of [["ink-black", { width: 1280, height: 800 }], ["warm-white", { width: 390, height: 844 }]]) {
  const { ctx, p } = await open(b, theme, vp);
  await newChat(p);
  await say(p, "卡片任务");
  await waitText(p, "给你列好了"); await sleep(800);
  const vis = await p.getByRole("group", { name: "助手的建议操作" }).isVisible().catch(() => false);
  check(vis, `${theme} ${vp.width}：建议操作可见`);
  check(!(await overflowsX(p)), `${theme} ${vp.width}：无横向滚动`);
  await p.getByRole("group", { name: "助手的建议操作" }).scrollIntoViewIfNeeded().catch(() => {});
  await p.screenshot({ path: `${SHOTS}/${theme}-${vp.width}-card.png` });
  await ctx.close();
}
await b.close();
finish();
