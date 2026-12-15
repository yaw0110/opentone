import { launch, runner, setMode, URL0, api, sleep, FAKE_PORT, finish, info } from "../lib/harness.mjs";
const kind = process.argv[2] || "chromium";
const R = runner(kind);
let { b, ctx, p } = await launch(kind);
const page = () => p;
const T = (id, title, fn) => R.test(id, title, fn, page);
const thread = () => p.locator(".thread");
const box = () => p.getByRole("textbox", { name: "消息" });
const MOD = process.platform === "darwin" ? "Meta" : "Control";
async function enterAgent() {
  if (!p.url().startsWith(URL0)) await p.goto(URL0);
  await p.waitForTimeout(800);
  await setMode(p, "Agent");
  const tab = p.getByRole("tab", { name: "对话" });
  if (!(await tab.getAttribute("aria-selected").then((x) => x === "true").catch(() => false))) await tab.click();
}
async function newChat() {
  await enterAgent();
  await p.getByRole("button", { name: "新对话" }).first().click();
  await p.waitForTimeout(400);
}
async function send(text) {
  await box().fill(text);
  await box().press("Enter");
}
async function idle(timeout = 40000) {
  const t0 = Date.now();
  await p.locator('button[aria-label="停止"]').waitFor({ timeout: 3000 }).catch(() => {});
  while (Date.now() - t0 < timeout) {
    const stop = await p.locator('button[aria-label="停止"]').isVisible().catch(() => false);
    const pending = await p.locator(".thread").getByRole("group", { name: "需要你确认" }).isVisible().catch(() => false);
    if (!stop || pending) { await p.waitForTimeout(400); if (!(await p.locator('button[aria-label="停止"]').isVisible().catch(() => false))) return; if (pending) return; }
    await p.waitForTimeout(200);
  }
  throw new Error("idle timeout");
}
async function setApproval(mode) { await api("/api/agent/config", { method: "PUT", body: JSON.stringify({ approval: mode }) }); }

await p.goto(URL0); await p.waitForTimeout(1500);
await setApproval("ask");

await T("B01", "Agent 空状态与示例、新对话", async ({ check, shot }) => {
  await newChat();
  check(await p.getByRole("heading", { name: "想听点什么？" }).isVisible(), "应显示空状态标题");
  const ex = await p.locator(".examples button, .ex-group button").count();
  check(ex >= 8, `应有 8 个示例，实际 ${ex}`);
  await shot("empty");
});

await T("B02", "发送一轮：并行工具、分片参数、清单卡、Markdown 正文、脚注", async ({ check, shot }) => {
  await newChat();
  await send("找几首周杰伦的歌");
  check(await thread().getByText("找几首周杰伦的歌").isVisible(), "用户消息应乐观显示");
  await idle();
  await shot("turn");
  const g = thread().locator(".gtoggle").last();
  check(/执行了 2 步/.test(await g.innerText()), "步骤组标题应为「执行了 2 步」：" + (await g.innerText()));
  const card = thread().getByRole("region", { name: "周杰伦精选" });
  check(await card.isVisible(), "应有清单卡");
  check(await card.getByText(/12\s*首/).isVisible(), "清单卡应标 12 首");
  check(await thread().locator("strong", { hasText: "周杰伦" }).last().isVisible(), "Markdown 粗体应渲染");
  check(await thread().locator(".foot").last().innerText().then((t) => /2 步 · [\d,]+ tokens/.test(t)), "脚注应为「2 步 · N tokens」");
  check(!(await thread().innerText()).includes("**"), "正文不应出现 ** 原文");
});

await T("B03", "步骤组：单步展开 / 底部收起 / 标题收起 / 全部展开收起 / Esc 收起", async ({ check, shot }) => {
  const g = thread().locator(".group").last();
  const gt = g.locator(".gtoggle");
  if ((await gt.getAttribute("aria-expanded")) !== "true") await gt.click();
  await p.waitForTimeout(400);
  const step = g.locator(".step").first();
  const row = step.locator("button.row").first().or(step.locator(".row").first()).first();
  await row.click(); await p.waitForTimeout(700);
  check((await row.getAttribute("aria-expanded")) === "true", "点步骤应展开");
  check(await step.locator(".detail").count() > 0, "展开后内容应在 DOM");
  await shot("step-open");
  await step.getByRole("button", { name: /^收起 / }).click(); await p.waitForTimeout(900);
  check((await row.getAttribute("aria-expanded")) === "false", "底部收起后 aria-expanded=false");
  check(await step.locator(".detail").count() === 0, "底部收起后内容不在 DOM");
  const h = (await step.boundingBox()).height;
  check(h < 60, `收起后步骤高度应约为标题行，实际 ${h}`);
  // title toggle x3
  for (let i = 0; i < 3; i++) { await row.click(); await p.waitForTimeout(800); }
  check((await row.getAttribute("aria-expanded")) === "true" && (await step.locator(".detail").count()) > 0, "点标题三次后应为展开");
  // Esc collapses focused step (not generating)
  await row.focus(); await p.keyboard.press("Escape"); await p.waitForTimeout(800);
  check((await row.getAttribute("aria-expanded")) === "false", "Esc 应收起焦点所在步骤");
  // all expand / collapse
  const all = g.getByRole("button", { name: /全部展开|全部收起/ });
  await all.click(); await p.waitForTimeout(900);
  const openN = await g.locator(".step .detail").count();
  check(openN === 2 && /全部收起/.test(await all.innerText()), `全部展开后 2 步展开、按钮变「全部收起」，实际 ${openN} / ${await all.innerText()}`);
  await shot("all-open");
  await all.click(); await p.waitForTimeout(900);
  check((await g.locator(".step .detail").count()) === 0 && /全部展开/.test(await all.innerText()), "全部收起后 0 步展开");
  await gt.click(); await p.waitForTimeout(500);
  check((await gt.getAttribute("aria-expanded")) === "false", "组标题点击后收起");
  check((await g.locator(".step").count()) === 0, "组收起后步骤不显示");
});

await T("B04", "find_songs 结果表", async ({ check, shot }) => {
  const g = thread().locator(".group").last();
  const gt = g.locator(".gtoggle");
  if ((await gt.getAttribute("aria-expanded")) !== "true") await gt.click();
  await p.waitForTimeout(300);
  const st = g.locator(".step").filter({ hasText: "查找歌曲" });
  await st.locator(".row").first().click(); await p.waitForTimeout(800);
  const txt = await st.innerText();
  check(txt.includes("七里香") && txt.includes("稻香") && txt.includes("夜曲"), "结果应列出三个查询：" + txt.slice(0, 200).replace(/\n/g, " "));
  check(!/[{]\s*"/.test(txt.replace(/原始结果[\s\S]*/, "")), "结果区不应出现 JSON");
  await st.screenshot({ path: `${R.dir}/B04-finds.png` });
  await st.locator(".row").first().click(); await p.waitForTimeout(500);
});

await T("B05", "歌曲清单卡：播放全部、加入队列、存为歌单", async ({ check, shot }) => {
  const card = thread().getByRole("region", { name: "周杰伦精选" }).last();
  await card.getByRole("button", { name: "播放全部" }).click(); await p.waitForTimeout(2500);
  const bar = await p.locator("footer, [role=contentinfo]").first().innerText();
  check(!bar.includes("未在播放"), "播放全部后播放条应有歌");
  await p.getByRole("tab", { name: "正在播放" }).click().catch(() => {});
  const q1 = await p.locator('aside[aria-label="音乐区"]').innerText();
  const m1 = q1.match(/播放队列\s*(\d+)/);
  check(m1 && +m1[1] === 12, "队列应为 12 首：" + (m1 && m1[1]));
  await card.getByRole("button", { name: "加入队列" }).click(); await p.waitForTimeout(800);
  const q2 = (await p.locator('aside[aria-label="音乐区"]').innerText()).match(/播放队列\s*(\d+)/);
  check(q2 && +q2[1] >= 12, "加入队列后队列数：" + (q2 && q2[1]));
  await card.getByRole("button", { name: "存为歌单" }).click(); await p.waitForTimeout(1200);
  check(await card.getByRole("button", { name: "已存为歌单" }).isVisible(), "存为歌单后按钮变「已存为歌单」");
  await shot("card-saved");
  const pause = p.getByRole("button", { name: "暂停" }); if (await pause.isVisible().catch(() => false)) await pause.click();
});

await T("B06", "「更多」菜单锚定：音乐区窄列表（顶 / 底）与从菜单进「添加到歌单」", async ({ check, shot }) => {
  await p.getByRole("tab", { name: "正在播放" }).click();
  const ws = p.locator('aside[aria-label="音乐区"]');
  const rows = ws.locator(".songs .row");
  await rows.first().waitFor();
  const btn = rows.first().locator(".icon-btn.more");
  check(await btn.isVisible(), "音乐区窄列表应显示「更多」按钮");
  await btn.click(); await p.waitForTimeout(400);
  const menu = p.locator('[aria-label$=" 的操作"]');
  let bb = await btn.boundingBox(), mb = await menu.boundingBox();
  check(mb && Math.abs(mb.y - (bb.y + bb.height)) < 16, `顶部菜单应在按钮下方 btnB=${bb && Math.round(bb.y + bb.height)} menuT=${mb && Math.round(mb.y)}`);
  check(mb && Math.abs(mb.x + mb.width - (bb.x + bb.width)) < 16, "菜单右缘与按钮对齐");
  check((await btn.getAttribute("aria-expanded")) === "true", "按钮 aria-expanded=true");
  await shot("more-top");
  await btn.click(); await p.waitForTimeout(300);
  check(!(await menu.isVisible()), "再点按钮应关闭");
  const n = await rows.count();
  const last = rows.nth(n - 1);
  await last.scrollIntoViewIfNeeded(); await p.waitForTimeout(300);
  const lb = last.locator(".icon-btn.more");
  await lb.click(); await p.waitForTimeout(400);
  bb = await lb.boundingBox(); mb = await menu.boundingBox();
  const vh = p.viewportSize().height;
  check(mb && mb.y + mb.height <= vh + 1, "底部菜单不出窗口");
  check(mb && (Math.abs(bb.y - (mb.y + mb.height)) < 16 || Math.abs(mb.y - (bb.y + bb.height)) < 16), `底部菜单应贴按钮 btn=${bb && Math.round(bb.y)} menu=${mb && Math.round(mb.y)}-${mb && Math.round(mb.y + mb.height)}`);
  await shot("more-bottom");
  const addItem = menu.getByText(/添加到/);
  if (await addItem.isVisible()) {
    await addItem.click(); await p.waitForTimeout(400);
    const am = p.locator('[role=menu][aria-label="添加到歌单"]');
    const ab = await am.boundingBox();
    check(ab && (Math.abs(bb.y - (ab.y + ab.height)) < 20 || Math.abs(ab.y - (bb.y + bb.height)) < 20), "「添加到歌单」应锚在同一按钮");
    await shot("more-addto");
    await p.keyboard.press("Escape");
  } else check(false, "菜单里没有「添加到歌单」");
});

await T("B07", "写操作审批：卡片列歌名、⌘↵ 条件、允许后步骤行列歌名、音乐区回显与撤销", async ({ check, shot }) => {
  await newChat();
  await send("建歌单");
  const card = thread().getByRole("group", { name: "需要你确认" });
  await card.waitFor({ timeout: 30000 });
  await p.waitForTimeout(1500);
  check(/E2E歌单/.test(await card.innerText()), "审批卡应写对象名");
  const songsN = await card.locator(".songs li, .songs > *").count();
  check(songsN >= 1, `审批卡应列出歌名，实际 ${songsN}`);
  check(/等待确认/.test(await thread().locator(".gtoggle").last().innerText()), "组标题应为「等待确认」");
  await shot("approval");
  // ⌘↵ with draft text in composer focused → must not approve
  await box().fill("草稿");
  await box().focus();
  await p.keyboard.press(`${MOD}+Enter`); await p.waitForTimeout(800);
  check(await card.isVisible(), "输入框有草稿时 ⌘↵ 不应批准");
  check((await box().inputValue()) === "草稿", "草稿不应被发送");
  // switch to 会话 tab, ⌘↵ and Esc must not affect
  await box().fill("");
  await p.getByRole("tab", { name: "会话" }).click(); await p.waitForTimeout(400);
  await p.keyboard.press(`${MOD}+Enter`); await p.waitForTimeout(600);
  await p.keyboard.press("Escape"); await p.waitForTimeout(600);
  await p.getByRole("tab", { name: "对话" }).click(); await p.waitForTimeout(500);
  check(await card.isVisible(), "在「会话」标签按 ⌘↵ / Esc 后，确认卡仍待确认（S4）");
  check(!(await thread().getByText("已停止").isVisible().catch(() => false)), "在「会话」标签按 Esc 不应停止回合");
  // ⌘↵ with focus outside input → approve
  await p.locator(".thread").click({ position: { x: 5, y: 5 } });
  await p.keyboard.press(`${MOD}+Enter`);
  check(await card.waitFor({ state: "hidden", timeout: 5000 }).then(() => true).catch(() => false), "⌘↵ 应批准");
  await idle();
  const lg = thread().locator(".group").last().locator(".gtoggle");
  if ((await lg.getAttribute("aria-expanded")) !== "true") { await lg.click(); await p.waitForTimeout(400); }
  const stepTxt = await thread().locator(".group").last().innerText();
  check(/新建歌单/.test(stepTxt), "步骤行应显示新建歌单");
  const picks = await thread().locator(".group").last().locator(".picks").count();
  check(picks > 0, "写操作步骤行下应列出歌名（.picks）");
  await shot("approved");
  // workspace echo
  const ws = p.locator('aside[aria-label="音乐区"]');
  const wt = await ws.innerText();
  check(/E2E歌单/.test(wt), "音乐区应切到歌单并显示 E2E歌单");
  const undo = ws.getByRole("button", { name: "撤销" });
  check(await undo.isVisible(), "音乐区应有「撤销」");
  await shot("echo");
  const countE2E = async () => { await ws.getByRole("tab", { name: "歌单" }).click(); await p.waitForTimeout(300); const back = ws.locator(".pane button").first(); return (await ws.locator(".pane").innerText()).split("E2E歌单").length - 1; };
  if (await undo.isVisible()) {
    const lists = await api("/api/state/playlists").catch(() => null);
    await undo.click(); await p.waitForTimeout(1200);
    check(await p.getByText("已撤销").isVisible(), "撤销后应提示「已撤销」");
    check(!(await ws.getByRole("button", { name: "撤销" }).isVisible().catch(() => false)), "撤销后横幅应消失");
  }
});

await T("B08", "审批拒绝", async ({ check, shot }) => {
  await newChat();
  await send("建歌单");
  const card = thread().getByRole("group", { name: "需要你确认" });
  await card.waitFor({ timeout: 30000 });
  await card.getByRole("button", { name: "拒绝" }).click();
  await idle();
  const gt = thread().locator(".gtoggle").last();
  check(/1 步未完成/.test(await gt.innerText()), "组标题应含「1 步未完成」：" + (await gt.innerText()));
  await gt.click(); await p.waitForTimeout(400);
  const st = thread().locator(".group").last().locator(".step").filter({ hasText: "新建歌单" });
  check(await st.locator('[title="已拒绝"]').count() > 0 || /已拒绝/.test(await st.innerText()), "被拒步骤应标「已拒绝」");
  await shot("rejected");
});

await T("B09", "审批 10 秒无回应恢复按钮「没有送达，重试」", async ({ check, shot }) => {
  await newChat();
  await send("建歌单");
  const card = thread().getByRole("group", { name: "需要你确认" });
  await card.waitFor({ timeout: 30000 });
  await p.route("**/approvals/**", (r) => r.fulfill({ status: 200, contentType: "application/json", body: '{"ok":true}' }));
  await card.getByRole("button", { name: /允许/ }).click();
  await p.waitForTimeout(1000);
  check(await card.getByRole("button", { name: /允许/ }).isDisabled().catch(() => true), "提交后按钮应暂时禁用");
  await p.waitForTimeout(10500);
  const retry = card.getByText("没有送达，重试");
  check(await retry.isVisible(), "10 秒后应显示「没有送达，重试」");
  await shot("unsent");
  await p.unroute("**/approvals/**");
  await card.getByRole("button", { name: /允许/ }).click();
  check(await card.waitFor({ state: "hidden", timeout: 8000 }).then(() => true).catch(() => false), "重试后应批准");
  await idle();
});

await T("B10", "单轮调用上限合并行", async ({ check, shot }) => {
  await newChat();
  await send("很多平台");
  await idle();
  const t = await thread().innerText();
  check(/一轮最多 12 个调用，后面的 2 次调用没有执行/.test(t), "应显示「一轮最多 12 个调用，后面的 2 次调用没有执行」");
  check(/执行了 12 步/.test(t), "组标题应为「执行了 12 步」");
  check(!(await thread().getByText("失败", { exact: true }).isVisible().catch(() => false)), "不应出现红色「失败」标签");
  await shot("limit");
});

await T("B11", "文本流式与停止（按钮 / Esc）", async ({ check, shot }) => {
  await newChat();
  await send("慢慢说");
  await p.waitForTimeout(2500);
  const l1 = (await thread().innerText()).length;
  await p.waitForTimeout(1500);
  const l2 = (await thread().innerText()).length;
  check(l2 > l1, `文本应流式增长 ${l1} -> ${l2}`);
  await shot("streaming");
  await p.getByRole("button", { name: "停止" }).click();
  await idle(10000);
  check(await thread().getByText(/已停止/).isVisible(), "停止后应显示「已停止」");
  await send("慢慢说");
  await p.waitForTimeout(2000);
  await box().focus();
  await p.keyboard.press("Escape");
  await idle(10000);
  check((await thread().getByText(/已停止/).count()) >= 2, "Esc 应停止生成");
});

await T("B12", "刷新后回到上次会话并恢复待确认卡", async ({ check, shot }) => {
  await newChat();
  await send("建歌单");
  await thread().getByRole("group", { name: "需要你确认" }).waitFor({ timeout: 30000 });
  await p.reload(); await p.waitForTimeout(3000);
  check(await thread().getByText("建歌单").first().isVisible(), "刷新后应回到上次会话");
  const card = thread().getByRole("group", { name: "需要你确认" });
  check(await card.isVisible(), "刷新后应恢复待确认卡");
  await shot("restored");
  if (await card.isVisible()) { await card.getByRole("button", { name: "拒绝" }).click(); await idle(); }
});

await T("B13", "续接失败：「连接中断，点此重新载入」", async ({ check, shot }) => {
  await newChat();
  await send("慢慢说");
  await p.waitForTimeout(1500);
  await p.route("**/api/agent/sessions/*/events", (r) => r.abort());
  await p.reload(); await p.waitForTimeout(3000);
  const t = await thread().innerText();
  check(t.includes("连接中断，点此重新载入"), "续接失败应显示「连接中断，点此重新载入」");
  check(await p.locator('button[aria-label="发送"]').isVisible(), "续接失败后不应停在生成中");
  await shot("disconnected");
  await p.unroute("**/api/agent/sessions/*/events");
  await thread().getByRole("button", { name: /重新载入/ }).first().click(); await p.waitForTimeout(2000);
  check(!(await thread().innerText()).includes("连接中断"), "重新载入后错误卡消失");
  await p.getByRole("button", { name: "停止" }).click().catch(() => {});
  await idle(15000);
});

await T("B14", "发送失败时文字回填", async ({ check, shot }) => {
  await newChat();
  await send("找几首周杰伦的歌");
  await idle();
  await p.route("**/api/agent/sessions/*/messages", (r) => r.abort());
  await send("这句会发送失败");
  await p.waitForTimeout(1500);
  check((await box().inputValue()) === "这句会发送失败", "发送失败后文字应回填：" + (await box().inputValue()));
  check(!(await thread().getByText("这句会发送失败").isVisible().catch(() => false)), "乐观气泡应撤回");
  check(!(await thread().getByRole("button", { name: "重试" }).isVisible().catch(() => false)), "不应出现会重发旧消息的「重试」");
  await shot("unsent");
  await p.unroute("**/api/agent/sessions/*/messages");
  await box().fill("");
});

await T("B15", "模型报错卡", async ({ check, shot }) => {
  await newChat();
  await send("报错一下");
  await idle();
  check(await thread().locator(".err-card").isVisible(), "模型 500 应显示错误卡");
  await shot("err");
});

await T("B16", "会话标签：新建、改名、删除、Tab/Enter 打开、焦点不丢", async ({ check, shot }) => {
  await enterAgent();
  await p.getByRole("tab", { name: "会话" }).click(); await p.waitForTimeout(600);
  const pane = p.locator(".sessions");
  const items = pane.locator(".item");
  const n0 = await items.count();
  check(n0 >= 5, `应列出多条会话，实际 ${n0}`);
  await shot("sessions");
  // keyboard: focus first item, Enter opens
  await items.first().focus();
  check(await items.first().evaluate((e) => document.activeElement === e || e.contains(document.activeElement)), "会话行可聚焦");
  await p.keyboard.press("Tab"); await p.waitForTimeout(100);
  await items.nth(1).focus();
  await p.keyboard.press("Enter"); await p.waitForTimeout(1200);
  check(await p.getByRole("tab", { name: "对话" }).getAttribute("aria-selected") === "true", "Enter 应打开会话并切到对话");
  // rename
  await p.getByRole("tab", { name: "会话" }).click(); await p.waitForTimeout(500);
  const it = items.first();
  await it.hover();
  await it.getByRole("button", { name: "改名" }).click();
  const inp = pane.getByRole("textbox", { name: "会话标题" });
  await inp.fill("E2E 改名");
  await inp.press("Enter"); await p.waitForTimeout(800);
  check(await pane.getByText("E2E 改名").isVisible(), "改名应生效");
  const focusOk = await p.evaluate(() => !!document.activeElement?.closest(".sessions .item"));
  check(focusOk, "改名后焦点应回到该行");
  // delete
  const n1 = await items.count();
  const target = items.filter({ hasText: "E2E 改名" });
  await target.hover();
  await target.getByRole("button", { name: "删除" }).first().click(); await p.waitForTimeout(300);
  await pane.getByRole("button", { name: "删除" }).filter({ hasText: "删除" }).last().click(); await p.waitForTimeout(1000);
  check((await items.count()) === n1 - 1, `删除后应少一条 ${n1} -> ${await items.count()}`);
  const fOk = await p.evaluate(() => { const a = document.activeElement; return !!a && a !== document.body; });
  check(fOk, "删除后焦点不应落到 body");
  await shot("after-delete");
  await p.getByRole("tab", { name: "对话" }).click();
});

await T("B17", "工具清单面板与审批模式切换", async ({ check, shot }) => {
  await newChat();
  await p.getByRole("button", { name: /^工具/ }).click(); await p.waitForTimeout(500);
  const panel = p.locator('[role=dialog][aria-label="可用工具"]');
  check(await panel.isVisible(), "工具面板应打开");
  check(/search_songs|搜索歌曲/.test(await panel.innerText()), "面板应列出工具");
  await shot("tools");
  await panel.getByRole("button", { name: "关闭" }).click(); await p.waitForTimeout(900);
  check(!(await panel.isVisible()), "关闭面板");
  await p.locator('button[title="审批模式"]').click(); await p.waitForTimeout(300);
  await p.locator(".mode-item").filter({ hasText: "自动" }).click(); await p.waitForTimeout(800);
  let cfg = await api("/api/agent/config");
  check(cfg.approval === "auto", "切换后配置应为 auto：" + cfg.approval);
  check(/自动/.test(await p.locator('button[title="审批模式"]').innerText()), "按钮应显示「自动」");
  await shot("mode-auto");
  await p.locator('button[title="审批模式"]').click(); await p.waitForTimeout(300);
  await p.locator(".mode-item").filter({ hasText: "每次询问" }).click(); await p.waitForTimeout(800);
  cfg = await api("/api/agent/config");
  check(cfg.approval === "ask", "切回 ask");
});

await T("B18", "模型设置弹层 Esc 关闭与焦点还原", async ({ check, shot }) => {
  await enterAgent();
  const trig = p.getByRole("button", { name: "fake-e2e" });
  await trig.click(); await p.waitForTimeout(500);
  const dlg = p.getByRole("dialog").filter({ hasText: /模型/ }).first();
  check(await dlg.isVisible(), "模型设置弹层应打开");
  check(await p.evaluate(() => !!document.activeElement?.closest("[role=dialog]")), "焦点应移入弹层");
  await shot("model-dlg");
  await p.keyboard.press("Escape"); await p.waitForTimeout(500);
  check(!(await dlg.isVisible()), "Esc 关闭");
  check(await trig.evaluate((e) => document.activeElement === e), "焦点应还原到触发按钮");
});

await T("B19", "音乐区五个标签、分隔条键盘调宽", async ({ check, shot }) => {
  await enterAgent();
  const ws = p.locator('aside[aria-label="音乐区"]');
  for (const n of ["正在播放", "歌单", "榜单", "下载", "待确认"]) {
    await ws.getByRole("tab", { name: n }).click(); await p.waitForTimeout(n === "榜单" ? 4000 : 500);
    check((await ws.getByRole("tab", { name: n }).getAttribute("aria-selected")) === "true", `标签 ${n} 应选中`);
    await shot("ws-" + n);
  }
  const sep = p.getByRole("separator", { name: "调整音乐区宽度" });
  const w0 = (await ws.boundingBox()).width;
  await sep.focus();
  await p.keyboard.press("ArrowLeft"); await p.keyboard.press("ArrowLeft"); await p.waitForTimeout(300);
  const w1 = (await ws.boundingBox()).width;
  check(w1 > w0, `← 应加宽音乐区 ${w0} -> ${w1}`);
  await p.keyboard.press("Shift+ArrowRight"); await p.waitForTimeout(300);
  const w2 = (await ws.boundingBox()).width;
  check(w2 < w1, `Shift+→ 应变窄 ${w1} -> ${w2}`);
});

await T("B20", "窄窗口（880px）音乐区抽屉 Esc 关闭与焦点还原", async ({ check, shot }) => {
  await p.setViewportSize({ width: 880, height: 800 }); await p.waitForTimeout(600);
  const btn = p.getByRole("button", { name: "音乐区" }).first();
  await btn.click(); await p.waitForTimeout(600);
  const ws = p.locator('aside[aria-label="音乐区"]');
  const bb = await ws.boundingBox();
  check(bb && bb.x + bb.width <= 881 && bb.x > 300, "抽屉应从右侧滑入可见");
  check(await p.locator(".ws-scrim").isVisible(), "应有遮罩");
  await shot("drawer");
  await p.keyboard.press("Escape"); await p.waitForTimeout(600);
  check(!(await p.locator(".ws-scrim").isVisible().catch(() => false)), "Esc 关闭抽屉");
  check(await btn.evaluate((e) => document.activeElement === e), "焦点还原到音乐区按钮");
  await p.setViewportSize({ width: 1280, height: 800 });
});

info("pageerrors: " + (p.errors.slice(0, 5).join(" || ") || "无"));
finish();
await b.close();
