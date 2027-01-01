# UniStore 目标架构（Go + MyGo 原生 UI）

## 目标

一个同时服务人类和 AI 的 Windows 软件管理与磁盘清理产品：

- **AI 入口**：`unistore` CLI + `unistore mcp`（stdio MCP，本地命名管道/stdio，不监听网络端口）。
- **人类入口**：`unistore`（默认启动 MyGo 原生 GPU 界面，无 WebView、无前端构建）。
- **同一套能力**：GUI、CLI、MCP 共用 `internal/*` 服务层，不写两套删除/安装逻辑。

## 分层

```text
入口层      main.go -> internal/gui | internal/cli | internal/mcp
应用层      internal/software（盘点/安装/升级/卸载） internal/cleanup.Service（清理/规则/磁盘分析）
领域层      internal/cleanup（Scanner/Deleter/Protection） internal/inventory internal/packages
平台层      internal/winauto（Win32/回收站/注册表/管理员检测/命名管道服务）
基础层      internal/config（数据目录/配置） internal/audit（JSONL 审计）
```

依赖方向只能自上而下；`cleanup` 不依赖 `cli/mcp/gui`；`inventory`/`packages` 不依赖 `cleanup`。

## 清理引擎

接口：

- `Scanner`：`ID()`、`Category()`、`Name()`、`Scan(ctx) ([]Item, []string)`。新增清理类别（如微信、QQ）只需新增 Scanner 或添加自定义规则。
- `Deleter`：`Delete(path, kind, mode) (status, error)`。`Recycle` 走 Shell 回收站（`SHFileOperationW`），`Permanent` 做安全递归删除（不跟随重解析点，清只读位，长路径前缀）。
- `Service`：扫描编排、去重、稳定 ID（类别+扫描器+规范化路径的 SHA-256 前 8 字节）、扫描记录保存（`%LOCALAPPDATA%\BC-UniStore\cleanup\scans\cs-*.json`）、执行前新鲜校验、结果与审计。

类别与默认选择：

| 类别 | 扫描器 | 默认勾选 |
| --- | --- | --- |
| `build` 构建缓存 | Rust `target`（父目录 `Cargo.toml`）、Maven `target`（`pom.xml`）、Node `node_modules`（`package.json`）、.NET `bin`/`obj`（`*.csproj`/`*.sln`）、Python `__pycache__`/`.pytest_cache`/`.mypy_cache`/`.ruff_cache`、CMake `CMakeFiles`/含 `CMakeCache.txt` 的 `build`、Gradle `.gradle` | 是 |
| `ai` AI 生成/绘图目录 | ComfyUI `output`/`temp`/`outputs`；Stable Diffusion WebUI `outputs`/`tmp` | 否（用户内容） |
| `system` 系统/磁盘清理 | `%TEMP%`/`%LOCALAPPDATA%\Temp` 过期项、`CrashDumps`、`INetCache`、缩略图缓存、Chrome/Edge/Brave/Firefox 缓存、`%WINDIR%\Temp`、`SoftwareDistribution\Download`、WER 报告（后三者需管理员） | 是（需管理员的项在普通权限下不可选） |
| `custom` 自定义规则 | `config.Rule`（绝对路径或 `*`/`?`/`**` 通配符，支持 `%ENV%`） | 默认否，规则可设 `defaultSelected` |

硬保护（任何入口不可绕过）：驱动器根、`%WINDIR%`、`Program Files`、`Program Files (x86)`、`ProgramData`、用户目录根、`%LOCALAPPDATA%`、`%APPDATA%`、`C:\Users`、以及上述位置的祖先目录；重解析点/符号链接；不存在的路径。

执行流程：`cleanup-scan` 生成 `scanId` 与候选项（含大小、修改时间、证据、风险、是否默认勾选、是否可选/阻塞原因）→ `cleanup-execute --scan ... --item ... [--mode recycle|permanent]` 重新校验后逐项删除并返回逐项结果；`cleanup-run` 为扫描并执行默认勾选项的便捷组合。

## 软件管理

- `internal/inventory`：读取 HKLM（64/32 位视图）与 HKCU 的 Uninstall 注册表项，跳过 `SystemComponent=1` 与无 `DisplayName` 项，生成稳定 ID。
- `internal/packages`：Winget 封装（`search`/`list`/`upgrade` 列表解析；`install`/`upgrade`/`uninstall` 带 `--exact --accept-* --disable-interactivity` 参数，超时控制，输出保留）。
- `internal/software.Service`：安装/升级/卸载前盘点与参数校验，执行后重新盘点核验；返回 `Verified`/`Unverified`/`Failed`，写审计。

## 权限模型

- 普通权限：用户目录清理、回收站、自定义规则、Winget 用户态操作直接执行。
- 需要管理员的项（HKLM、Program Files、Windows 目录、机器级卸载器）在普通权限下标 `selectable=false` 并注明原因；后续由一次性授权服务（N4）在管理员上下文执行，AI/GUI 不重复弹 UAC。
- 不静默提权；从不把失败说成成功。

## 入口协议

CLI 输出 JSON 信封：`{ok, command, data?, error?}`，退出码 0 成功、2 参数错误、3 未找到、4 需要权限、6 未完成、7 核验失败、13 内部错误。

MCP 工具（与 CLI 共用服务）：

`software_inventory`、`software_details`、`software_search`、`software_upgrades`、`software_install`、`software_upgrade`、`software_uninstall`、`cleanup_categories`、`cleanup_scan`、`cleanup_execute`、`cleanup_run`、`cleanup_rules_list`、`cleanup_rules_add`、`cleanup_rules_remove`、`cleanup_rules_set_enabled`、`disk_usage`、`audit_tail`。

## GUI（MyGo 原生）

`internal/gui`：`mygo.NewWindow` + `ui.View`，四个页签：

1. 软件管理：已安装列表、搜索、Winget 可升级列表、安装/升级/卸载输入与执行。
2. 清理中心：类别勾选、扫描根/最小年龄、扫描、候选列表（默认勾选/大小/证据/不可选原因）、模式（回收站/永久）、执行结果。
3. 磁盘分析：根路径、Top 大目录/大文件。
4. 规则与审计：自定义规则列表/添加/删除/启停、审计尾部、服务状态。

所有操作调用同一 `internal/*` 服务，后台 goroutine 通过 `ui.Context.Post` 回主线程更新信号。
