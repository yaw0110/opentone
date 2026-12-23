// 各套件共用：读环境变量、启动浏览器、调测试 sidecar、记录 PASS/FAIL。
// 输出约定（run.sh 按行首统计）：每条检查一行 "PASS …" / "FAIL …"，INFO 行与缩进行不计数。
import { chromium, webkit } from "playwright";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const e = process.env;
export const kind = process.argv[2] || "chromium";
/** 测试 sidecar 的地址、令牌；页面地址（vite 必须在 1420，sidecar 的 CORS 只放行它） */
export const API = e.OT_API || "http://127.0.0.1:18951";
export const TOKEN = e.OT_TOKEN || "e2e";
export const URL0 = e.OT_URL || "http://localhost:1420/";
export const FAKE_PORT = e.FAKE_PORT || "18952";
/** 截图目录；DB 是测试 sidecar 的 SQLite 文件；OT_DATA 是它的数据目录 */
export const SHOTS = e.SHOTS || path.join(e.E2E_WORK || path.join(e.TMPDIR || os.tmpdir(), "opentone-e2e"), "shots-adhoc");
export const DB = e.DB || "";
export const DATA = e.OT_DATA || "";
/** 测试 sidecar 的 HOME（run.sh 给的隔离目录）：WorkBuddy 的 ~/.workbuddy/mcp.json 落在这里 */
export const HOME_DIR = e.OT_HOME || "";
fs.mkdirSync(SHOTS, { recursive: true });

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/** 带令牌调测试 sidecar，返回解析后的 JSON（解析失败返回文本）。 */
export async function api(p, init = {}) {
  const r = await apiRaw(p, init);
  const t = await r.text();
  try { return JSON.parse(t); } catch { return t; }
}
/** 同上，但返回 Response。 */
export function apiRaw(p, init = {}) {
  return fetch(API + p, { ...init, headers: { "X-Token": TOKEN, "Content-Type": "application/json", ...(init.headers || {}) } });
}
/** 直接查测试库（需要 sqlite3 命令行）。 */
export function sql(q) {
  if (!DB) throw new Error("环境变量 DB 未设置（测试库路径）；请经 run.sh 运行");
  return execFileSync("sqlite3", ["-separator", "|", DB, q]).toString().trim();
}

/** 起浏览器。测试照常播放，但不出声：WebKit 没有静音参数，所以在每个页面里把播放的元素设成 muted。 */
export async function launchBrowser(k = kind) {
  const b = await openBrowser(k);
  const newContext = b.newContext.bind(b);
  b.newContext = async (opts) => {
    const ctx = await newContext(opts);
    await ctx.addInitScript(() => {
      const play = HTMLMediaElement.prototype.play;
      HTMLMediaElement.prototype.play = function () {
        this.muted = true;
        return play.call(this);
      };
    });
    return ctx;
  };
  return b;
}
async function openBrowser(k) {
  if (k === "webkit") return webkit.launch();
  // 默认用本机 Chrome；E2E_CHROMIUM_CHANNEL= （置空）改用 Playwright 自带 Chromium
  const channel = e.E2E_CHROMIUM_CHANNEL ?? "chrome";
  return chromium.launch({ ...(channel ? { channel } : {}), args: ["--mute-audio", "--autoplay-policy=no-user-gesture-required"] });
}
/** 起浏览器 + 一个页面；p.errors 收集未捕获的页面异常。 */
export async function launch(k = kind, opts = {}) {
  const b = await launchBrowser(k);
  const ctx = await b.newContext({ viewport: opts.viewport || { width: 1280, height: 800 }, ...(opts.ctx || {}), ...(opts.context || {}) });
  const p = await ctx.newPage();
  p.errors = [];
  p.on("pageerror", (err) => p.errors.push(String(err)));
  return { b, ctx, p };
}

let passN = 0, failN = 0;
/** 一条检查：一行 PASS/FAIL。 */
export function check(cond, msg) {
  if (cond) { passN++; console.log("PASS " + msg); } else { failN++; console.log("FAIL " + msg); }
  return !!cond;
}
export const info = (msg) => console.log("INFO " + msg);

function crash(err) {
  failN++;
  console.log("FAIL 脚本异常：" + String((err && err.stack) || err).split("\n").slice(0, 4).join(" | "));
  process.exit(1);
}
process.on("uncaughtException", crash);
process.on("unhandledRejection", crash);
/** 套件结尾调用：打印汇总行（# 开头不计数），失败时退出码为 1。 */
export function finish() {
  console.log(`# ${kind}: ${passN} PASS, ${failN} FAIL`);
  process.exitCode = failN ? 1 : 0;
}

/**
 * 按用例分组的写法（app / agent / phone）：test(id, title, fn, page) 里 fn 收到 { check, shot }，
 * 该用例内任一 check 失败或抛异常，整条用例记 1 条 FAIL（并自动截图）。ONLY=正则 只跑匹配的用例 id。
 */
export function runner(k = kind) {
  const only = e.ONLY ? new RegExp(e.ONLY) : null;
  return {
    dir: SHOTS,
    async test(id, title, fn, page) {
      if (only) {
        only.lastIndex = 0; // a global or sticky pattern would skip every second case
        if (!only.test(id)) return;
      }
      const fails = [];
      const chk = (cond, msg) => { if (!cond) fails.push(msg); return cond; };
      const shot = async (name, p = page()) => { const f = `${SHOTS}/${k}-${id}-${name}.png`; await p.screenshot({ path: f }); return f; };
      const t0 = Date.now();
      let err = "";
      try { await fn({ check: chk, shot }); } catch (x) { err = String((x && x.stack) || x).split("\n").slice(0, 3).join(" | "); }
      const bad = fails.length > 0 || err;
      if (bad) { try { await shot("FAIL"); } catch {} }
      const head = `${id} ${title} (${Date.now() - t0}ms)`;
      if (bad) { failN++; console.log(`FAIL ${head}` + fails.map((x) => `\n   - ${x}`).join("") + (err ? `\n   ! ${err}` : "")); }
      else { passN++; console.log(`PASS ${head}`); }
    },
    save() {},
  };
}

/** 切 App / Agent 模式（侧栏底部的单选）。 */
export async function setMode(p, mode) {
  const r = p.getByRole("radio", { name: mode, exact: true });
  if (!(await r.isChecked())) await r.click();
  await p.waitForTimeout(500);
}
/** 页面横向是否溢出（手机断点回归项）。 */
export const overflowsX = (p) => p.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
