# Design Document: e2e-platform

## Revision Status

- v1.0, 2026-11-01: total architecture approved the Playwright selection, local
  artifact seam, and exact npm dependency. Implementation and verification are
  complete for the MVP support boundary described below.
- v1.1, 2026-11-03: default the macOS Electron runner to hidden rendering so
  automation does not steal focus; retain explicit visible mode for regression.
- v1.2, 2026-11-08: add read-only `test.list` discovery and default screenshot
  capture off; retain screenshot capture only as an explicit diagnostic option.
- v1.3, 2026-11-23: add durable `test.start` request idempotency and bounded,
  redacted `test.log` reads as the Portal/Gateway MCP seam.

## Overview

`e2e-platform` 的本质是一个本地测试微内核：平台核负责“任务、产物输入、调度、
状态、报告、MCP”这些所有测试目标共用的机制，Test_Plugin 负责“某个目标怎么启动、
怎么操作、怎么断言”这一变化点。

MVP 只打通一条链路：

```text
MCP test.start
  -> 校验本地产物路径 + SHA-256
  -> 把 build-service 的 .app zip 复制进 job workspace
  -> 调用 macos-electron Test_Plugin
  -> 解包并定位唯一的 .app
  -> Node + playwright-core 以默认 hidden 模式启动 Electron 可执行文件
  -> 首窗口挂载 -> DOM 点击主标题 -> 断言标题和文本
  -> 保存结构化 report.json（默认不截图）
  -> MCP test.status / test.log / test.report 查询
```

测试对象是已打包应用，不是 Electron 源码工程。这样测的是上游真正交付的 bundle，
也能让 `artifact path + SHA-256` 成为 cd-platform 与 test-platform 的稳定接缝。

```mermaid
graph LR
    A[Codex / Claude Code / mako / CI] -->|MCP test.*| M[MCP_Facade]
    B[cd-platform build artifact] -->|local path + SHA-256| S
    M --> S[Platform_Core]
    S --> J[Job_Store]
    S --> R[Report_Store]
    S --> W[Artifact staging]
    S --> P[Plugin_Registry]
    P --> E[macos-electron Test_Plugin]
    E --> Z[ditto extract]
    E --> N[Node child process]
    N --> PW[playwright-core]
    PW --> APP[packaged Electron .app]
```

### MVP Scope

本次核心只有四件事：

1. 一个安全的本地 job 生命周期。
2. 一个可插拔 Test_Plugin 契约。
3. 一个真实运行的 `macos-electron` plugin。
4. 恰好五个 MCP tool 和一份可读报告。

MVP 不做任意 Electron、Qt、Flutter、iOS、Android、Web plugin，不做 Docker、多并发、
队列、分布式执行、远程产物下载、签名、公证、发布、鉴权和前端。Gateway 只通过五个
MCP tool 编排既有 fixture，不扩张 Test_Plugin 支持面。

## Architecture

### 分层与 owner

| 层 | owner | 职责 | 明确不做 |
|---|---|---|---|
| MCP_Facade | e2e-platform | 解析 MCP 入参、调用平台核、映射结构化输出和稳定错误 | 测试目标、Playwright、应用启动 |
| Platform_Core | e2e-platform | target 配置、单并发 job、产物 staging、plugin 调度、状态机、报告编排 | 具体测试框架和目标平台 |
| Test_Plugin | 每个测试目标实现 | 解释 settings、准备目标应用、调用测试框架、返回断言 | Job 持久化、MCP、上游产物获取协议 |
| Job_Store | e2e-platform | 原子持久化 job、启动恢复 | 执行测试 |
| Report_Store | e2e-platform | 原子持久化报告 | 生成断言 |
| Artifact staging | e2e-platform | 校验来源摘要、复制到 job workspace、再次校验 | 解包 `.app` |
| Node runner | `macos-electron` plugin | 装配 Playwright Electron、执行最小交互和断言 | 通用 job、MCP、报告生命周期 |

依赖方向固定为：

```text
cmd/e2e-platform
  -> mcpfacade
  -> platform
  -> testtarget (interface)
  <- plugins/macoselectron
       -> runner (Node + playwright-core)
```

`testtarget` 只定义插件接口和通用数据。具体 plugin 依赖 `testtarget`，平台核不
import 任何 `internal/plugins/*`。`cmd/e2e-platform/main.go` 是唯一同时认识平台核和
具体 plugin 的装配点。

### 测试目标状态

| target_id | 含义 | 框架 | MVP 状态 |
|---|---|---|---|
| `macos-electron` | macOS 打包 Electron 桌面应用 | Playwright Electron | 唯一真实实现 |
| `ios` | iOS 应用 | Appium / XCUITest | 仅配置示例，不注册、不建空壳 |
| `android` | Android 应用 | Appium / Espresso | 仅配置示例，不注册、不建空壳 |
| `web` | Web 站点或静态资源 | Playwright | 仅配置示例，不注册、不建空壳 |

“占位”只表示文档中保留目标形状和扩展边界。没有可执行实现时不出现看似可用但永远
失败的 Go plugin。

### 目录结构

```text
test-platform/e2e-platform/
  cmd/e2e-platform/main.go          # 唯一具体 plugin 装配点
  configs/
    macos-electron.json             # 唯一 active target
    examples/
      ios.json.example
      android.json.example
      web.json.example
  internal/
    app/                            # 启动装配、配置加载、依赖连接
    platform/                       # job 状态机与通用编排
    testtarget/                     # plugin 接口、target 配置、registry、通用类型
    artifactinput/                  # 本地产物校验和 job workspace staging
    jobstore/                       # job.json 原子持久化
    reportstore/                    # report.json 原子持久化
    mcpfacade/                      # 五个 MCP tool
    plugins/macoselectron/
      plugin.go                     # .app zip 校验、解包、Node 子进程
      runner/
        package.json
        package-lock.json
        runner.mjs
    architecture/                   # Property 1 与源码结构门禁
  integration/                      # 真实 Electron e2e 验收
  go.mod
  go.sum
  README.md
```

Go module 固定为
`github.com/xt-line/polyforge-kit/test-platform/e2e-platform`。目录按领域拆分，
`platform` 不包含 zip、Electron、Playwright 或 macOS 细节。

## Components and Interfaces

### Test_Plugin 契约

```go
package testtarget

type Plugin interface {
    ID() string
    Validate(settings json.RawMessage) error
    Run(ctx context.Context, req Request) (Result, error)
}

type Artifact struct {
    Path      string
    SizeBytes int64
    SHA256    string
}

type Request struct {
    JobID     string
    TargetID  string
    Workspace string
    Artifact  Artifact
    Settings  json.RawMessage
    Log       io.Writer
    Env       []string
}

type AssertionResult struct {
    Name       string `json:"name"`
    Status     string `json:"status"`
    DurationMS int64  `json:"duration_ms"`
    Message    string `json:"message,omitempty"`
}

type Result struct {
    Assertions     []AssertionResult
    ScreenshotPath string
}
```

契约只描述所有测试目标共用的输入和输出。`Artifact` 是平台核已 staged 的通用文件，
不是构建平台实体。具体 plugin 自己解释 zip 形状、应用 bundle 和测试框架。

断言失败是正常测试结果：plugin 返回包含失败 assertion 的 `Result` 和 `nil` error；
启动、解包、框架崩溃等基础设施错误才返回 error。若 error 与部分结果同时存在，平台核
保留已有断言并把 job 置为失败。

### Target 配置

```go
type Target struct {
    ID       string          `json:"id"`
    Plugin   string          `json:"plugin"`
    Settings json.RawMessage `json:"settings"`
}
```

active 配置：

```json
{
  "id": "macos-electron",
  "plugin": "macos-electron",
  "settings": {
    "test_timeout_seconds": 120,
    "capture_screenshot": false
  }
}
```

配置加载只校验通用字段。`settings` 是不透明数据，由 `Plugin.Validate` 严格解析；
`macos-electron` 接受正整数超时（默认 120 秒，上限 600 秒）、可选 boolean `hidden`
和默认 false 的 `capture_screenshot`。Go plugin 在 `hidden` 缺省时省略 runner request
字段，由 Node runner 按宿主平台取默认值：macOS 为 `true`，其他平台为 `false`。
`capture_screenshot:false` 时 runner request 不含截图路径且不调用截图 API；两个开关都
只用于本地配置，不暴露到 MCP 入参。

`configs/examples/*.json.example` 只记录未来的 target/plugin/settings 形状，不进入
active target catalog，不创建对应 Go package。

### Plugin Registry

```go
type Registry struct {
    plugins map[string]Plugin
}

func (r *Registry) Register(plugin Plugin) error
func (r *Registry) Resolve(id string) (Plugin, error)

type Resolver interface {
    Resolve(id string) (Plugin, error)
}
```

注册规则：

- plugin ID 非空且唯一。
- 相同 ID 重复注册返回错误且不覆盖原实现。
- target 的 plugin 必须可解析。
- 启动时调用对应 plugin 的 `Validate`，失败 target 不进入可触发集合。
- MVP 的 `main.go` 只注册 `macos-electron`。

### Artifact staging

`test.start` 在创建 job 前同步完成最小输入检查：

1. 解析路径为绝对路径。
2. 使用 `Lstat` 拒绝符号链接和非普通文件。
3. 以流式读取计算 SHA-256 和字节数。
4. 与请求中的 `artifact_sha256` 比较，不匹配则不创建可执行 job。

输入通过后创建 job，后台执行中的 `preparing` 阶段把源文件复制到：

```text
$E2E_PLATFORM_DATA_DIR/jobs/<job-id>/input/artifact.zip
```

复制使用同目录临时文件和 rename，目标文件只在完整写入并 flush 后出现。复制完成后
再次计算 staged 文件摘要，并写入 job 记录。plugin 只能看到 staged artifact，不能
访问未校验的原始路径。

MVP 只支持一个包含 `.app` 的 zip。直接传裸 `.app` 目录不在 MVP contract 中，避免
目录摘要语义分叉；若后续确有需要，由 artifact contract 增加明确的
`kind + tree_digest`，不改 Test_Plugin 的通用输入形状。

### Platform_Core 编排

```go
type Service struct {
    targets      *TargetCatalog
    jobs         JobRepository
    reports      ReportRepository
    artifacts    ArtifactStager
    plugins      Resolver
    activeMu     sync.Mutex
    activeJobID  string
}
```

`Start` 顺序：

1. 规范化 target、artifact 绝对路径和小写 SHA-256，计算稳定输入摘要；若提供
   `request_id`，先从 Job_Store 恢复查询，同键同摘要直接返回原 job，同键不同摘要返回
   `idempotency_conflict`。
2. 解析 target，校验源 artifact 文件和 SHA-256；失败时返回稳定错误，不创建 job。
3. 生成 job ID，在 `activeMu` 下再次查询 request_id，原子判断 busy，并由 Job_Store 在
   自身互斥区内再次保证 request_id 唯一。
4. 持久化 `running/preparing` job 及 request_id/input_digest，设置 active job，然后立即
   返回 job ID。持久化发生在后台执行之前，响应丢失后的 Gateway 重试不会重复启动。
5. 后台复制 artifact 到 job workspace，再次校验；此阶段失败时把已创建的 job
   置为 `failed`。
6. 更新为 `running/running_test`，调用 plugin。
7. 更新为 `running/recording_report`，写 `report.json`。
8. 全部断言通过则写 `succeeded/finished`；断言失败或执行错误则写
   `failed/finished`；任何退出路径都释放 active job。

忙时 `Start` 返回 `test_busy` 和 `active_job_id`，不创建新 job。MVP 没有等待队列、
cancel、scheduler 或自动 retry；失败和中断不会触发下游。

### Job 状态机

```mermaid
stateDiagram-v2
    [*] --> running: test.start
    running --> succeeded: all assertions passed
    running --> failed: assertion or execution error
    running --> interrupted: process restart
    succeeded --> [*]
    failed --> [*]
    interrupted --> [*]
```

运行 stage：

```text
preparing -> running_test -> recording_report -> finished
```

终态不可变化。失败时保留最后一次 stage，便于判断失败发生在产物准备、测试执行还是
报告保存。job 记录形状：

```json
{
  "version": 1,
  "job_id": "job-...",
  "request_id": "<pipeline_run_id>:test",
  "input_digest": "...",
  "target_id": "macos-electron",
  "plugin_id": "macos-electron",
  "artifact": {
    "source_path": "/absolute/path/sample.zip",
    "staged_path": "/absolute/data/jobs/job-.../input/artifact.zip",
    "size_bytes": 123456,
    "sha256": "..."
  },
  "state": "succeeded",
  "stage": "finished",
  "created_at": "2026-10-31T12:00:00Z",
  "started_at": "2026-10-31T12:00:00Z",
  "finished_at": "2026-10-31T12:03:20Z",
  "error": null
}
```

### Job_Store 与 Report_Store

数据布局：

```text
$E2E_PLATFORM_DATA_DIR/
  jobs/
    <job-id>/
      job.json
      report.json
      test.log
      screenshot.png                # 仅 capture_screenshot: true 时可选
      input/
        artifact.zip
      extracted/
      runner/
        request.json
        result.json
```

两个 store 都使用 `*.tmp` 写入、flush/close 后 rename。服务启动时扫描 job，把
`running` 改为 `interrupted`，写结束时间、错误码 `interrupted` 和原因。MVP 假设
一个数据目录只有一个服务进程，不增加文件锁。

### Report

```json
{
  "version": 1,
  "job_id": "job-...",
  "target_id": "macos-electron",
  "plugin_id": "macos-electron",
  "state": "succeeded",
  "artifact": {
    "sha256": "...",
    "size_bytes": 123456
  },
  "started_at": "2026-10-31T12:00:00Z",
  "finished_at": "2026-10-31T12:03:20Z",
  "duration_ms": 200000,
  "summary": {
    "passed": 3,
    "failed": 0,
    "errors": 0
  },
  "assertions": [
    {
      "name": "window_mounted",
      "status": "passed",
      "duration_ms": 420
    },
    {
      "name": "heading_clicked",
      "status": "passed",
      "duration_ms": 96
    },
    {
      "name": "title_and_text",
      "status": "passed",
      "duration_ms": 18
    }
  ],
  "screenshot_path": "",
  "error": null
}
```

报告由平台核组装，不让 plugin 决定 job 生命周期。输入阶段失败时仍生成最小失败报告，
断言列表为空且 error 解释未执行原因。

## macOS Electron Test_Plugin

### 为什么选择 Node 子进程 + Playwright Core

Go 不直接绑 Playwright，也不自造测试框架。Playwright 的 Electron 控制、CDP 和页面
交互能力由上游 Node 包提供；Go plugin 只做进程生命周期和 JSON 接缝。

选择 `playwright-core@1.64.1`：

- Apache-2.0。
- Node `>=20`；本机为 Node `v24.19.0`。
- 没有额外 npm dependencies。
- 不触发浏览器下载；MVP 只驱动上游 `.app` 自带的 Electron。

不使用 `playwright`，因为它额外承担浏览器下载管理；不使用 `@playwright/test`，
因为 MVP 只有一条测试，不需要独立 runner、配置文件或测试发现机制。

该选择、版本和 `npm ci` 安装动作必须在总架构批准后才能执行。

### 插件执行顺序

1. 检查 `node`、`ditto`、`plutil`、runner 目录和
   `node_modules/playwright-core/package.json`。
2. 读取 staged zip，只做结构预检：拒绝绝对路径、`..` 越界和逃逸符号链接。
3. 在 `extracted/` 内用 `ditto -x -k <zip> <dir>` 解包。
4. 确认恰好一个 `.app` bundle。
5. 读取 `Info.plist` 的 `CFBundleExecutable`，校验
   `Contents/MacOS/<executable>` 是 job workspace 内可执行普通文件。
6. 生成 runner request/result 路径；仅 `capture_screenshot:true` 时生成截图路径。
7. 用 argv 启动 Node：

```text
node <runner-dir>/runner.mjs <request-json> <result-json>
```

8. 等待 Node 在 plugin 超时内结束。
9. 读取结构化 result；把 assertion 和可选 screenshot 交回平台核。
10. 清理进程和临时解包目录；保留报告、staged artifact、`test.log` 和显式启用时的截图。

命令不经过 shell。请求和结果通过 job workspace 中固定命名的 JSON 文件交换，Go
不解析 Playwright 的人类日志来判定测试结果。

### Electron 启动与最小 e2e

runner request 增加可选 `hidden: boolean`。字段缺省时，Node runner 使用
`process.platform === "darwin"` 决定默认值；显式值必须是 boolean。Go plugin 默认
不写该字段，因此 macOS 验收走 hidden，其他宿主平台不会被 macOS 默认值误导。

hidden 模式使用：

```js
import { _electron as electron } from "playwright-core";

const app = await electron.launch({
  executablePath: packagedExecutable,
  env: { ...process.env, E2E_HIDDEN: "1" },
  timeout: launchTimeoutMs
});

await app.evaluate(({ app, BrowserWindow }) => {
  app.dock?.hide();
  const hideWindow = (window) => {
    window.setFocusable(false);
    window.hide();
  };
  BrowserWindow.getAllWindows().forEach(hideWindow);
  app.on("browser-window-created", (_event, window) => hideWindow(window));
});

const page = await app.firstWindow({ timeout: windowTimeoutMs });
await page.waitForLoadState("domcontentloaded");
const heading = page.locator("h1");
await heading.waitFor({ state: "attached", timeout: windowTimeoutMs });
await heading.evaluate((node) => node.click());

const title = await page.title();
const text = await heading.textContent();
await app.close();
```

`executablePath` 直接指向
`.app/Contents/MacOS/<CFBundleExecutable>`。不通过 `open -a`，避免 LaunchServices
吞掉 Playwright 启动参数。Playwright 负责启动 packaged Electron、取得首窗口和注入
页面控制。

hidden 模式的窗口断言检查所有 `BrowserWindow` 的 `isVisible()`、`isFocused()` 和
`isFocusable()` 均为 false，并检查 `E2E_HIDDEN=1` 已传到 Electron 主进程。默认
`capture_screenshot:false`，不调用任何截图 API；显式开启时 hidden 模式才使用
`webContents.capturePage()`，visible 模式使用 `page.screenshot()`。hidden 路径禁止
主动调用 `focus()`、`show()` 或 `bringToFront()`。

最小断言按模式固定为：

1. hidden 为 `window_mounted`：首窗口和主标题已挂载，窗口不可见、不可聚焦。
   visible 为 `window_visible`：首窗口出现且主标题可见。
2. `heading_clicked`：hidden 用 DOM click 避免焦点行为；visible 保留真实点击。
3. `title_and_text`：窗口标题为 `Polyforge Electron Sample`，主标题文本为
   `Polyforge build-service`。

这些断言与 build-service 当前样例产物一致。e2e 验证的是启动、窗口、页面交互和断言
链路，不把样例业务复杂度伪装成产品覆盖。

hidden 的硬限制：如果被测应用自己强制调用 `show()` 或把窗口重新设为 focusable，
外部 runner 无法可靠阻止。应用必须配合 `E2E_HIDDEN=1` 或 E2E 模式下不主动显示。
runner 的职责是在 Playwright 能控制的 Electron 主进程侧隐藏 Dock 和所有窗口，并在
断言时拒绝任何可见、聚焦或 focusable 的窗口。

### 超时、日志和环境

- 应用启动、首窗口、页面操作和 Node 总执行都有独立超时。
- Node 总超时由 `test_timeout_seconds` 控制，默认 120 秒，平台在超时后终止子进程。
- Node stdout/stderr 写入 job 的 `test.log`。
- 传给 Node 的环境使用最小 allowlist，只保留执行 Electron 所需的
  `PATH`、`HOME`、`TMPDIR`、`TMP`、`TEMP`、`LANG`、`LC_ALL` 等非凭据变量。
- 名称匹配 `TOKEN`、`SECRET`、`PASSWORD`、`CREDENTIAL`、`PRIVATE_KEY` 和签名相关
  的变量不进入 Node 或应用环境。
- runner 始终尽力关闭 app；仅显式开启截图时在失败后尝试保留截图，关闭失败会追加为
  执行错误。

## MCP Contract

默认 endpoint：`http://127.0.0.1:8920/mcp`。

### test.start

```json
{
  "request_id": "<pipeline_run_id>:test",
  "target_id": "macos-electron",
  "artifact_path": "/absolute/path/PolyforgeElectronSample-macos.zip",
  "artifact_sha256": "..."
}
```

返回：

```json
{
  "job_id": "job-...",
  "request_id": "<pipeline_run_id>:test",
  "state": "running",
  "created_at": "2026-10-31T12:00:00Z",
  "reused": false
}
```

`request_id` 可省略；合法格式为 1..128 个字符，首字符是字母或数字，其余允许
`[A-Za-z0-9._:-]`。同键同规范化输入返回原 job 并设置 `reused:true`，同键不同输入返回
`idempotency_conflict`。Gateway 使用 `<pipeline_run_id>:test`。由于省略 request_id 时
仍创建新 job，tool 继续标记为非只读、非幂等。

### test.list

输入可选 `states`、`target_id`、`limit`，无需预知 `job_id`。返回按
`updated_at DESC`、`created_at DESC`、`job_id DESC` 排序的 `items`、精确表示健康
匹配项被截断的 `has_more`，以及不遮蔽健康结果的损坏记录 `issues`。item 包含状态、
阶段、错误、报告摘要、生命周期时间、artifact SHA-256 和实际存在的非截图证据引用。
标记为只读、幂等。

### test.status

```json
{
  "job_id": "job-..."
}
```

返回：

```json
{
  "job_id": "job-...",
  "target_id": "macos-electron",
  "state": "running",
  "stage": "running_test",
  "created_at": "2026-10-31T12:00:00Z",
  "started_at": "2026-10-31T12:00:00Z",
  "finished_at": null,
  "error": null,
  "report_summary": {
    "passed": 1,
    "failed": 0,
    "errors": 0
  }
}
```

`report_summary` 在报告尚未生成时为 null。标记为只读、幂等。

### test.log

```json
{
  "job_id": "job-...",
  "after": 0,
  "limit_bytes": 65536
}
```

返回：

```json
{
  "text": "redacted log text",
  "next_after": 1024,
  "eof": false,
  "truncated": true
}
```

`after` 是原始日志字节偏移，默认 0；`limit_bytes` 默认 65536，上限 262144。路径只由
`JobRepository.LogPath(job_id)` 解析，MCP 输入没有 path。返回文本会遮蔽凭据赋值和跨块
残行，并把无效 UTF-8 规范化；cursor 始终按原始字节推进。日志仅供诊断，不参与 state、
stage、summary 或 assertion 判定。标记为只读、幂等。

### test.report

```json
{
  "job_id": "job-..."
}
```

返回：

```json
{
  "report_path": "/absolute/data/jobs/job-.../report.json",
  "report": {
    "version": 1,
    "job_id": "job-...",
    "state": "succeeded",
    "summary": {
      "passed": 3,
      "failed": 0,
      "errors": 0
    },
    "assertions": []
  }
}
```

报告未生成时返回 `report_not_ready`。标记为只读、幂等。

### 错误契约

MCP_Facade 只做参数校验和错误映射，不判断 target 或测试框架语义。稳定错误类别：

`test.start` 和 `test.log` 公开包含 pattern/minimum/maximum 的严格 JSON Schema，但使用
官方 SDK 的低层 handler 自行解码。这样 schema 仍可指导客户端，同时显式空 request_id、
负 after 等违规不会在业务代码前被 SDK 改写为泛化校验文本，而是稳定映射为下表错误。

| code | 含义 |
|---|---|
| `invalid_argument` | MCP 参数缺失或格式非法 |
| `invalid_target` | target 未配置或 plugin 不可解析 |
| `idempotency_conflict` | request_id 已绑定不同的规范化输入 |
| `test_busy` | 已有 running job |
| `job_not_found` | job ID 不存在 |
| `artifact_unavailable` | 源产物不存在、不是普通文件或不可读取 |
| `artifact_checksum_mismatch` | 源或 staged artifact 的 SHA-256 不一致 |
| `test_failed` | 断言失败或 plugin 执行失败后的终态查询 |
| `prerequisite_missing` | node、ditto、plutil 或 Playwright runner 不可用 |
| `report_not_ready` | 报告尚未生成 |
| `log_not_ready` | job 存在但日志尚未创建 |
| `invalid_log_offset` | after 为负数或超过当前日志大小 |
| `internal` | 未归类内部错误，对外消息脱敏 |

错误结果使用稳定 `code: message` 文本形状，与 build-service 的门面模式一致。

## 启动装配

```text
main
  -> load config
  -> create Registry
  -> register macos-electron plugin
  -> load active targets and call Plugin.Validate
  -> create Job_Store / Report_Store / Artifact_Stager
  -> interrupt stale running jobs
  -> create Platform_Core service
  -> mount MCP_Facade at 127.0.0.1:8920/mcp
```

运行配置：

| 环境变量 | 默认值 | 用途 |
|---|---|---|
| `E2E_PLATFORM_ADDR` | `127.0.0.1:8920` | MCP 监听地址 |
| `E2E_PLATFORM_DATA_DIR` | `.e2e-platform-data` | job、报告和 artifact 数据目录 |
| `E2E_PLATFORM_CONFIG_DIR` | `configs` | active target 目录 |
| `E2E_PLATFORM_RUNNER_DIR` | `internal/plugins/macoselectron/runner` | Playwright runner 目录 |

路径默认值只在本地开发布局中成立；README 必须给出从子项目根目录启动的命令。MVP
不自动执行 `npm ci`，避免服务启动时隐式联网和安装未审批依赖。

## Property 1 与测试策略

### Property 1: 平台核零知识

`internal/architecture/core_boundary_test.go` 静态扫描平台核包：

```text
internal/app
internal/artifactinput
internal/jobstore
internal/mcpfacade
internal/platform
internal/reportstore
internal/testtarget
```

检查规则：

1. 不得 import `internal/plugins/*`。
2. 不得出现 `playwright`、`electron`、`appium`、`xcuitest`、`espresso`、
   `macos-electron`、`android`、`ios`、`web`、`ditto`、`plutil` 等目标或框架知识。
3. 全仓只有 `cmd/e2e-platform/main.go` 可以 import 具体 plugin。
4. 新增 plugin 不要求修改平台核包，Property 1 继续通过。

这是机器门禁，不是文档约定。

### 单元与 PBT

使用 `github.com/pgregory.net/rapid v1.3.0`：

- Property：任意合法 terminal job 无法再转为其他 state。
- Property：任意字节序列的 SHA-256 与 staged 后摘要一致；单字节变化不能保持相同摘要。
- Property：任意合法 Report 经 JSON 编解码后保真。
- 单测覆盖 target 加载、重复 plugin、忙冲突、未知 job、未知 target、checksum 不匹配、
  report 未就绪、重启 interrupted 和 zip 路径越界。

### 真实集成验收

`integration/` 使用 build-service 的
`fixtures/sample-electron-app/dist/mac-arm64/PolyforgeElectronSample.app` 生成或读取
`.app` zip，然后：

1. 默认 hidden 路径用真实 MCP client 调 `test.start`。
2. 轮询 `test.status` 到终态并调 `test.report`。
3. 校验 `window_mounted`、DOM click、标题和文本断言全部通过。
4. 校验三个窗口状态均为不可见、不可聚焦，且 `E2E_HIDDEN=1` 已传递。
5. 校验默认 `capture_screenshot:false`，runner request 无截图路径且报告截图路径为空。
6. visible 回归显式传 `hidden:false`，校验 `window_visible` 和真实点击仍通过。
7. 两条路径都校验报告 SHA-256、结构化断言和 job 时间字段。

验收命令：

```text
go test ./...
go test ./internal/architecture -run TestProperty1 -count=1
go test ./integration -run TestMCPMacOSElectronE2E -count=1 -v
go test ./integration -run TestMCPMacOSElectronVisibleModeE2E -count=1 -v
```

真实测试不通过就不能声明平台闭环成立。

## Dependencies

| 依赖 | 固定版本 | 状态 | 用途 |
|---|---|---|---|
| Go | `1.27.3` | 已定 | 平台实现 |
| `github.com/modelcontextprotocol/go-sdk` | `v1.8.0` | 已定 | MCP server/client |
| `github.com/pgregory.net/rapid` | `v1.3.0` | 已定 | PBT |
| Node.js | `>=20`，验收机 `v24.19.0` | 已安装 | Playwright runner |
| npm | 验收机 `11.17.0` | 已安装 | 安装锁定 npm 依赖 |
| `playwright-core` | `1.64.1` | 已批准并安装 | Electron 启动和页面驱动 |

`playwright-core@1.64.1` 是 Apache-2.0，要求 Node `>=20`，npm metadata 中没有额外
dependencies。安装方式是在
`internal/plugins/macoselectron/runner/` 执行：

```text
npm ci --no-audit --no-fund
```

提交 `package-lock.json`，不提交 `node_modules`。不下载 Playwright 浏览器，不安装
全局 Playwright，不使用版本区间。

## 与 cd-platform 的接缝

MVP 使用本地产物接缝：

```text
artifact_path: build-service 返回的 .app zip 绝对路径
artifact_sha256: build-service 返回的 SHA-256
target_id: macos-electron
```

E2E_Platform 不调用 build-service，也不 import 其内部包。调用方负责把 build job
的 artifact 元数据映射为 `test.start` 参数。这样 build-service 与 e2e-platform
可以独立演进。

Gateway 后端负责 Pipeline 编排，顺序调用
`build.start -> build.status -> build.artifact -> test.start`，并以
`<pipeline_run_id>:test` 作为 request_id。它只搬运稳定元数据，不把 build-service 类型
泄漏进 Test_Plugin，也不在 e2e-platform 内新增 scheduler、queue、cancel 或 retry。
Portal 的节点、loading 和结果只投影 `test.start/status/list/log/report` 的实际响应。

## Security Boundary

- 只监听 loopback。
- 子进程使用 argv，不经过 shell。
- 路径、解包目标和 bundle 都做 workspace containment。
- zip 先做成员路径预检，再交给 `ditto`，避免 `../` 或绝对路径逃逸。
- 远端不可信产物会执行代码，MVP 只接受本机可信路径；远程产物隔离后置。
- 不读取或传递签名、公证、CI 和发布凭据。
- 日志和报告只保存脱敏错误，不保存完整环境。

## 翻盘条件

- 多并发队列：出现可证明的并行测试需求，单并发成为真实瓶颈。
- Docker / 分布式测试机：宿主环境不可控、需要隔离不可信产物，或本机吞吐不足。
- cd-platform 自动联动：build-service artifact 元数据稳定，手工传路径成为真实操作
  瓶颈。
- iOS / Android / Web：对应平台有真实产物、运行环境和验收样例，再增加 plugin 与
  target，不提前建空壳。
