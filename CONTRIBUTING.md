# 贡献指南

感谢你愿意改进 UniStore！无论是 bug 报告、文档修订、截图还是代码，都欢迎参与。English contributions are welcome too.

## 行为准则

- 尊重他人，围绕技术问题讨论。
- 不提交真实密钥、token、本机用户名、私人路径、未脱敏截图或私有软件清单。
- 不提交绕过安全校验的功能（例如跳过安装包哈希、伪造管理员结果、无确认批量删除系统目录）。

## 报告问题

提交 Issue 时请尽量包含：

1. Windows 版本、UniStore 版本（`unistore.exe version`）与复现步骤。
2. 期望结果与实际结果。
3. 相关日志/错误信息（请先脱敏）。
4. 如涉及界面，请附截图；请遮蔽本机用户名、安装路径等私人信息。

安全问题不要开公开 Issue，请按 [SECURITY.md](SECURITY.md) 私下报告。

## 开发环境

- Windows 10/11 x64
- Go 1.27+（以 `go.mod` 为准）
- 无需 Node/Bun/WebView；GUI 使用 [MyGo](https://github.com/egoist/mygo) 原生 UI

```powershell
go mod download
go test ./... -count=1 -p 1
go vet ./...
go build -o bin\unistore.exe .
```

## 架构与代码约定

- **分层**：`internal/gui`、`internal/cli`、`internal/mcp` 只是入口；业务逻辑放到 `internal/software`、`internal/cleanup`、`internal/registryclean` 等服务中，避免入口层重复实现。
- **高内聚低耦合**：UI 组件、来源解析、清理扫描、权限服务各自单一职责；可复用的 UI 组件放在 `internal/gui` 对应文件中（例如 `selection_ui.go` 的复选框列/三态表头）。
- **安全优先**：
  - 清理先扫描、再显式执行；默认回收站；注册表先备份再删除。
  - 管理员操作必须如实返回“需要管理员权限”，不能假装成功。
  - 不绕过 Winget/安装包哈希校验。
  - 所有写操作写审计日志。
- **不写死本机信息**：不要让代码、测试默认值或文档示例依赖个人用户名/本机路径；用环境变量或运行时探测。
- **兼容性**：数据目录 `%LOCALAPPDATA%\BC-UniStore` 是历史兼容名，不要随意改名；变更状态文件/CLI/MCP 输出时注意向后兼容。

## 提交 Pull Request

1. Fork 仓库并从 `main` 创建分支，例如 `feat/...`、`fix/...`。
2. 保持提交聚焦，说明“为什么改”与“改了什么”。
3. 行为变更需带测试；UI 变更建议附脱敏截图。
4. 本地至少通过：
   ```powershell
   go test ./... -count=1 -p 1
   go vet ./...
   go build -o bin\unistore.exe .
   ```
5. 提交 PR 后等待 CI（`test-build`）通过；维护者会进行 Review。
6. 不提交 `bin/`、`build/`、`dist/`、`*.exe`、临时日志或测试生成物（已在 `.gitignore` 中忽略）。

## GUI 自动化验证

仓库内的 `scripts/gui-*.ps1` 用于安全验证 GUI，需要 MyGo 的 automation 能力：

- 使用单独的 e2e 构建（`go build -tags e2e ...`，`automation_e2e.go` 注册插件）。
- `scripts/e2e-winget-guard` 会放行只读 Winget 命令、拦截并记录任何 `install`/`uninstall`/`upgrade --id` 变更，避免自动化测试改动真实软件。
- 运行脚本前请阅读脚本内容，不要对真实系统软件执行破坏性测试。

## 发布流程（维护者）

- 推送到 `main` 会触发 `.github/workflows/ci.yml`（Windows 上测试、vet、构建）。
- 推送 `v*` 标签会触发 `.github/workflows/release.yml`：测试 → 构建带版本号的 `unistore.exe` → 打包 `unistore.exe`、README、LICENSE、CONTRIBUTING、SECURITY、`docs/`、`scripts/` 与 `SHA256SUMS.txt` → 创建 GitHub Release。
- 发布前请确认 `main` 的 CI 全绿，并在本地完成一次构建验证。
