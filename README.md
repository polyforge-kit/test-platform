# e2e-platform

polyforge 的本地端到端测试平台。它消费上游构建平台产出的应用产物，在本机启动应用、
驱动真实交互、执行断言并持久化报告，通过 MCP 让 agent 触发测试和读取结果。

工程链路中的位置：

```text
GitLab -> CI -> cd-platform/build-service -> e2e-platform -> release
```

本质是一个本地测试微内核：平台核负责任务、产物输入、调度、状态、报告和 MCP 这些所有
测试目标共用的机制；Test_Plugin 负责某个目标怎么启动、怎么操作、怎么断言这一变化点。
平台核对具体测试目标零知识，这条边界由 Property 1 机器守护。

## MVP 范围与验证边界

- 唯一真实实现的测试目标是 `macos-electron`：把打包后的 Electron `.app` 真实启动，
  默认隐藏渲染，完成 `启动 -> 首窗口挂载 -> 点击主标题 -> 断言标题和文本` 的最小 e2e。
- `ios`、`android`、`web` 只在 `configs/examples/*.json.example` 保留扩展形状，
  **不注册、不建空壳 plugin**，用它们触发测试会返回 `invalid_target`。
- 产物接缝是「本地产物文件路径 + SHA-256」。cd-platform 自动获取产物、远程下载、
  对象存储**后置**，不改 Test_Plugin 的通用输入形状。
- 已验证：`macos-electron` 本地真实 Electron e2e（fixture 为 build-service 的
  `PolyforgeElectronSample.app`）。
- 未验证/未实现：iOS / Android / Web、Docker、多并发、cd-platform 自动联动、
  远程不可信产物、鉴权、发布。

### 一期支持矩阵

| 能力 | 状态 | 验证边界 |
|---|---|---|
| `macos-electron` | 支持 | build-service 的 `PolyforgeElectronSample.app` 单 app zip |
| 自定义 Electron 应用 | 待接入 | 当前 runner 的窗口标题、主标题和操作断言为样例固定值 |
| iOS / Android / Web | 未实现 | 只有配置形状示例，没有可执行 plugin |
| cd-platform 自动取产物 | 未实现 | MVP 只接收本机绝对路径 + SHA-256 |
| Docker / 多节点 / 多并发 | 未实现 | 当前为单机单并发 job |

`hidden` 默认为 `true`（macOS），测试不会主动聚焦窗口或把 Dock 带到前台：runner
向应用传 `E2E_HIDDEN=1`，隐藏 Dock 和所有 `BrowserWindow`，用 DOM click 驱动页面，
再用 `webContents.capturePage()` 截图。应用若自行强制 `show()`，外部无法完全阻止；
被测应用需要配合 `E2E_HIDDEN=1` 或在 E2E 模式下不主动显示窗口。需要观察真实窗口时，
可在 `configs/macos-electron.json` 的 plugin settings 中显式设置 `"hidden": false`，
此时保留可见窗口检查和真实点击。

## 依赖

| 依赖 | 版本 | 说明 |
|---|---|---|
| Go | 1.27.3 | 平台实现 |
| `github.com/modelcontextprotocol/go-sdk` | v1.8.0 | MCP server / client |
| `pgregory.net/rapid` | v1.3.0 | PBT |
| Node.js | `>=20`（验收机 v24.19.0） | Playwright runner |
| `playwright-core` | 1.64.1（精确 pin，Apache-2.0） | Electron 启动与页面驱动 |
| `ditto`、`plutil` | macOS 自带 | 解包与读取 `Info.plist` |

`playwright-core` 固定在 `internal/plugins/macoselectron/runner/`，提交 `package-lock.json`，
不提交 `node_modules`，不下载浏览器，不使用版本区间。安装：

```bash
cd internal/plugins/macoselectron/runner
npm ci --no-audit --no-fund
```

服务启动时检查 `node`、`ditto`、`plutil`、runner 和 `playwright-core`，缺失返回
`prerequisite_missing`。启动**不**自动执行 `npm ci`，避免隐式联网和安装未审批依赖。

## 运行

从子项目根目录启动：

```bash
go run ./cmd/e2e-platform
```

MCP 默认监听 `http://127.0.0.1:8920/mcp`，只绑定 loopback，无鉴权、无 TLS。

运行配置（环境变量）：

| 变量 | 默认值 | 用途 |
|---|---|---|
| `E2E_PLATFORM_ADDR` | `127.0.0.1:8920` | MCP 监听地址，必须是 loopback |
| `E2E_PLATFORM_DATA_DIR` | `.e2e-platform-data` | job、报告和 artifact 数据目录 |
| `E2E_PLATFORM_CONFIG_DIR` | `configs` | active target 目录 |
| `E2E_PLATFORM_RUNNER_DIR` | （装配点默认 `internal/plugins/macoselectron/runner`） | Playwright runner 目录 |

路径默认值只在本地开发布局成立。`E2E_PLATFORM_RUNNER_DIR` 的默认值归装配点
`cmd/e2e-platform/main.go` 所有——平台核对具体 runner 路径零知识。

## MCP 接口

恰好三个 tool。用任意 MCP streamable HTTP client 连接 `/mcp`。

### test.start（非幂等）

输入：

```json
{
  "target_id": "macos-electron",
  "artifact_path": "/absolute/path/PolyforgeElectronSample-macos.zip",
  "artifact_sha256": "9b18...c38b"
}
```

返回新 job 的 `job_id`、`state`、`created_at`。`artifact_path` 指向一个包含恰好一个
`.app` bundle 的 zip；`artifact_sha256` 是该 zip 的 64 位十六进制 SHA-256。
有 job 运行中时返回 `test_busy`，不排队。

### test.status（只读、幂等）

输入 `{"job_id":"job-..."}`，返回 state、stage、时间戳、脱敏错误和报告摘要
（报告未生成时 `report_summary` 为 null）。

### test.report（只读、幂等）

输入 `{"job_id":"job-..."}`，返回结构化报告和报告文件绝对路径。报告未生成时返回
`report_not_ready`。

### 稳定错误码

`invalid_argument`、`invalid_target`、`test_busy`、`job_not_found`、
`artifact_unavailable`、`artifact_checksum_mismatch`、`test_failed`、
`prerequisite_missing`、`report_not_ready`、`internal`。错误形状为 `code: message`，
消息脱敏，不含堆栈、token 或完整环境。

## 数据布局

```text
$E2E_PLATFORM_DATA_DIR/jobs/<job-id>/
  job.json          # job 生命周期记录
  report.json       # 结构化报告（终态写入）
  test.log          # Node runner 的 stdout/stderr
  screenshot.png    # hidden: capturePage；visible: Playwright 全页截图
  input/artifact.bin # staged 后的产物副本（plugin 只能看到它）
  runner/
    request.json    # Go -> Node 的结构化请求
    result.json     # Node -> Go 的结构化结果
```

两个 store 都用 temp + rename 原子替换。服务启动时把遗留 `running` job 改为
`interrupted`。一个数据目录假设只有一个服务进程，不加跨进程文件锁。

## 测试与验收

```bash
# 全部单测 + Property 1 + PBT
go test ./...

# 单独跑 Property 1（平台核零知识门禁）
go test ./internal/architecture -run TestProperty1 -count=1

# 单独跑真实 Electron 本地 e2e（需要 macOS + Node + playwright-core）
go test ./integration -run TestMCPMacOSElectronE2E -count=1 -v

# 单独跑 visible 模式回归
go test ./integration -run TestMCPMacOSElectronVisibleModeE2E -count=1 -v
```

真实 e2e 不通过就不能声明平台闭环成立。
