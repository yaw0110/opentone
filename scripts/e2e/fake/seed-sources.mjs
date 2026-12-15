// 给一套 e2e 环境装上假的目录音源（fake/plugins.mjs 的 CATALOG），走和设置页一样的 inspect → install 接口。
// 用法：OT_API=… OT_TOKEN=… FAKE_PORT=… node fake/seed-sources.mjs
import { CATALOG, catalogPlugin } from "./plugins.mjs";

const API = process.env.OT_API, TOKEN = process.env.OT_TOKEN, PORT = process.env.FAKE_PORT;
async function call(path, body) {
  const r = await fetch(API + path, { method: "POST", headers: { "X-Token": TOKEN, "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(`${path} ${r.status} ${JSON.stringify(j)}`);
  return j;
}
for (const [id, name] of CATALOG) {
  const pv = await call("/api/plugins/inspect", { text: catalogPlugin(PORT, id, name) });
  await call("/api/plugins", { stageId: pv.stageId });
}
console.log(`installed ${CATALOG.length} fake sources`);
