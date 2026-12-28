// OpenTone E2E 用的假模型：OpenAI 兼容的流式接口，无 Key、不联网。按「最后一条用户消息里的关键词」选剧情。
// 端口：环境变量 FAKE_PORT（默认 18952）。剧情表见 README「假模型剧情」。
import http from "node:http";
import { demoPlugin, silentWav } from "./plugins.mjs";

const PORT = +process.env.FAKE_PORT || 18952;
const log = (...a) => console.log(new Date().toISOString(), ...a);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let reqCount = 0;
let retryFails = 0;
let audioHeaders = {}; // 音源插件 e2e：最近一次 /plugin-audio 请求的头
let lastListAuth = null; // 导入套件：最近一次 GET /v1/models 收到的 Authorization
let updateRelease = null; // 检查更新：GET /update/latest 的应答（GitHub releases/latest 的形状）；null = 404
let updateHits = 0;
const WAV = silentWav(); // 「重试任务」：连续两次 503 之后成功

function refsFrom(msgs) {
  const out = [];
  for (const m of msgs) {
    if (m.role !== "tool" || !m.content) continue;
    for (const r of String(m.content).matchAll(/"song_ref"\s*:\s*"([^"]+)"/g)) if (!out.includes(r[1])) out.push(r[1]);
  }
  return out;
}
function playlistIds(msgs) {
  const out = [];
  for (const m of msgs) {
    if (m.role !== "tool" || !m.content) continue;
    for (const r of String(m.content).matchAll(/"id"\s*:\s*"([^"]+)"/g)) out.push(r[1]);
  }
  return out;
}

// 流式输出：文字按 chunk 个字符一片；工具调用先给 id+name，参数分 argParts 片（1 = 一次给全，不再停顿）
async function stream(res, { text = "", calls = [], delay = 30, chunk = 4, dropAfter = -1, argParts = 3 }) {
  res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" });
  const send = (o) => res.write(`data: ${JSON.stringify(o)}\n\n`);
  const chars = [...text];
  let n = 0;
  for (let i = 0; i < chars.length; i += chunk) {
    if (res.destroyed) return;
    send({ choices: [{ index: 0, delta: { content: chars.slice(i, i + chunk).join("") } }] });
    n++;
    if (dropAfter >= 0 && n >= dropAfter) { res.destroy(); return; }
    await sleep(delay);
  }
  const argStr = calls.map((c) => JSON.stringify(c.args));
  if (argParts <= 1) {
    calls.forEach((c, idx) => send({ choices: [{ index: 0, delta: { tool_calls: [{ index: idx, id: `call_${Date.now()}_${idx}`, type: "function", function: { name: c.name, arguments: argStr[idx] } }] } }] }));
  } else {
    calls.forEach((c, idx) => send({ choices: [{ index: 0, delta: { tool_calls: [{ index: idx, id: `call_${Date.now()}_${idx}`, type: "function", function: { name: c.name, arguments: "" } }] } }] }));
    for (let part = 0; part < argParts; part++) {
      for (let idx = 0; idx < calls.length; idx++) {
        const s = argStr[idx], L = Math.ceil(s.length / argParts);
        const piece = s.slice(part * L, (part + 1) * L);
        if (piece) send({ choices: [{ index: 0, delta: { tool_calls: [{ index: idx, function: { arguments: piece } }] } }] });
      }
      await sleep(delay);
    }
  }
  send({ choices: [{ index: 0, delta: {}, finish_reason: calls.length ? "tool_calls" : "stop" }] });
  send({ choices: [], usage: { prompt_tokens: 1200, completion_tokens: 80, total_tokens: 1280 } });
  res.write("data: [DONE]\n\n");
  res.end();
}
// H1 期剧情的节奏（与当年专用假模型一致：100ms/片、每片 2 字、工具参数一次给全）
const slow = (o) => ({ delay: 100, chunk: 2, argParts: 1, ...o });

function plan(msgs, body) {
  const users = msgs.map((m, i) => ({ m, i })).filter((x) => x.m.role === "user");
  const last = users.length ? String(users[users.length - 1].m.content || "") : "";
  // H1 剧情：以「最近一条含『任务』的用户消息」为触发，其后的消息算本任务
  let t = -1;
  users.forEach((x) => { if (String(x.m.content).includes("任务")) t = x.i; });
  const trigger = t >= 0 ? String(msgs[t].content) : "";
  const after = t >= 0 ? msgs.slice(t + 1) : [];
  const steps = after.filter((m) => m.role === "assistant").length;
  const extra = after.filter((m) => m.role === "user" && !String(m.content).includes("（OpenTone")).map((m) => m.content);

  if (trigger.includes("重试任务") || last.includes("重试任务")) {
    if (retryFails < 2) { retryFails++; return { status: 503, message: "upstream overloaded; echo Authorization: Bearer sk-fake-echo-123456 token=abc123" }; }
    retryFails = 0;
    return slow({ text: "第三次成功了。" });
  }
  if (last.includes("这几首怎么样")) {
    const notes = msgs.filter((m) => m.role === "user" && /用户在歌曲卡片上|用户撤销了/.test(String(m.content))).map((m) => String(m.content));
    return slow({ text: "我看到了：" + (notes.length ? notes.join(" ｜ ") : "没有界面记录") });
  }
  if (trigger.includes("卡片任务")) {
    const refs = refsFrom(after);
    if (steps === 0) return slow({ calls: [{ name: "search_songs", args: { query: "晴天 周杰伦", limit: 5 } }] });
    if (steps === 1) return slow({ calls: [{ name: "show_songs", args: { title: "夜跑推荐", song_refs: refs.slice(0, 3), actions: [{ kind: "save_playlist", name: "夜跑" }, { kind: "queue" }] } }] });
    return slow({ text: "给你列好了，可以直接存成歌单。" });
  }
  if (/无限任务|多步任务/.test(trigger)) {
    if (body.tool_choice === "none") return slow({ text: "步数用完了，先停在这里。" });
    if (last === "继续") return slow({ text: "好的，接着做完了。" });
    if (trigger.includes("无限任务")) return slow({ text: `第${steps + 1}步。`, calls: [{ name: "list_platforms", args: {} }], delay: 60 });
    if (steps < 2) return slow({ text: `第${steps + 1}步，查一下平台，这一步会慢一点……正在仔细地查每一个平台的情况`, calls: [{ name: "list_platforms", args: {} }], delay: 300, chunk: 1 });
    return slow({ text: "完成了。收到的补充：" + (extra.length ? extra.join("；") : "无") + "。这段结尾说得慢一些，方便在这时插话。", delay: 120 });
  }

  // 通用剧情：按最近一条用户消息（之后的助手回合数 = 步数）
  const lastUserIdx = users.length ? users[users.length - 1].i : -1;
  const aft = msgs.slice(lastUserIdx + 1);
  const step = aft.filter((m) => m.role === "assistant").length;
  const refs = refsFrom(aft);
  const has = (k) => last.includes(k);
  if (has("报错")) return { status: 500, message: "boom" };
  if (has("慢")) return { text: "好的，我慢慢说。" + "这是一段很长的慢速回答，".repeat(60), delay: 150, chunk: 2 };
  if (has("断流")) return { text: "说到一半".repeat(10), dropAfter: 5 };
  if (has("很多")) {
    if (step === 0) return { calls: Array.from({ length: 14 }, () => ({ name: "list_platforms", args: {} })) };
    return { text: "平台都查过了。" };
  }
  if (has("建歌单")) {
    if (step === 0) return { text: "先搜一下。", calls: [{ name: "search_songs", args: { query: "晴天 周杰伦", limit: 5 } }] };
    if (step === 1) return { calls: [{ name: "create_playlist", args: { name: "E2E歌单", song_refs: refs.slice(0, 3) } }] };
    return { text: "歌单**E2E歌单**建好了。" };
  }
  if (has("播放")) {
    if (step === 0) return { calls: [{ name: "search_songs", args: { query: "七里香 周杰伦", limit: 3 } }] };
    if (step === 1) return { calls: [{ name: "play", args: { mode: "now", song_refs: refs.slice(0, 2) } }] };
    return { text: "开始播放了。" };
  }
  if (has("安装测试插件")) {
    if (step === 0) return { text: "我来装一个测试音源。", calls: [{ name: "install_plugin", args: { code: demoPlugin(PORT, { id: "e2eai", name: "AI 装的测试音源", tag: "AI" }) } }] };
    const tool = [...aft].reverse().find((m) => m.role === "tool");
    return { text: /installed/.test(String(tool?.content || "")) ? "测试音源装好了。" : "没有装上：" + String(tool?.content || "").slice(0, 80) };
  }
  if (has("删除歌单")) {
    if (step === 0) return { calls: [{ name: "list_my_playlists", args: {} }] };
    const ids = playlistIds(aft);
    if (step === 1 && ids.length) return { calls: [{ name: "delete_playlist", args: { playlist_id: ids[0] } }] };
    return { text: "处理完了。" };
  }
  // 默认：找歌 → 展示清单卡 → 总结
  if (step === 0) return { text: "我先找一下这些歌。", calls: [
    { name: "search_songs", args: { query: "晴天 周杰伦", limit: 5 } },
    { name: "find_songs", args: { queries: ["七里香 周杰伦", "稻香 周杰伦", "夜曲 周杰伦"], prefer: "studio" } },
  ] };
  if (step === 1 && refs.length) return { calls: [{ name: "show_songs", args: { title: "周杰伦精选", note: "E2E 假模型挑的几首", song_refs: refs.slice(0, 12) } }] };
  return { text: "这几首都是**周杰伦**的代表作，`晴天`最受欢迎。\n\n- 第一条\n- 第二条" };
}

http.createServer((req, res) => {
  if (req.method === "GET" && /^\/v1\/models/.test(req.url)) {
    // 导入套件：列模型名（POST /api/agent/models 用到）——记下请求带的 Authorization，套件据此确认用的是导入的 Key
    lastListAuth = req.headers.authorization || null;
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ data: [{ id: "fake" }, { id: "fake-mini" }] }));
    return;
  }
  if (req.method === "GET" && req.url === "/models-last-auth") { res.end(JSON.stringify({ authorization: lastListAuth })); return; }
  if (req.method === "GET" && req.url === "/update/latest") {
    updateHits++;
    if (!updateRelease) { res.writeHead(404); res.end("{}"); return; }
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify(updateRelease));
    return;
  }
  if (req.method === "GET" && req.url === "/update/hits") { res.end(JSON.stringify({ hits: updateHits })); return; }
  if (req.method === "POST" && req.url === "/update/set") {
    // 检查更新套件：设定「最新版本」，{"tag":"v99.0.0"} 生成一份带三个安装包的应答，{} 清掉（之后 404）
    let raw = "";
    req.on("data", (d) => (raw += d));
    req.on("end", () => {
      const { tag } = JSON.parse(raw || "{}");
      const v = tag ? tag.replace(/^v/, "") : "";
      const dl = (n) => ({ name: n, browser_download_url: `https://github.com/yaw0110/opentone/releases/download/${tag}/${n}`, size: 1024 });
      updateRelease = tag ? {
        tag_name: tag, name: `OpenTone ${v}`, draft: false, prerelease: false, published_at: "2026-12-24T08:00:00Z",
        html_url: `https://github.com/yaw0110/opentone/releases/tag/${tag}`,
        body: `## OpenTone ${v}\n\nE2E 更新说明：修了一些问题。`,
        assets: [dl(`OpenTone_${v}_aarch64.app.zip`), dl(`OpenTone_${v}_aarch64.dmg`), dl(`OpenTone_${v}_arm64.apk`), dl("SHA256SUMS.txt")],
      } : null;
      res.end("{}");
    });
    return;
  }
  if (req.method === "GET" && req.url.startsWith("/plugin-audio/")) {
    audioHeaders = { ...req.headers, path: req.url };
    log("plugin audio", req.url, "token", req.headers["x-e2e-token"]);
    res.writeHead(200, { "Content-Type": "audio/wav", "Content-Length": WAV.length, "Accept-Ranges": "none" });
    res.end(req.method === "HEAD" ? undefined : WAV);
    return;
  }
  if (req.method === "GET" && req.url === "/plugin-audio-last") { res.end(JSON.stringify(audioHeaders)); return; }
  let body = "";
  req.on("data", (d) => (body += d));
  req.on("end", async () => {
    let j = {};
    try { j = JSON.parse(body || "{}"); } catch {}
    const msgs = j.messages || [];
    const p = plan(msgs, j);
    reqCount++;
    log("req", reqCount, "tools", (j.tools || []).length, "last", JSON.stringify(msgs.at(-1)?.content || "").slice(0, 60), "->", p.status || (p.calls || []).map((c) => c.name).join(",") || "text");
    if (p.status) { res.writeHead(p.status, { "Content-Type": "application/json" }); res.end(JSON.stringify({ error: { message: p.message || "error" } })); return; }
    await stream(res, p);
  });
}).listen(PORT, "127.0.0.1", () => log("fake model on", PORT));

