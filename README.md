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
- 未验证/未实现：任意 Electron 应用、Qt、Flutter、iOS / Android / Web、Docker、
  多并发、远程不可信产物、鉴权、发布。Gateway 的 Pipeline 编排通过本文的 MCP
  契约接入，不改变这里唯一真实的 `macos-electron` fixture 范围。

### 一期支持矩阵

| 能力 | 状态 | 验证边界 |
|---|---|---|
| `macos-electron` | 支持 | build-service 的 `PolyforgeElectronSample.app` 单 app zip |
| 任意 Electron / Qt / Flutter 应用 | 未实现 | 当前 runner 只验证既有 macOS Electron fixture 的固定断言 |
| iOS / Android / Web | 未实现 | 只有配置形状示例，没有可执行 plugin |
| cd-platform 自动取产物 | 未实现 | MVP 只接收本机绝对路径 + SHA-256 |
| Docker / 多节点 / 多并发 | 未实现 | 当前为单机单并发 job |

`hidden` 默认为 `true`（macOS），测试不会主动聚焦窗口或把 Dock 带到前台：runner
向应用传 `E2E_HIDDEN=1`，隐藏 Dock 和所有 `BrowserWindow`，用 DOM click 驱动页面，
并继续执行全部结构化断言。应用若自行强制 `show()`，外部无法完全阻止；被测应用需要
配合 `E2E_HIDDEN=1` 或在 E2E 模式下不主动显示窗口。需要观察真实窗口时，可在
`configs/macos-electron.json` 的 plugin settings 中显式设置 `"hidden": false`，此时
保留可见窗口检查和真实点击。

`capture_screenshot` 默认为 `false`，active config 也显式关闭：默认流程不调用
`capturePage()` / `page.screenshot()`，不创建或要求 `screenshot.png`，报告的
`screenshot_path` 为空。仅在本地诊断确有需要时可显式设为 `true`；hidden 模式使用
`webContents.capturePage()`，visible 模式使用 Playwright 全页截图。可选截图不属于默认
验收门禁，也不替代结构化断言。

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

当前实现恰好五个 tool。用任意 MCP streamable HTTP client 连接 `/mcp`。
Portal/Gateway 必须把节点、loading、状态、日志和结果直接投影这些 tool 的实际响应；
不得把日志文本当作状态事实源，也不得在前端补造成功、失败或断言结果。

### test.start（可选幂等键）

输入：

```json
{
  "request_id": "<pipeline_run_id>:test",
  "target_id": "macos-electron",
  "artifact_path": "/absolute/path/PolyforgeElectronSample-macos.zip",
  "artifact_sha256": "9b18...c38b"
}
```

返回 `job_id`、可选 `request_id`、`state`、`created_at` 和 `reused`。`artifact_path`
指向一个包含恰好一个 `.app` bundle 的 zip；`artifact_sha256` 是该 zip 的 64 位十六进制
SHA-256。

`request_id` 可省略，提供时必须是 1..128 个字符，首字符为字母或数字，其余字符只允许
字母、数字、`.`、`_`、`:`、`-`。平台持久化该键和规范化输入摘要：同键同输入返回已有
job 并设置 `reused:true`，包括已有 job 已失败、中断或完成的情况；同键不同输入返回
`idempotency_conflict`。Gateway 使用 `<pipeline_run_id>:test`，从而在 job 已持久化但
调用响应丢失或进程崩溃的窗口内重试时不会重复启动测试。省略 `request_id` 时每次调用
仍表示创建新 job，因此 tool annotation 保持 `idempotentHint:false`。

有其他 job 运行中时返回 `test_busy`，安全消息包含 `active_job_id=<job-id>`；平台不排队、
不重试、不取消，也不新增 scheduler。失败和中断 job 独立保留，不触发任何下游动作。

### test.status（只读、幂等）

输入 `{"job_id":"job-..."}`，返回 state、stage、时间戳、脱敏错误和报告摘要
（报告未生成时 `report_summary` 为 null）。

### test.report（只读、幂等）

输入 `{"job_id":"job-..."}`，返回结构化报告和报告文件绝对路径。报告未生成时返回
`report_not_ready`。

### test.log（只读、幂等）

输入：

```json
{
  "job_id": "job-...",
  "after": 0,
  "limit_bytes": 65536
}
```

`after` 是原始日志的非负字节偏移，默认 `0`；`limit_bytes` 默认 `65536`，合法范围
`1..262144`。返回脱敏后的 `text`、下一原始字节偏移 `next_after`、`eof` 和
`truncated`。路径只能由 Job_Store 的 `LogPath(job_id)` 解析，MCP schema 不接受 path。
未知 job、日志尚未创建和越界/负 offset 分别返回 `job_not_found`、`log_not_ready`、
`invalid_log_offset`。日志只用于诊断，不能替代 `test.status` 或 `test.report` 作为状态、
断言或结果事实源；跨分块的残行会被保守遮蔽，避免凭据值在游标边界泄露。

## Leader 全局状态查询

本增量只补「调用方不知道 `job_id` 时如何发现最近、运行中或失败测试」这一条只读
能力。它不改变 `test.start`、`test.status`、`test.log`、`test.report` 的事实源边界，
自身不触发测试、不获取构建产物，也不把当前样例扩张为任意应用通用测试平台。Gateway
可以编排 build/test，但只能投影本事实源 MCP 的实际响应。`tools/list` 暴露本节的
`test.list` 以及上面的四个 tool。

### `test.list`（只读、幂等）

一个 tool 覆盖三种查询，不再为 recent / running / failed 拆 tool：

```json
{
  "states": ["running", "failed"],
  "target_id": "macos-electron",
  "limit": 20
}
```

- `states` 可省略；省略时包含全部状态，即「最近测试」。提供时是
  `running`、`succeeded`、`failed`、`interrupted` 的非空、无重复数组；
  `{"states":["running"]}` 和 `{"states":["failed"]}` 分别查询运行中和失败测试。
- `target_id` 可省略；提供时按 job 记录中的稳定 ID 精确匹配，不要求该历史 target
  仍在当前配置中。空字符串无效。
- `limit` 可省略，默认 `20`，合法范围 `1..100`。MVP 不增加 cursor、分页、时间范围
  或全文搜索；出现超过 100 条结果的真实需求后再评估分页。
- 先过滤，再按 `updated_at` 降序、`created_at` 降序、`job_id` 降序排列，最后取
  `limit`，从而保证相同数据产生完全一致的结果。

返回：

```json
{
  "items": [
    {
      "job_id": "job-...",
      "target_id": "macos-electron",
      "artifact_sha256": "9b18...c38b",
      "state": "failed",
      "stage": "finished",
      "error": {
        "code": "test_failed",
        "message": "one or more assertions failed"
      },
      "report_summary": {
        "passed": 2,
        "failed": 1,
        "errors": 0
      },
      "created_at": "2026-11-08T08:20:00Z",
      "started_at": "2026-11-08T08:20:01Z",
      "finished_at": "2026-11-08T08:30:00Z",
      "updated_at": "2026-11-08T08:30:00Z",
      "evidence_refs": [
        {
          "kind": "job_record",
          "path": "/absolute/data/jobs/job-.../job.json"
        },
        {
          "kind": "report",
          "path": "/absolute/data/jobs/job-.../report.json"
        },
        {
          "kind": "test_log",
          "path": "/absolute/data/jobs/job-.../test.log"
        }
      ]
    }
  ],
  "has_more": false,
  "issues": []
}
```

字段语义归本仓：

- `state`、`stage`、`error` 原样来自 Test_Job；`artifact_sha256` 来自已校验的
  `job.artifact.sha256`，不返回 source/staged artifact 路径。
- `report_summary` 只来自已持久化且可解码的 `report.json`；报告尚未生成时为 `null`，
  不根据 state 或日志猜测。
- `created_at`、`started_at`、`finished_at` 原样来自 Test_Job；尚未开始或结束时对应字段
  为 `null`，不以当前时间补造。
- Test_Job 增加持久化的 `updated_at`：创建时等于 `created_at`，状态、阶段或终态内容
  实际变化并成功保存时更新；完全相同的幂等保存不改变它。兼容没有该字段的旧记录时，
  按 `finished_at -> started_at -> created_at` 取首个非空值，只在查询结果中补齐，不回写
  旧文件。
- `has_more` 只表示通过 `states` / `target_id` 筛选的健康 job 数量大于 `limit`；损坏
  job 及 `issues` 不参与计算。它不表示存在未返回的 issue，也不充当分页 cursor。
- `evidence_refs` 只引用实际存在的本地结构化/文本证据，固定按
  `job_record`、`report`、`test_log` 排序；除 `job_record` 外的文件不存在时省略。
  本查询不返回、不生成、不校验截图或录屏。

### 损坏记录与错误语义

实现优先复用并扩展 `jobstore.List` 的单次目录扫描：返回所有可解码 job，同时收集单条
记录问题；不得因一条损坏记录静默消失，也不得遮蔽其他健康 job。合法 job 目录中的
`job.json` 缺失、JSON 损坏、记录 ID 与目录 ID 不一致时，在 `issues` 中返回
`corrupt_job_record`、安全消息和该 `job_record` 证据路径；损坏记录不进入 `items`。
job 合法但 `report.json` 损坏时，job 仍进入 `items`，`report_summary` 为 `null`，并在
`issues` 中返回 `corrupt_report_record` 和报告路径。`issues` 按 `job_id`、`code`、路径
升序，保证确定性。`limit` 只限制 `items`；无法判断 state/target 的 job 记录问题始终
返回，报告问题只检查并返回最终入选的 `items`。两个 `corrupt_*` 是列表内的问题码，
不是新的 MCP 失败错误码。

仅数据根目录不可读、目录扫描失败等无法形成可信列表的整体故障返回稳定 `internal`；
调用方不会同时收到看似完整的部分结果。名称不符合 `job-...` 的目录和普通文件延续
现有 `jobstore.List` 语义，不视为 job，也不进入 `issues`。

### 验证

- Job_Store 单测覆盖 `updated_at` 兼容回退、确定性排序所需输入、损坏/缺失/ID 不匹配
  的 `job.json`，并证明一条坏记录不遮蔽健康记录。
- Platform_Core 单测覆盖无筛选最近查询、running/failed 筛选、历史 target 精确筛选、
  默认/边界/非法 limit、`has_more` 真/假、三级排序 tie-break、三个生命周期时间字段、
  报告缺失与损坏。
- MCP 契约测试用真实 MCP client 验证五个 tool 的 schema 与 annotation，包括
  `test.start.request_id` 和不暴露 path 的 `test.log`；并验证结构化字段、排序、limit、
  `has_more` 和稳定错误。
- 最小检查命令为
  `go test ./internal/jobstore ./internal/platform ./internal/mcpfacade -count=1`；另用临时
  job/report JSON 校验命令输出与结构化状态，不解析人类日志作为状态事实源。
- 本增量不运行 `integration/` 下会截图的旧 Electron E2E，不以截图、录屏、浏览器或
  UI 取证作为验收依据。

### 稳定错误码

`invalid_argument`、`invalid_target`、`idempotency_conflict`、`test_busy`、`job_not_found`、
`artifact_unavailable`、`artifact_checksum_mismatch`、`test_failed`、
`prerequisite_missing`、`report_not_ready`、`log_not_ready`、`invalid_log_offset`、
`internal`。恢复记录使用的 `interrupted` 也会出现在持久化 job 错误中。MCP 错误形状为
`code: message`，消息脱敏，不含堆栈、token 或完整环境。

## 数据布局

```text
$E2E_PLATFORM_DATA_DIR/jobs/<job-id>/
  job.json          # job 生命周期记录
  report.json       # 结构化报告（终态写入）
  test.log          # Node runner 的 stdout/stderr
  screenshot.png    # 仅 capture_screenshot: true 时可选生成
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
