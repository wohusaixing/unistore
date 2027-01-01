# UniStore

> Windows 软件管理与磁盘清理工具 —— 人类用原生 GUI，AI 用 CLI / stdio MCP，两者共用同一套核心能力。

[![CI](https://github.com/wohusaixing/unistore/actions/workflows/ci.yml/badge.svg)](https://github.com/wohusaixing/unistore/actions/workflows/ci.yml)
[![Release](https://github.com/wohusaixing/unistore/actions/workflows/release.yml/badge.svg)](https://github.com/wohusaixing/unistore/actions/workflows/release.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Platform](https://img.shields.io/badge/platform-Windows%2010%20%2F%2011-0078D4)
![Go](https://img.shields.io/badge/Go-1.27%2B-00ADD8)

UniStore is a Windows software manager and disk cleaner with a native Go GUI, CLI, and MCP server.

## 截图

### 已安装软件：真实图标、来源、筛选与安装位置

![已安装软件](docs/images/installed-apps.png)

### 可升级软件：复选框列 + 三态全选

![全选可升级软件](docs/images/updates-selection.png)

### 批量选择：部分选中时表头显示半选

![部分选中](docs/images/updates-mixed.png)

## 功能

### 软件管理

- **已安装软件**：从 Windows 卸载注册表读取软件，显示真实应用图标（无法提取时使用默认图标）、来源、版本、发布者、scope、安装位置。
- **来源识别与筛选**：区分 `Winget` / `GitHub` / `官网` / `自定义` / `注册表` 来源，可按来源筛选并显示统计。
- **批量升级**：检查 Winget 可升级列表，表头三态复选框一键全选，无需手动输入包 ID；逐项升级后回读版本并写入审计日志。
- **失败建议**：安装器 1603、下载/网络错误、安装包哈希不匹配、Winget 无可用更新、权限/UAC 等问题会归类为可读原因与建议；不会绕过安装包哈希校验。
- **多来源安装/升级**：
  - **Winget**：按包 ID 安装/升级，支持当前用户/所有用户 scope。
  - **GitHub Releases**：便携 zip / 安装器 exe / MSI 自动选择，SHA-256 校验，支持已安装 GitHub 软件一键升级。
  - **官网源**：内置 PixPin stable/beta，支持自定义 `official-sites.json` manifest（GUI 内校验、保存并热重载）。
- **卸载与残留清理**：表头三态复选框多选卸载；每个成功卸载后自动扫描并清理该软件的高置信度残留。文件送入回收站，注册表先备份再删除，可恢复。

### 清理与磁盘

- 构建缓存（Rust `target`、Node `node_modules`、.NET `bin`/`obj`、Python 缓存、CMake/Gradle/Maven）
- AI 生成/绘图目录（ComfyUI `output`/`temp`、Stable Diffusion WebUI `outputs`/`tmp`）
- 系统缓存（`%TEMP%`、浏览器缓存、崩溃转储、缩略图缓存、Windows 更新缓存等）
- 自定义清理规则（路径/通配符）
- 重复文件（大小 + SHA-256，保留每组首副本）、空目录、零字节文件
- 磁盘占用分析（大目录/大文件），选中项可在资源管理器中打开
- 注册表残留扫描（失效启动项、孤立卸载项）、逐项备份/恢复
- 回收站/永久删除切换，默认走回收站
- 全量操作写入 JSONL 审计日志

### 工具链

- 检测与升级：Rust / Go / Python / pip / uv / Node / npm / Bun / OpenCode / Claude Code
- 工具链表同样提供复选框列与三态全选
- Winget 管理的运行时以 `winget show` 的版本为准，避免“可升级”与 Winget 源不一致

### 三种入口

- **GUI**：MyGo 原生界面（Go + GPU 绘制，无 WebView / 前端构建）；顶部 7 个页签：软件管理、升级与工具链、清理中心、深度清理、磁盘分析、规则与审计、设置与配置。
- **CLI**：`unistore help`。
- **MCP**：`unistore mcp`（stdio），让 AI 助手复用同一套安装、卸载、清理、审计服务。

## 安全设计

- 清理默认不删除任何东西：先扫描候选（大小、证据、风险、默认勾选），再由用户或 AI 明确选择执行。
- 文件默认送入回收站；注册表项删除前备份，可恢复。
- 需要管理员权限的操作会明确标记“需要管理员权限”，不会假装成功；可选的一次性管理员服务用于 HKLM / 机器级操作。
- 安装包哈希校验失败时不会跳过安全校验，只给出重试/官网安装/等待 Winget 源更新的建议。
- 所有写操作（安装、升级、卸载、删除、清理、恢复）写入审计。
- 更多安全说明与漏洞报告方式见 [SECURITY.md](SECURITY.md)。

## 下载与运行

从 [Releases](https://github.com/wohusaixing/unistore/releases) 下载最新 Windows 包：

- `unistore-vX.Y.Z-windows-amd64.zip`：包含 `unistore.exe`、README、LICENSE、CONTRIBUTING、SECURITY、`docs/`、`scripts/` 与 `SHA256SUMS.txt`。
- 解压后直接运行 `unistore.exe`（默认打开 GUI），无需安装运行时。
- 命令行使用同一可执行文件，例如 `unistore.exe help`、`unistore.exe inventory --limit 20`、`unistore.exe mcp`。
- 可选的机器级管理员服务（需要时以管理员身份运行一次）：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\install-service.ps1
.\unistore.exe service status
powershell -ExecutionPolicy Bypass -File scripts\uninstall-service.ps1
```

> 当前发布的可执行文件未做代码签名，Windows SmartScreen 可能提示“未知发布者”；请只从本仓库 Releases 下载并核对 `SHA256SUMS.txt`。

## 从源码构建

要求：Windows 10/11 x64、Go 1.27+（`go.mod` 当前为 1.27.3）。无需 Node/Bun 或前端构建。

```powershell
go test ./... -count=1 -p 1
go vet ./...
go build -o bin\unistore.exe .

.\bin\unistore.exe                 # GUI
.\bin\unistore.exe help            # CLI
.\bin\unistore.exe mcp             # stdio MCP
```

常用命令示例：

```powershell
unistore.exe inventory --limit 20
unistore.exe cleanup-scan --category build
unistore.exe registry-scan --category all
unistore.exe github-show --repo localsend/localsend
unistore.exe github-install --repo sharkdp/fd
unistore.exe github-upgrade --repo sharkdp/fd
unistore.exe toolchain-list
unistore.exe official-check --id pixpin --channel stable
unistore.exe duplicates-scan --root "$env:USERPROFILE\Downloads" --min-size 4096
unistore.exe empty-scan --root "$env:USERPROFILE\Projects"
unistore.exe recycle-empty --dry-run
```

## 设置与配置

GUI 的 **“设置与配置”** 页签提供常用配置入口，不需要手动寻找配置文件：

- 查看当前用户数据目录、规则配置文件、审计日志、官网源配置文件路径，并一键在资源管理器中打开。
- 在界面中直接编辑/保存/热重载 `official-sites.json`（自定义官网源），或恢复默认（清空自定义源）。
- 查看自定义清理规则数量、重新加载规则，或跳转到“规则与审计”页进行可视化添加/删除/启停。
- 检查**可选管理员服务**状态，并按需安装并启动或卸载（会触发 Windows UAC 确认）。

关于 `BC-UniStore` 目录名：它是最初开发时沿用下来的历史兼容名。为避免升级后丢失已有配置、审计与备份，当前版本继续沿用该目录；它不是运行依赖，也不影响功能。

| 位置 | 用途 |
| --- | --- |
| `%LOCALAPPDATA%\BC-UniStore` | 用户数据根目录：审计、升级状态、官网源配置、清理规则/扫描记录 |
| `%LOCALAPPDATA%\BC-UniStore\sources\official-sites.json` | 自定义官网源 manifest（也可在 GUI 内编辑） |
| `%ProgramData%\BC-UniStore\service` | 可选管理员服务的私有数据（注册表备份/扫描等） |

### 可选管理员服务

普通用户级安装、升级、卸载与清理**不需要**管理员服务。只有机器级操作（HKLM 注册表、Program Files、系统级清理等）才需要它。安装后它以 `LocalSystem` 运行，避免每次都弹出 UAC；安装/卸载会触发一次 Windows UAC 确认，卸载服务时默认保留 `%ProgramData%\BC-UniStore\service` 中的备份数据。

可在 GUI“设置与配置”页检查状态并按需操作，也可在管理员 PowerShell 中手动运行：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\install-service.ps1
.\unistore.exe service status
powershell -ExecutionPolicy Bypass -File scripts\uninstall-service.ps1
```

## 架构

```text
main.go                 入口：GUI / CLI / MCP / 管理员服务
internal/config         数据目录、配置、自定义清理规则
internal/audit          审计 JSONL
internal/inventory      已安装软件盘点、来源标注
internal/appicon        应用图标提取与默认图标
internal/packages       Winget 封装
internal/software       安装/升级/卸载统一服务（核验、审计）
internal/officialsite   官网源 manifest（内置 + 自定义）
internal/githubreleases GitHub Releases 安装/升级（zip/exe/msi）
internal/toolchain      工具链检测与升级
internal/cleanup        清理扫描、保护、回收站、磁盘分析
internal/deepclean      重复文件、空目录/空文件
internal/registryclean  注册表残留扫描/备份/恢复
internal/residual       卸载残留扫描与清理
internal/privileged     一次性管理员服务
internal/gui            MyGo 原生 UI
internal/cli            命令行入口
internal/mcp            stdio MCP 服务器
scripts/                安装服务脚本、GUI 自动化验证脚本与 winget 守护包装器
docs/                   架构文档与公开截图
```

核心分层：`internal/gui`、`internal/cli`、`internal/mcp` 只是入口；业务能力在 `internal/software`、`internal/cleanup`、`internal/registryclean` 等服务中复用，写操作统一经过安全校验与审计。

## 已知限制

- 仅支持 Windows 10/11 x64。
- 软件安装/升级依赖 Winget、GitHub 或官网源；厂商安装器自身失败、网络中断、Winget 清单哈希滞后无法由本工具绕过。
- 机器级操作（Program Files、HKLM 等）需要管理员权限或安装可选管理员服务。
- GUI 基于 MyGo `v1.0.0-beta.12`；原生表格复选框 API 尚在 MyGo 1.x 路线图中，当前复选框列与三态表头由 UniStore 在应用层实现，后续可平滑迁移。
- 发行包目前只提供 Windows 可执行文件 zip，不含 MSI/安装器。

## 参与贡献

欢迎提交 Issue 与 Pull Request，请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。安全问题请按 [SECURITY.md](SECURITY.md) 私下报告。

## 许可证

[MIT](LICENSE) © 2026 UniStore contributors
