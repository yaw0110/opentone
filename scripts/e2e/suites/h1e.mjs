// H1e：模型 503 后自动重试（页脚「重试过 2 次」、展开明细、刷新后仍在）、sidecar 日志落盘且已脱敏。
// 需要：假模型（重试任务 剧情：两次 503 后成功，503 的响应体里故意带着假密钥）。
import fs from "node:fs";
import path from "node:path";
import { DATA, SHOTS, sleep, check, finish, launchBrowser, overflowsX } from "../lib/harness.mjs";
import { open, box } from "../lib/agent-ui.mjs";

const b = await launchBrowser();
for (const [theme, vp] of [["warm-white", { width: 1280, height: 800 }], ["ink-black", { width: 1280, height: 800 }], ["warm-white", { width: 390, height: 844 }]]) {
  const { ctx, p } = await open(b, theme, vp);
  await p.getByRole("button", { name: /新对话/ }).first().click().catch(() => {}); await sleep(500);
  await box(p).fill("重试任务"); await box(p).press("Enter");
  for (let i = 0; i < 60; i++) { if (await p.getByText("第三次成功了。").count()) break; await sleep(300); }
  await sleep(1200);
  check(await p.getByText("第三次成功了。").count() > 0, `${theme} ${vp.width}：两次 503 后第三次成功`);
  const footer = p.getByText(/重试过 2 次/);
  check(await footer.count() === 1, `${theme} ${vp.width}：页脚「重试过 2 次」（${await footer.count()}）`);
  await p.screenshot({ path: `${SHOTS}/${theme}-${vp.width}-retry.png` });
  await footer.first().click().catch(() => {}); await sleep(400);
  const detail = await p.getByText(/第 1 次：/).count();
  check(detail >= 1, `${theme} ${vp.width}：展开后有每次重试的明细（${detail}）`);
  await p.screenshot({ path: `${SHOTS}/${theme}-${vp.width}-retry-open.png` });
  await p.reload(); await sleep(2500);
  check(await p.getByText(/重试过 2 次/).count() === 1, `${theme} ${vp.width}：刷新后页脚仍在`);
  check(!(await overflowsX(p)), `${theme} ${vp.width}：无横向滚动`);
  check(p.errs.length === 0, `${theme} ${vp.width}：无页面错误 ${p.errs.join(";")}`);
  await ctx.close();
}
await b.close();
// 日志落盘与脱敏：503 响应体里的 Bearer / token 与 agent.toml 里的 Key 都不许出现在日志里
const L = path.join(DATA, "logs", "sidecar.log");
if (DATA && fs.existsSync(L)) {
  const txt = fs.readFileSync(L, "utf8");
  check(txt.split("\n").filter(Boolean).length > 0, "sidecar 日志已落盘且有内容");
  check(!/sk-fake|abc123|-echo-123456/.test(txt), "sidecar 日志里没有密钥与令牌（已脱敏）");
} else check(false, `找不到 sidecar 日志（OT_DATA=${DATA}）`);
finish();
