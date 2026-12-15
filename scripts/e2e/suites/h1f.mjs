// H1f：读往期会话的两个工具（list_sessions / read_session）。真模型套件：
//   PHASE=real（默认）：用真模型走三段对话（建歌单 → 问来历 → 普通找歌），再做界面检查；
//   PHASE=look：只做界面检查（深色主题的步骤回执与工具面板），复用 real 阶段留下的会话，用来在第二个内核上看。
// 真模型经 fake/keyproxy.mjs 回环代理，Key 只来自环境变量 OT_KEY；没设就 SKIP。run.sh 负责起代理与写 agent.toml。
import { SHOTS, sql, sleep, check, info, finish, launchBrowser, kind } from "../lib/harness.mjs";
import { open } from "../lib/agent-ui.mjs";

const PHASE = process.env.PHASE || "real";
if (PHASE === "real" && !process.env.OT_KEY) {
  console.log("SKIP h1f：没有设置 OT_KEY（真模型套件，见 README「真模型套件」）");
  process.exit(0);
}
const b = await launchBrowser();
async function ask(p, text, ms = 180000) {
  await p.getByRole("button", { name: /新对话/ }).first().click().catch(() => {}); await sleep(600);
  const box = p.getByRole("textbox", { name: "消息" });
  await box.fill(text); await box.press("Enter");
  for (let i = 0; i < 20 && !(await p.getByRole("button", { name: "停止" }).count()); i++) await sleep(150);
  const t0 = Date.now();
  while (Date.now() - t0 < ms && (await p.getByRole("button", { name: "停止" }).count())) await sleep(500);
  await sleep(1500);
  return sql(`SELECT id FROM agent_sessions WHERE deleted_at IS NULL ORDER BY created_at DESC LIMIT 1`);
}
const toolsOf = (sid) => sql(`SELECT json_extract(payload,'$.ui.name') FROM agent_messages WHERE session_id='${sid}' AND role='tool' ORDER BY seq`).split("\n").filter(Boolean);
const lastAnswer = (sid) => sql(`SELECT json_extract(payload,'$.content') FROM agent_messages WHERE session_id='${sid}' AND role='assistant' AND json_extract(payload,'$.content') IS NOT NULL ORDER BY seq DESC LIMIT 1`);
const PL = "H1F测试歌单";
if (PHASE === "real") {
  const { ctx, p } = await open(b);
  const s1 = await ask(p, `帮我新建一个歌单，名字就叫「${PL}」，放两首周杰伦的歌：晴天、稻香。直接建，不用再问我。`);
  const made = sql(`SELECT id, created_by FROM playlists WHERE name LIKE '${PL}%' AND deleted_at IS NULL ORDER BY created_at DESC LIMIT 1`);
  check(made.endsWith(`|${s1}`), `会话 1 建了歌单且 created_by=会话 1（${made} / ${s1}）`);
  info(`会话 1 的工具：${toolsOf(s1).join(" → ")}`);
  const s2 = await ask(p, `我的歌单「${PL}」是怎么来的？当时是在哪次对话里、为什么建的？`);
  const t2 = toolsOf(s2);
  info(`会话 2 的工具：${t2.join(" → ")}`);
  check(t2.includes("read_session") || t2.includes("list_sessions"), "问来历时去读了往期会话");
  check(t2.some((n) => n === "get_my_playlist" || n === "list_my_playlists"), "先查了歌单（拿到 created_by）");
  const a2 = lastAnswer(s2);
  info(`会话 2 的回答：${a2.replace(/\s+/g, " ").slice(0, 160)}`);
  check(/晴天|稻香|新建|那次|对话/.test(a2), "回答说出了来历");
  await p.screenshot({ path: `${SHOTS}/${kind}-history-answer.png`, fullPage: false });
  const s3 = await ask(p, "推荐三首适合跑步的中文歌");
  const t3 = toolsOf(s3);
  info(`会话 3 的工具：${t3.join(" → ")}`);
  check(!t3.includes("read_session") && !t3.includes("list_sessions"), "普通找歌没有翻历史");
  check(p.errs.length === 0, `无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}
// look: open session 2 again in other themes/engines and the tools panel
{
  const { ctx, p } = await open(b, "ink-black");
  await p.getByRole("tab", { name: /会话/ }).first().click().catch(() => {}); await sleep(600);
  await p.getByRole("button", { name: /怎么来的/ }).first().click().catch(() => {}); await sleep(2000);
  await p.getByRole("tab", { name: /对话/ }).first().click().catch(() => {}); await sleep(800);
  await p.getByText(/执行了 \d+ 步/).first().click().catch(() => {}); await sleep(800);
  const receipt = await p.getByText(/读了《|查了往期会话|没有找到往期会话/).count();
  check(receipt >= 1, `${kind} 深色：步骤回执显示（${receipt}）`);
  await p.screenshot({ path: `${SHOTS}/${kind}-dark-history.png` });
  await p.getByRole("button", { name: /工具/ }).first().click().catch(() => {}); await sleep(800);
  const tools = await p.getByText(/查找往期会话|阅读往期会话/).count();
  check(tools >= 2, `${kind} 工具面板有两个新工具（${tools}）`);
  await p.screenshot({ path: `${SHOTS}/${kind}-tools-panel.png` });
  await ctx.close();
}
await b.close();
finish();
