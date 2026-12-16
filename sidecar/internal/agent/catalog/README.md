# models.dev 目录快照

这里的文件都由 `scripts/gen-model-catalog.py` 生成，不要手改（`catalog.go.txt` 是 `catalog.go` 的模板）：

| 文件 | 是什么 |
|---|---|
| `catalog.json` | 裁剪后的目录，由 `catalog.go` 的 `go:embed` 嵌进 sidecar（约 480 KB，硬上限 1 MB） |
| `catalog.go` | 读取它的小包：`Get`、`ByEnv`、`ProviderFor`、`ContextWindow` |
| `catalog.go.txt` | `catalog.go` 的模板（脚本把抓取日期与服务商个数填进去） |
| `LICENSE-models.dev` | models.dev 仓库的 LICENSE 原文（MIT） |

- **来源**：<https://models.dev/api.json>，仓库 <https://github.com/sst/models.dev>。
- **抓取日期**：见 `catalog.go` 的 `Fetched`。
- **许可证**：MIT，Copyright (c) 2025 models.dev。原文取自
  <https://raw.githubusercontent.com/sst/models.dev/master/LICENSE>（2026-12-16 再次核对，与
  `LICENSE-models.dev` 逐字相同；仓库的默认/发布分支是 `master`，`main` 上那个地址返回 404）。
  署名写在仓库根目录 `README.md` 的「许可证」一节。
- **裁剪**：只留有 `api` 地址（OpenAI 兼容）的服务商与两个本机服务；每个服务商留 `id` / `name` / `api` /
  `env` / `doc`，每个模型留 `id` / `name` / `tool_call` / `limit.context`。models.dev 里没有 `api` 的一方
  服务商由脚本里的小表补上地址（每个地址附官方文档链接，脚本头部有实测结果）。`tool_call: false` 的模型
  不要（助手用不了）。国内服务商换成官方文档上的国内站地址，Perplexity 不进目录（没有 `/models`）。
  体积：裁剪后约 480 KB（目标 ≤ 512 KB，硬上限 1 MB）；一个服务商的模型超过 30 个时按脚本头部的顺序再收。
  `name` 与 `id` 只差大小写时不存，读的时候按 `Title()` 显示；少数服务商（OpenAI、DeepSeek、xAI、通义千问、
  硅基流动、Together、DeepInfra）的官方写法由脚本的 `DISPLAY_NAMES` 固定下来。

重新生成：

```bash
python3 scripts/gen-model-catalog.py                       # 从 models.dev 抓
HTTPS_PROXY=http://127.0.0.1:7890 python3 scripts/gen-model-catalog.py   # 需要代理时
cd sidecar && go test ./internal/agent/catalog
```
