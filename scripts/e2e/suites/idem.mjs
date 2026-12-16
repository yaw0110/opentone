// D-50 幂等键：外部来源（mcp）带同一个 idempotency_key 重发 create_playlist，库里只有一个歌单；
// 不同 key 是不同操作；不带 key 与今天一致（两次两个歌单）；超长的 key 被拒且窗口不动。
// 走的是真外部 agent 的路径：页面（窗口）→ stdio 桥（受限凭证）→ /mcp。
// 需要：DB（直接查库）、真窗口（执行命令卡）。不用假模型。
import { execFile } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { kind, URL0, SHOTS, DATA, api, sql, sleep, check, info, finish, launch } from "../lib/harness.mjs";

const NAME = `幂等${kind}${Date.now() % 10000}`;
// key 只能是可见 ASCII（1~64）：中文歌单名不能直接用
const tag = (s) => `idem-${kind}-${Date.now() % 100000}-${s}`;
const live = (where = "") => +sql(`SELECT count(*) FROM playlists WHERE name LIKE '${NAME}%' ${where} AND deleted_at IS NULL`);

// 外部 agent 的运行时文件：跟 config.toml 同目录（run.sh 的 --data 就是它旁边那个目录）。
// 桥自己读这一份与 config.toml；测试只确认它在，不碰里面的 token。
const runtime = path.join(path.dirname(DATA), "cfg", "mcp-runtime.json");
// run.sh 把编译好的 sidecar 路径给套件：桥要用同一个可执行文件（`opentone-sidecar mcp`）。
const bin = process.env.OT_SIDECAR_BIN || "";

/** 用一个 stdio 桥进程跑一轮 MCP 对话：initialize、若干 tools/call，然后关 stdin。 */
function mcpSession(calls) {
  return new Promise((resolve, reject) => {
    const child = execFile(bin || "opentone-sidecar", ["mcp", "--config", path.join(DATA, "..", "cfg", "config.toml")], {
      timeout: 60000,
    });
    let out = "";
    child.stdout.on("data", (d) => (out += d));
    child.stderr.on("data", () => {});
    child.on("error", reject);
    child.on("close", () => {
      const lines = out.split("\n").filter(Boolean).map((l) => { try { return JSON.parse(l); } catch { return { raw: l }; } });
      resolve(lines);
    });
    const send = (msg) => child.stdin.write(JSON.stringify(msg) + "\n");
    send({ jsonrpc: "2.0", id: 0, method: "initialize", params: { protocolVersion: "2025-06-18", clientInfo: { name: "e2e-idem", version: "1" }, capabilities: {} } });
    calls.forEach((args, i) =>
      send({ jsonrpc: "2.0", id: i + 1, method: "tools/call", params: { name: "create_playlist", arguments: args } }),
    );
    setTimeout(() => child.stdin.end(), 300);
  });
}

const resultOf = (lines, id) => lines.find((l) => l.id === id)?.result;

const { b, p } = await launch();
await p.goto(URL0 + "#/agent"); // 页面订阅着 /api/agent/events：它就是执行命令的「窗口」
await sleep(2000);

// I0 开关：外部 agent + 写权限；运行时文件在
const cfg = await api("/api/config", { method: "PUT", body: JSON.stringify({ mcp: { enabled: true, allowWrite: true } }) });
check(cfg.mcp?.enabled === true && cfg.mcp?.allowWrite === true, "外部 agent 与写权限已开");
check(fs.existsSync(runtime), `运行时文件已生成（${runtime}）`);
if (!bin) info("OT_SIDECAR_BIN 没设，桥用 PATH 里的 opentone-sidecar");

// I1 同一个 key 两次：只建一个，第二次标明 replayed
const key = tag("same");
const lines = await mcpSession([
  { name: NAME, idempotency_key: key },
  { name: NAME, idempotency_key: key },
]);
const first = resultOf(lines, 1);
const second = resultOf(lines, 2);
info(`第一次：${JSON.stringify(first?.content?.[0]?.text)?.slice(0, 160)}`);
info(`第二次：${JSON.stringify(second?.content?.[0]?.text)?.slice(0, 160)}`);
check(first && !first.isError, `第一次调用成功（${first?.content?.[0]?.text?.slice(0, 80)}）`);
check(second && !second.isError, `第二次调用成功（${second?.content?.[0]?.text?.slice(0, 80)}）`);
check(second?.structuredContent?.replayed === true, "第二次标明 replayed: true");
check(second?.structuredContent?.id === first?.structuredContent?.id, "两次拿到同一个歌单 id");
check(live() === 1, `库里只有一个歌单（${live()}）`);
check(+sql(`SELECT count(*) FROM playlists WHERE name='${NAME}'`) === 1, "没有建了又删留下的同名行");

// I2 不同 key：不同操作，各建一个（重名加编号）
const other = await mcpSession([{ name: NAME, idempotency_key: tag("other") }]);
const third = resultOf(other, 1);
check(third && !third.isError && third.structuredContent?.replayed !== true, "换了 key 就是新操作，不是重放");
check(live() === 2, `换 key 后多出一张（${live()}）`);

// I3 不带 key：与今天一致，同名两次各建一个
const NAME2 = `无权${kind}`;
const none = await mcpSession([{ name: NAME2 }, { name: NAME2 }]);
const unkeyed = +sql(`SELECT count(*) FROM playlists WHERE name LIKE '${NAME2}%' AND deleted_at IS NULL`);
const unkeyedOK = none.filter((l) => l.id === 1 || l.id === 2)
  .filter((l) => l.result && !l.result.isError && l.result.structuredContent?.replayed !== true).length;
check(unkeyedOK === 2, `不带 key 的两次都执行、都没有标成重放（${unkeyedOK}）`);
check(unkeyed === 2, `不带 key 时两次调用建两张（${unkeyed}）`);

// I4 key 超长被拒，窗口不动
const beforeAll = +sql(`SELECT count(*) FROM playlists WHERE deleted_at IS NULL`);
const bad = await mcpSession([{ name: `非法${kind}`, idempotency_key: "k".repeat(65) }]);
const badText = resultOf(bad, 1)?.content?.[0]?.text || "";
check(resultOf(bad, 1)?.isError === true && badText.includes("idempotency_key"), `超长的 key 被拒（${badText.slice(0, 60)}）`);
check(+sql(`SELECT count(*) FROM playlists WHERE deleted_at IS NULL`) === beforeAll, "被拒的调用没有建歌单");

await p.screenshot({ path: `${SHOTS}/${kind}-idem.png` });
await b.close();
finish();
