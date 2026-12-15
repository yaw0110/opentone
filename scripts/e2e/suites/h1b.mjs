// H1b：业务数据软删/级联/*_by、歌单按操作写库（一次一个操作）、助手建的歌单 created_by=会话 id、撤销、导出会话、删除确认文案。
// 需要：假模型（建歌单剧情）、DB（直接查库）。
import fs from "node:fs";
import { kind, URL0, SHOTS, api, sql, sleep, check, info, finish, launchBrowser } from "../lib/harness.mjs";

const PL = `测试${kind}${Date.now() % 10000}`;
const b = await launchBrowser();
const ctx = await b.newContext({ viewport: { width: 1280, height: 800 }, acceptDownloads: true });
const p = await ctx.newPage();
const errs = []; p.on("pageerror", (e) => errs.push(String(e)));
await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("App") });
await p.goto(URL0 + "#/library"); await sleep(2500);
const r = p.getByRole("radio", { name: "App", exact: true });
if (await r.count() && !(await r.isChecked())) { await r.click(); await sleep(1000); }
// A1 create a playlist in the UI
await p.goto(URL0 + "#/library"); await sleep(1500);
const nn = p.getByRole("textbox", { name: "新建歌单" });
await nn.fill(PL); await nn.press("Enter"); await sleep(1200);
let row = sql(`SELECT id, created_by FROM playlists WHERE name='${PL}' AND deleted_at IS NULL`);
check(row.endsWith("|user"), `新建歌单落库且 created_by=user（${row}）`);
const plId = row.split("|")[0];
// A2/A3 rapid store operations (the per-operation write queue): 30 adds, 5 removes, a reorder, a rename
const res = await p.evaluate(async (plId) => {
  const { useLibraryStore } = await import("/src/stores/library.ts");
  const lib = useLibraryStore();
  const mk = (i) => ({ id: "x" + i, source: "e2ea", platform: "e2ea", name: "歌" + i, artist: "歌手" + i, duration: 180 });
  for (let i = 0; i < 30; i++) lib.addSong(plId, mk(i), { quiet: true });
  for (const i of [3, 7, 11, 19, 25]) lib.removeSong(plId, mk(i));
  const pl = lib.playlists.find((x) => x.id === plId);
  lib.setSongOrder(plId, [...pl.songs].reverse());
  lib.rename(plId, pl.name + "改");
  await lib.flush();
  const after = lib.playlists.find((x) => x.id === plId);
  return { keys: after.songs.map((s) => s.source + ":" + s.id), name: after.name };
}, plId);
const dbKeys = sql(`SELECT song_key FROM playlist_songs WHERE playlist_id='${plId}' AND deleted_at IS NULL ORDER BY position`).split("\n").filter(Boolean);
check(res.keys.length === 25 && JSON.stringify(dbKeys) === JSON.stringify(res.keys), `连续 30 加 5 删 1 重排：库与界面一致（界面 ${res.keys.length}，库 ${dbKeys.length}）`);
const dbName = sql(`SELECT name, updated_by FROM playlists WHERE id='${plId}'`);
check(dbName === `${res.name}|user`, `改名写库且 updated_by=user（${dbName}）`);
const removed = sql(`SELECT count(*), max(deleted_by) FROM playlist_songs WHERE playlist_id='${plId}' AND deleted_at IS NOT NULL`);
check(removed === "5|user", `移走的 5 首是软删、deleted_by=user（${removed}）`);
await p.goto(URL0 + `#/library?id=${plId}`); await p.reload(); await sleep(2500);
const afterUI = await p.locator("main .songs .row").count();
const afterDB = dbKeys.length;
check(afterUI === 25, `刷新后界面仍是 25 首（${afterUI}）`);
await p.screenshot({ path: `${SHOTS}/${kind}-library.png` });
// A4 delete the playlist in the UI, then create it again → new row
await p.getByRole("button", { name: "删除歌单" }).click(); await sleep(400);
await p.getByRole("dialog").getByRole("button", { name: "删除", exact: true }).click(); await sleep(1500);
const del = sql(`SELECT deleted_by, deleted_at FROM playlists WHERE id='${plId}'`);
const songsDel = sql(`SELECT count(DISTINCT deleted_at), count(*) FROM playlist_songs WHERE playlist_id='${plId}' AND deleted_at = (SELECT deleted_at FROM playlists WHERE id='${plId}')`);
check(del.startsWith("user|"), `删歌单是软删 deleted_by=user（${del}）`);
check(songsDel.split("|")[0] === "1" && +songsDel.split("|")[1] === afterDB, `级联：歌单里 ${afterDB} 首与歌单同一删除时间（${songsDel}）`);
await p.goto(URL0 + "#/library"); await sleep(1500); await nn.fill(res.name);
await nn.press("Enter"); await sleep(1200);
const rows = sql(`SELECT count(*), sum(deleted_at IS NULL) FROM playlists WHERE name='${res.name}'`);
check(rows === "2|1", `同名再建是新行，旧行保持删除（${rows}）`);
const uiHas = await p.getByText(res.name, { exact: true }).count();
check(uiHas >= 1, "界面显示新建的同名歌单");
// B agent creates a playlist → created_by = session id; undo → deleted_by user
await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("Agent") });
await p.goto(URL0); await sleep(2500);
const ra = p.getByRole("radio", { name: "Agent", exact: true });
if (await ra.count() && !(await ra.isChecked())) { await ra.click(); await sleep(1000); }
await p.getByRole("button", { name: /新对话/ }).first().click().catch(() => {}); await sleep(500);
const msg = p.getByRole("textbox", { name: "消息" });
await msg.fill("帮我建歌单"); await msg.press("Enter");
for (let i = 0; i < 60; i++) { if ((await p.getByText("建好了").count())) break; await sleep(500); }
await sleep(1500);
const ag = sql(`SELECT id, created_by FROM playlists WHERE name LIKE 'E2E歌单%' AND deleted_at IS NULL ORDER BY created_at DESC LIMIT 1`);
const sess = await api("/api/agent/sessions");
const sid = (sess.sessions || sess)[0]?.id;
check(ag && ag.split("|")[1] === sid, `助手建的歌单 created_by=会话 id（${ag} / ${sid}）`);
const agSongs = sql(`SELECT count(*), max(created_by) FROM playlist_songs WHERE playlist_id='${ag.split("|")[0]}' AND deleted_at IS NULL`);
check(agSongs.endsWith(`|${sid}`), `助手加的歌 created_by=会话 id（${agSongs}）`);
const undo = p.getByRole("button", { name: "撤销" });
if (await undo.count()) {
  await undo.first().click(); await sleep(1500);
  const u = sql(`SELECT deleted_by FROM playlists WHERE id='${ag.split("|")[0]}'`);
  check(u === "user", `撤销助手建的歌单 = 软删、deleted_by=user（${u}）`);
} else check(false, "音乐区有「撤销」");
await p.screenshot({ path: `${SHOTS}/${kind}-agent.png` });
// C export (browser download) and delete-confirm text
await p.getByRole("tab", { name: /会话/ }).first().click().catch(() => {}); await sleep(800);
const exp = p.getByRole("button", { name: "导出" }).first();
const [dl] = await Promise.all([p.waitForEvent("download", { timeout: 8000 }).catch(() => null), exp.click().catch(() => {})]);
if (dl) {
  const f = `${SHOTS}/${kind}-export.json`; await dl.saveAs(f);
  const j = JSON.parse(fs.readFileSync(f, "utf8"));
  const txt = JSON.stringify(j);
  check(txt.includes("帮我建歌单") && !txt.includes("sk-fake"), `浏览器导出得到会话 JSON（${dl.suggestedFilename()}），不含 Key`);
} else check(false, "浏览器导出触发下载");
await p.getByRole("button", { name: "删除" }).first().click().catch(() => {}); await sleep(500);
const ask = p.locator(".ask").first();
const askTxt = await ask.innerText().catch(() => "");
const cut = await ask.evaluate((el) => el.scrollWidth > el.clientWidth).catch(() => null);
check(askTxt.includes("删除后不能恢复"), `删除确认文案（${askTxt}）`);
await p.screenshot({ path: `${SHOTS}/${kind}-delete-confirm.png` });
info(`删除确认是否被截断：${cut}`);
check(errs.length === 0, `无页面错误 ${errs.join(";")}`);
await b.close();
finish();
