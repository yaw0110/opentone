# 参与 OpenTone

欢迎提 issue 和 PR。动手前请先读：

- [`docs/wiki/README.md`](docs/wiki/README.md) 与 [`docs/wiki/INDEX.md`](docs/wiki/INDEX.md)：业务规则、代码位置、设计理由；按“我要改 X，该读哪几页”找页面。
- [`CLAUDE.md`](CLAUDE.md)：目录结构、硬规则、常用命令（对人和 AI 编程助手都适用）。

## 开发环境

Go（版本见 `sidecar/go.mod`）、Node 22、Rust（stable）；Mac 打包需要 Xcode 命令行工具，Android 打包还需要 JDK 17 与 NDK 27.2.12479018。命令见 `CLAUDE.md`「常用命令」。

## 提交前

```bash
cd sidecar && go vet ./... && go test -race ./...
cd app && npx vue-tsc --noEmit && npx vitest run
scripts/wiki-check.sh                 # 改了 wiki 或挪了代码时
scripts/e2e/run.sh <套件>              # 改了界面行为时（用法见 scripts/e2e/README.md）
```

- **改代码的同一个提交里改 wiki**：行为、规则、默认值、接口、表结构变了，就改对应页面。
- **修缺陷先写能复现的测试**，再在 `docs/DEFECTS.md` 记一条（现象、复现、方案、采用方案）；改掉不合理的旧逻辑记到 `docs/REBUILD.md`。
- 改了接口响应的形状：`cd sidecar && go test ./internal/api -run Contract -update`，确认 `testdata/contract` 的差异都是有意的。
- 数据库迁移只追加，不改已发布的项；业务数据一律软删（见 `docs/wiki/platform/data-store.md`）。
- 样式只用 `app/src/styles/tokens.css` 里的变量。

## 关于音源插件

- 本仓库**不接收任何商业音乐平台的插件或接口代码**（包括示例、测试数据里的真实接口细节）。主程序不带在线平台；`docs/plugin-examples/` 只放假数据或开放授权接口的示例。
- 想改插件运行时、宿主接口 `ot.*` 或安全边界，请先开 issue 讨论；宿主接口 `@api 1` 只增不改。
- 写插件见 [`docs/PLUGIN-API.md`](docs/PLUGIN-API.md)，可用 `sidecar/cmd/opentone-plugin-check` 逐项检查。

## 安全问题

请**不要**在公开 issue 里贴漏洞细节或密钥；用 GitHub 的 “Report a vulnerability”（Security 标签页）私下报告。

## 许可证

提交的代码按 [GPL-3.0](LICENSE) 许可。
