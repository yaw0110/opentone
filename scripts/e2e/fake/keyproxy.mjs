// 真模型套件用的回环代理：把请求转给上游并加上 Key。Key 只从环境变量读，不落盘、不打印。
//   OT_KEY        上游的 API Key（必填）
//   OT_UPSTREAM   上游接口根，如 https://example.com/api/v1（必填，没有默认值）
//   KEYPROXY_PORT 监听端口（默认 18996，只绑 127.0.0.1）
import http from "node:http";
import https from "node:https";

const KEY = process.env.OT_KEY, RAW = process.env.OT_UPSTREAM;
if (!KEY || !RAW) { console.error("keyproxy: 需要环境变量 OT_KEY 与 OT_UPSTREAM"); process.exit(1); }
const UP = new URL(RAW.endsWith("/") ? RAW : RAW + "/");
const lib = UP.protocol === "http:" ? http : https;
http.createServer((req, res) => {
  const rel = req.url.replace(/^\/v1\//, "");
  const up = lib.request(new URL(rel, UP), { method: req.method, headers: { ...req.headers, host: UP.host, authorization: `Bearer ${KEY}` } }, (r) => { res.writeHead(r.statusCode, r.headers); r.pipe(res); });
  up.on("error", () => { res.writeHead(502); res.end(); });
  req.pipe(up);
}).listen(+process.env.KEYPROXY_PORT || 18996, "127.0.0.1", () => console.log("keyproxy up"));
