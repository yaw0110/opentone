// 模型表单（O1c / R5 / R6）：服务商卡片来自 sidecar 的目录（前端不写死），本机模型探测只在新建时调用，
// 「使用」一键保存为服务并设为在用。假本机模型起在 FAKE_PORT（不是 11434），探测地址由 sidecar 的隐藏参数
// --agent-detect-ollama 指过去（run.sh 的 models 套件），接口里没有任何测试专用字段。
// 环境：S_MODEL=none（没有 agent.toml：表单就是「新建」）、S_SOURCES=0、S_DETECT=1。
import { launch, runner, setMode, URL0, api, FAKE_PORT, finish } from "../lib/harness.mjs";

const kind = process.argv[2] || "chromium";
const R = runner(kind);
let { b, p } = await launch(kind);

await R.test("M01", "新建服务显示 sidecar 的服务商卡片；本机有 Ollama → 使用 → 保存为在用", async ({ check, shot }) => {
  await p.goto(URL0);
  await p.waitForTimeout(1200);
  await setMode(p, "Agent");
  await p.waitForTimeout(800);

  // 卡片不是前端写死的：和 GET /api/agent/presets 的置顶名单对得上
  const presets = await api("/api/agent/presets");
  const first = presets.pinned[0];
  const card = p.getByRole("button", { name: new RegExp(first.name) }).first();
  await card.waitFor({ timeout: 10000 }).catch(() => {});
  check(await card.isVisible().catch(() => false), "应显示目录里的第一个服务商卡片：" + first.name);

  // 选中即填地址，焦点到 Key
  await card.click();
  await p.waitForTimeout(400);
  const url = p.getByLabel("接口地址");
  check((await url.inputValue()) === first.api, "选中卡片应填好地址：" + (await url.inputValue()));
  const key = p.getByLabel("API Key");
  check(await key.evaluate((el) => el === document.activeElement), "焦点应在 Key 输入框");
  check(await p.getByRole("link", { name: "去申请 Key" }).isVisible().catch(() => false), "应有「去申请 Key」链接");
  await shot("provider-card");
  await p.getByRole("button", { name: "换一个" }).click();
  await p.waitForTimeout(300);

  // 假本机模型（FAKE_PORT）被探测到；「使用」先测试连接再保存并设为在用
  const localRow = p.locator(".local-row").filter({ hasText: `http://127.0.0.1:${FAKE_PORT}/v1` });
  await localRow.waitFor({ timeout: 5000 });
  const text = await localRow.innerText();
  check(/本机有 .*2 个模型/.test(text), "应显示本机模型数：" + text.replace(/\n/g, " "));
  await localRow.getByRole("button", { name: "使用" }).click();
  await p.waitForTimeout(2500);
  const cfg = await api("/api/agent/config");
  const svc = (cfg.services || [])[0] || {};
  check(cfg.active === svc.id && svc.id, "使用后应有一个在用的服务");
  check(svc.baseURL === `http://127.0.0.1:${FAKE_PORT}/v1`, "服务的地址应是探测到的本机地址：" + svc.baseURL);
  check(!!svc.model, "服务应有模型名：" + svc.model);
  check(cfg.hasKey === false, "本机服务不应带 Key");
  await shot("local-used");

  // 保存后表单退场（模型已配置），回到助手的空状态
  await p.waitForTimeout(1200);
  check(await p.getByText("想听点什么？", { exact: false }).first().isVisible().catch(() => false), "保存后应回到助手的空状态");
  check(!(await p.getByText("先接上一个模型").first().isVisible().catch(() => false)), "保存后表单应退场");
}, () => p);

await b.close();

await finish();
