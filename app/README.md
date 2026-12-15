# OpenTone 前端与 Tauri 壳

Vue 3 + TypeScript + Pinia（`src/`）和 Tauri v2 壳（`src-tauri/`）。构建、调试与发版步骤见仓库根的 `CLAUDE.md` 与 `docs/wiki/platform/build-release.md`。

```bash
npm ci
npx vue-tsc --noEmit && npx vitest run   # 类型检查与单元测试
npm run tauri -- build --bundles app,dmg  # Mac 打包（先编 sidecar，再 vite build）
```
