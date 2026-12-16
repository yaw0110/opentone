#!/usr/bin/env python3
"""gen-model-catalog.py — 从 models.dev 生成 OpenTone 内置的服务商目录快照。

用法：
    python3 scripts/gen-model-catalog.py                 # 从 https://models.dev/api.json 抓一份并重新生成
    python3 scripts/gen-model-catalog.py --input api.json  # 用已经下载好的文件
    HTTPS_PROXY=http://127.0.0.1:7890 python3 scripts/gen-model-catalog.py   # 需要代理时

生成两样东西（都在 sidecar/internal/agent/catalog/ 下）：

  catalog.json   裁剪后的目录：只留带 api 地址（即 OpenAI 兼容）的服务商与两个本机服务；每个服务商
                 只留 id / name / api / env / doc（本机服务多一个 local: true），每个模型只留
                 id / tool_call / limit.context（name 与 id 只差大小写时不存，读的时候按 id 显示）。
                 裁剪后再按下面「体积」一节的顺序继续减，直到明显小于 1 MB。
  catalog.go     把 catalog.json 用 go:embed 嵌进 sidecar；由同目录的 catalog.go.txt 填上抓取日期与
                 服务商个数生成，不要手改。

体积（从大到小依次收，每收一步都重新量）：
  1. 固定规则：本机上的服务只收下面 LOCAL 的两个（models.dev 里还有几个指向 127.0.0.1 的自己跑的
     网关，那是「这个程序」，不是已知的服务商）；name 与 id 相同（只差大小写）的模型名与服务商名不存，
     读的时候按 id 显示；tool_call 明确为 false 的模型不要（助手用不了，目录
     里留着只会占地方）；doc 只给置顶的那几个服务商（「去申请 Key」的链接）；
  2. 一个服务商的模型超过 MAX_MODELS_PER_PROVIDER（30）个：只留支持工具调用的；还多就只留前 30 个
     （按 id 排序，结果是确定的）。一个 Key 转卖几百上千个模型的网关（OpenRouter 371 个、各家聚合网关）
     占得最多，它们的模型列表只在取不到 /models 时才会用到，所以一视同仁地封顶；CURATED 里只有 deepseek、
     alibaba（51 个）这些小于 40 的不会被收；
  3. 一个服务商的模型超过 CROSS_MODELS（20）个、又不在 CURATED 里、又需要 Key：只留支持工具调用的
     （需要 Key 的服务商的模型列表只在取不到 /models 时才会用到；这是最后的一道，实际用不到）。
  目标 MAX_BYTES（512 KB）；超过 1 MB 直接失败。CURATED 与服务商本身的条目永远不删。

写入前会校验：至少 100 个服务商、每个服务商都是 https 或回环 http 地址、体积不超过 1 MB。任何一条不满足
都直接失败，不写文件。生成后跑 `cd sidecar && go test ./internal/agent/catalog` 再提交。

出处与许可：https://models.dev（仓库 https://github.com/sst/models.dev，MIT，Copyright (c) 2025 models.dev）。
许可证原文见 sidecar/internal/agent/catalog/LICENSE-models.dev（2026-12-17 与仓库 master 分支逐字相同）；
署名见 README.md「许可证」。

国内用户优先国内站：models.dev 给国内服务商的地址是国际站（DashScope 是 International、Moonshot 是
api.moonshot.ai、SiliconFlow 是 .com），API Key 两边不通用，所以下面 DOMESTIC 把它们换成官方文档上的国内站
地址（逐一核对过，见每一项后面的文档链接）：
  - DeepSeek：https://api.deepseek.com（文档示例不带 /v1），<https://api-docs.deepseek.com/>
  - 阿里百炼（DashScope）兼容模式：https://dashscope.aliyuncs.com/compatible-mode/v1，
    <https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope>。这一页现在推荐带业务
    空间 id 的 {WorkspaceId}.cn-beijing.maas.aliyuncs.com，但写明「原 https://dashscope.aliyuncs.com 域名仍可
    正常使用」：通用地址只能写成这个，否则模板里要填 id。
  - 月之暗面 Kimi：https://api.moonshot.cn/v1，<https://platform.moonshot.cn/docs>
  - 智谱：https://open.bigmodel.cn/api/paas/v4/，<https://docs.bigmodel.cn/cn/guide/develop/openai/introduction>
  - 硅基流动：https://api.siliconflow.cn/v1，<https://docs.siliconflow.cn/cn/userguide/quickstart>
"""
import argparse
import datetime
import json
import os
import sys
import urllib.parse
import urllib.request

SOURCE = "https://models.dev/api.json"
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT_DIR = os.path.join(ROOT, "sidecar", "internal", "agent", "catalog")
MAX_BYTES = 1 << 20
TARGET_BYTES = MAX_BYTES // 2  # 裁剪目标：512 KB（「明显小于 1 MB」）
MAX_MODELS_PER_PROVIDER = 30
CROSS_MODELS = 20  # 第 3 步只收这么多模型以上的服务商（实际用不到，见文件头）

# models.dev 里没有 api 字段的一方服务商（它们用专用 SDK 包，SDK 里写死了地址），另备一张小表。
# 只收能用 OpenAI 兼容接口的。地址按各方官方文档核对，并用 GET {base}/models 实测（2026-12-17，
# 走 -x http://127.0.0.1:7890）：除 Perplexity 外都是 401「缺 Key」，说明地址与 /models 都在；
# Perplexity 的 /models 是 404（它不提供列出模型的接口，见它的 quickstart）。
#   openai       https://platform.openai.com/docs/api-reference        GET https://api.openai.com/v1/models        401
#   xai          https://docs.x.ai/docs/api-reference                  GET https://api.x.ai/v1/models               401
#   groq         https://console.groq.com/docs/openai                  GET https://api.groq.com/openai/v1/models    401
#   mistral      https://docs.mistral.ai/getting-started/models/       GET https://api.mistral.ai/v1/models         401
#   togetherai   https://docs.together.ai/docs/openai-api-compatibility
#                                                                      GET https://api.together.xyz/v1/models      401
#   deepinfra    https://deepinfra.com/docs/openai_api                 GET https://api.deepinfra.com/v1/openai/models  200
#   perplexity   https://docs.perplexity.ai/getting-started/quickstart GET https://api.perplexity.ai/models         404
# 官方文档原话（核对时看到的）：OpenAI 的 base URL 是 https://api.openai.com/v1；xAI 是 https://api.x.ai/v1；
# Groq 兼容层在 /openai/v1；Mistral 是 https://api.mistral.ai/v1；Together 是 https://api.together.xyz/v1；
# DeepInfra 的 OpenAI 兼容地址是 /v1/openai；Perplexity 的地址是 https://api.perplexity.ai（不带 /v1）。
EXTRA_APIS = {
    "openai": "https://api.openai.com/v1",               # https://platform.openai.com/docs/api-reference
    "xai": "https://api.x.ai/v1",                        # https://docs.x.ai/docs/api-reference
    "groq": "https://api.groq.com/openai/v1",            # https://console.groq.com/docs/openai
    "mistral": "https://api.mistral.ai/v1",              # https://docs.mistral.ai/getting-started/models/
    "togetherai": "https://api.together.xyz/v1",         # https://docs.together.ai/docs/openai-api-compatibility
    "deepinfra": "https://api.deepinfra.com/v1/openai",  # https://deepinfra.com/docs/openai_api
    "perplexity": "https://api.perplexity.ai",           # https://docs.perplexity.ai/getting-started/quickstart
}

# 没有「列出模型」接口（GET {base}/models）的服务商。模型表单取不到 /models 时才用目录里的列表，
# 它们连列表也对不上，就不进目录（一个空的下拉只会让人以为它坏了）。
NO_MODEL_LIST = {"perplexity"}

# 国内站地址（见文件头）。只换地址，不换名字与变量名。
DOMESTIC = {
    "alibaba": "https://dashscope.aliyuncs.com/compatible-mode/v1",
    "moonshotai": "https://api.moonshot.cn/v1",
    "siliconflow": "https://api.siliconflow.cn/v1",
    "zhipuai": "https://open.bigmodel.cn/api/paas/v4/",
}

# 本机服务：不需要 Key，走回环地址（agent.SecureBaseURL 只放行回环的 http）。
LOCAL = [
    {"id": "ollama", "name": "Ollama（本机）", "api": "http://127.0.0.1:11434/v1",
     "env": [], "doc": "https://ollama.com/download", "local": True},
    {"id": "lmstudio", "name": "LM Studio（本机）", "api": "http://127.0.0.1:1234/v1",
     "env": [], "doc": "https://lmstudio.ai/docs/app/api/endpoints/openai", "local": True},
]

# 最常用的：模型表单置顶这些，它们的模型列表不按下面的规则收（顺序就是界面上的顺序）。
CURATED = [
    "deepseek", "siliconflow", "moonshotai", "zhipuai", "alibaba", "openrouter", "openai",
    "ollama", "lmstudio", "xai", "groq", "mistral", "togetherai",
]


def size(providers):
    return len(json.dumps(providers, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode())


def cap_models(providers):
    """第 2 步：每个服务商最多 MAX_MODELS_PER_PROVIDER 个模型，先只留支持工具调用的。
    返回改动过的服务商。结果与输入顺序无关（按 id 排序）。"""
    changed = []
    for pid in sorted(providers):
        models = providers[pid]["models"]
        if len(models) <= MAX_MODELS_PER_PROVIDER:  # openrouter's 371 models are the largest entry by far
            continue
        tools = {k: v for k, v in models.items() if v.get("tool_call")}
        if len(tools) > MAX_MODELS_PER_PROVIDER:
            tools = dict(sorted(tools.items())[:MAX_MODELS_PER_PROVIDER])
        providers[pid]["models"] = tools
        changed.append(pid)
    return changed


def trim_cross(providers):
    """第 3 步：只有还很不够小时才用到：非 CURATED、需要 Key 的服务商（模型多）只留支持工具调用的。"""
    changed = []
    for pid in sorted(providers):
        p = providers[pid]
        if pid in CURATED or not p["env"] or len(p["models"]) <= CROSS_MODELS:
            continue
        p["models"] = {k: v for k, v in p["models"].items() if v.get("tool_call")}
        changed.append(pid)
    return changed


LOCAL_IDS = {loc["id"] for loc in LOCAL}


def is_loopback(api):
    host = urllib.parse.urlsplit(api).hostname or ""
    return host in ("127.0.0.1", "localhost", "::1") or host.startswith("127.")


def normalize(api):
    api = api.strip().rstrip("/")
    if not api or "${" in api:  # 地址里有变量占位（${ACCOUNT}.…）：不是一个能用的地址
        return ""
    if api.startswith("https://"):
        return api
    if api.startswith("http://127.0.0.1:") or api.startswith("http://localhost:"):
        return api  # 本机服务
    return ""


def model_entry(mid, m):
    """一个模型：id（就是未知字段名）、tool_call、limit.context。name 与 id 只差大小写时不存。"""
    mm = {"id": mid}
    name = (m.get("name") or "").strip()
    if name and name.lower() != mid.lower():
        mm["name"] = name
    if "tool_call" in m:  # 没有 = 不知道；false 与 true 都要存下来
        mm["tool_call"] = bool(m["tool_call"])
    ctx = (m.get("limit") or {}).get("context")
    if isinstance(ctx, int) and ctx > 0:
        mm["limit"] = {"context": ctx}
    return mm


# 显示名：models.dev 有、且与 id 不是只差大小写（只差大小写时读的时候按 id 显示，不存）。
# 有几家 models.dev 的名字不合适（xai 写成了「SpaceXSI」），按官方品牌名换掉；名字只在界面上显示。
DISPLAY_NAMES = {
    "xai": "xAI",
    # id 只差大小写的也存下来：读的时候拼出来的名字是「Deepseek」，官方写法是「DeepSeek」
    "openai": "OpenAI",
    "deepseek": "DeepSeek",
    "togetherai": "Together AI",
    "deepinfra": "DeepInfra",
    "alibaba": "通义千问（阿里云百炼）",
    "siliconflow": "硅基流动 SiliconFlow",
}


def trim(providers):
    out = {}
    for pid, p in providers.items():
        api = normalize(DOMESTIC.get(pid) or p.get("api") or EXTRA_APIS.get(pid) or "")
        if not api:
            if p.get("api"):
                print("skip %s: api %r is neither https nor loopback" % (pid, p.get("api")), file=sys.stderr)
            continue
        if is_loopback(api) and pid not in LOCAL_IDS:  # some other program on this machine: not a service we know
            print("skip %s: a service on this machine that is not one of ours (%s)" % (pid, api), file=sys.stderr)
            continue
        models = {}
        for mid, m in (p.get("models") or {}).items():
            if m.get("tool_call") is False:  # cannot call tools: the assistant cannot use it at all
                continue
            models[mid] = model_entry(mid, m)
        out[pid] = {"id": pid, "api": api,
                    "env": [e for e in (p.get("env") or []) if isinstance(e, str)],
                    "models": models}
        name = DISPLAY_NAMES.get(pid) or (p.get("name") or pid).strip()
        # a name that says more than the id is stored; one that only repeats the id is not — unless it is
        # ours and spelled its own way ("OpenAI" must not be read back as a spelling of the id)
        if name.lower() != pid.lower() or (pid in DISPLAY_NAMES and name != name.lower()):
            out[pid]["name"] = name
        if (p.get("doc") or "") and pid in CURATED:  # 「去申请 Key」: only the services the form shows first
            out[pid]["doc"] = p.get("doc")
    for pid in NO_MODEL_LIST:
        out.pop(pid, None)  # no model list to offer: not a service the form can fill in (see NO_MODEL_LIST)
    for loc in LOCAL:  # 本机服务：地址、要不要 Key 以这里为准，模型列表只有一份（目录里的默认列表）
        cur = out.get(loc["id"], {})
        out[loc["id"]] = dict({"id": loc["id"], "name": loc["name"], "api": loc["api"], "env": [],
                               "doc": loc["doc"], "local": True, "models": cur.get("models") or {}})
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--input", help="本地的 api.json（不下载）")
    ap.add_argument("--date", help="抓取日期（UTC，YYYY-MM-DD），默认今天")
    args = ap.parse_args()

    if args.input:
        with open(args.input, "rb") as f:
            raw = f.read()
    else:
        req = urllib.request.Request(SOURCE, headers={"User-Agent": "OpenTone-catalog-generator"})
        with urllib.request.urlopen(req, timeout=120) as resp:
            raw = resp.read()
    fetched = args.date or datetime.datetime.now(datetime.timezone.utc).date().isoformat()
    providers = trim(json.loads(raw.decode("utf-8")))
    missing = [pid for pid in CURATED + list(EXTRA_APIS) if pid not in providers and pid not in NO_MODEL_LIST]
    if missing:
        sys.exit("models.dev no longer has %s; update CURATED / EXTRA_APIS" % ", ".join(missing))
    if len(providers) < 100:
        sys.exit("only %d providers; the download or the source shape is wrong" % len(providers))

    print("trimmed to %d bytes" % size(providers), file=sys.stderr)
    changed = cap_models(providers)
    if changed:
        print("capped to %d models: %s" % (MAX_MODELS_PER_PROVIDER, ", ".join(changed)), file=sys.stderr)
    print("capped to %d bytes" % size(providers), file=sys.stderr)
    if size(providers) > TARGET_BYTES:
        changed = trim_cross(providers)
        if changed:
            print("trimmed to tool-calling models: %s" % ", ".join(changed), file=sys.stderr)
        print("trimmed to %d bytes" % size(providers), file=sys.stderr)
    for pid, p in providers.items():
        if not p["api"]:
            sys.exit("%s has no api address" % pid)

    doc = {
        "source": SOURCE,
        "fetched": fetched,  # UTC: the same moment is the same day wherever the script runs
        "license": "MIT (Copyright (c) 2025 models.dev)",
        "providers": providers,
    }
    text = json.dumps(doc, ensure_ascii=False, sort_keys=True, separators=(",", ":")) + "\n"
    n = len(text.encode("utf-8"))
    if n > MAX_BYTES:
        sys.exit("trimmed catalog is %d bytes; it must stay under 1 MB" % n)

    os.makedirs(OUT_DIR, exist_ok=True)
    with open(os.path.join(OUT_DIR, "catalog.json"), "w", encoding="utf-8") as f:
        f.write(text)
    print("wrote %s: %d providers, %d bytes" % (os.path.join(OUT_DIR, "catalog.json"), len(providers), n))

    # 生成 sidecar/internal/agent/catalog/catalog.go（catalog.json 前面那段说明与校验在 catalog.go.txt 里）。
    with open(os.path.join(OUT_DIR, "catalog.go.txt"), encoding="utf-8") as f:
        go = f.read()
    go = go.replace("@FETCHED@", doc["fetched"]).replace("@PROVIDERS@", str(len(providers)))
    with open(os.path.join(OUT_DIR, "catalog.go"), "w", encoding="utf-8") as f:
        f.write(go)
    print("wrote %s" % os.path.join(OUT_DIR, "catalog.go"))


if __name__ == "__main__":
    main()
