# Requirements Document

## Introduction

`e2e-platform` 是 polyforge 的端到端测试平台。它接收上游构建平台产出的应用产物，在本机按测试目标启动应用、驱动真实交互、执行断言并持久化报告，通过 MCP 让 agent 触发测试和读取结果。

它不实现构建、CI 或发布。工程链路是：

```text
GitLab -> CI -> cd-platform/build-service -> e2e-platform -> release
```

MVP 只建立一个完整闭环：消费 build-service 已产出的 Electron `.app` zip，调用
`macos-electron` Test_Plugin，用 Playwright 启动打包后的 Electron 应用，完成
“启动 -> 首窗口出现 -> 点击页面元素 -> 断言”的最小 e2e，并生成结构化报告。

平台核负责任务、产物输入、调度、状态、报告和 MCP；Test_Plugin 负责某个测试目标
如何启动应用、使用哪个测试框架以及如何断言。平台核对具体目标零知识。MVP 只注册
`macos-electron`；`ios`、`android`、`web` 只保留不可加载的配置示例，不实现空壳
plugin。

## Glossary

- **E2E_Platform**：本子项目整体，负责本地端到端测试闭环。
- **Platform_Core**：平台核，负责 target 配置、产物输入与校验、单并发 job、plugin
  调度、状态持久化、报告保存和 MCP 编排。
- **Test_Target**：一份测试目标配置，声明目标 ID、plugin ID 和 plugin 设置。
- **Test_Plugin**：具体测试目标的执行能力。它解释自己的 settings，启动目标应用，
  调用其测试框架并返回结构化断言结果。
- **Test_Job**：一次 `test.start` 请求及其持久化状态。
- **Artifact_Input**：上游产物的本地文件路径和期望 SHA-256。MVP 中它是包含一个
  `.app` bundle 的 zip。
- **Job_Store**：以本地 JSON 原子持久化 Test_Job 的存储层。
- **Report_Store**：以本地 JSON 原子持久化测试报告的存储层。
- **MCP_Facade**：把平台核暴露为 MCP tool 的薄壳。
- **Terminal_State**：`succeeded`、`failed`、`interrupted` 三种不再变化的 job
  状态。
- **Property 1**：平台核不依赖任何具体 Test_Plugin、测试框架或目标平台知识的自动
  结构检查。

## Requirements

### Requirement 1: 完成 macOS Electron 最小 e2e 闭环

**User Story:** 作为使用 polyforge 的 agent，我想把 build-service 产出的 Electron
应用交给测试平台，真实启动并完成一条 e2e，以便在上游构建之后自动验证应用可用。

#### Acceptance Criteria

1. THE E2E_Platform SHALL 通过 MCP 接收 `target_id`、本地产物路径和期望 SHA-256。
2. THE E2E_Platform SHALL 校验并保存输入产物，再调用目标配置声明的 Test_Plugin。
3. THE `macos-electron` Test_Plugin SHALL 从产物中的 `.app` bundle 启动真实应用，
   不直接启动源码模式。
4. THE 最小 e2e SHALL 验证首窗口已挂载、点击主标题，并断言窗口标题和页面文本仍
   符合预期；visible 模式 SHALL 额外验证首窗口和主标题真实可见。
5. THE Test_Plugin SHALL 在测试结束时关闭 Electron 应用；截图 SHALL 仅在
   `capture_screenshot:true` 时保存，默认关闭且不作为验收门禁。
6. THE E2E_Platform SHALL 持久化 job 状态和结构化报告。
7. THE MVP SHALL 只注册 `macos-electron` 一个 Test_Target。
8. THE MVP SHALL NOT 实现 iOS、Android、Web 的真实 plugin，不实现 Docker、多并发、
   分布式节点、发布回调或跨机产物下载；Gateway MAY 通过 MCP 编排 build/test，但
   e2e-platform SHALL NOT 内置该调度逻辑。
9. THE `macos-electron` plugin SHALL 默认使用 hidden 模式，不主动聚焦应用窗口；当
   显式启用截图时，hidden 截图 SHALL 来自 `webContents.capturePage()`，不依赖前台
   窗口截图。

### Requirement 2: 平台核与 Test_Plugin 严格分离

**User Story:** 作为 polyforge 架构维护者，我想让平台核只认识插件契约，以便新增测试
平台时增加 plugin 和配置，而不改公共机制。

#### Acceptance Criteria

1. THE Platform_Core SHALL 只通过稳定的 Test_Plugin 接口调用具体测试能力。
2. THE Platform_Core SHALL NOT import 任何 `internal/plugins/*` 包。
3. THE Platform_Core SHALL NOT 包含 Playwright、Electron、Appium、XCUITest、
   Espresso、`macos-electron`、`ios`、`android` 或 `web` 的具体目标判断。
4. THE E2E_Platform SHALL 在进程启动时通过插件注册表装配 Test_Plugin。
5. THE `cmd/e2e-platform/main.go` SHALL 是唯一允许同时认识平台核和具体 Test_Plugin
   的装配位置。
6. WHEN target 配置引用未注册的 plugin，THE E2E_Platform SHALL 拒绝加载该 target
   并报告配置错误。
7. WHEN 两个 Test_Plugin 使用相同 ID，THE registry SHALL 拒绝重复注册并保持原注册表
   不变。
8. WHEN 新增一个测试目标，实现者 SHALL 只新增 Test_Plugin、启动装配和 target 配置，
   不修改 Job_Store、Report_Store、通用状态机或 MCP_Facade。
9. THE E2E_Platform SHALL 提供 Property 1 自动检查，证明平台核不依赖具体 plugin、
   测试框架或目标平台知识。

### Requirement 3: test target 配置可验证且不承载密钥

**User Story:** 作为平台维护者，我想用配置声明测试目标，以便审查和扩展目标而不把目标
信息写进平台核。

#### Acceptance Criteria

1. A Test_Target configuration SHALL 包含稳定的 `id`、非空 `plugin` 标识和不透明
   `settings` 对象。
2. THE E2E_Platform SHALL 在启动时严格解析 target 顶层字段，拒绝未知字段、空 ID、
   重复 ID 和不可解析的 plugin。
3. THE Platform_Core SHALL 把 `settings` 当作不透明 `json.RawMessage` 交给对应
   Test_Plugin 校验，不解析具体目标设置。
4. IF 一份 target 配置无效，THEN THE E2E_Platform SHALL 拒绝该 target，并报告文件名
   和字段级原因。
5. THE 配置文件 SHALL NOT 包含 token、密码、私钥、签名凭据或其他秘密值；MVP
   Test_Plugin SHALL NOT 需要认证信息。
6. THE active target catalog SHALL 只包含 `macos-electron`。
7. THE `ios`、`android`、`web` SHALL 只以 `configs/examples/*.json.example` 形式
   记录扩展形状，不进入可加载目录，不注册空壳 plugin。

### Requirement 4: 本地产物输入可校验、可复现并保留上游接缝

**User Story:** 作为测试平台调用者，我想用路径和摘要指定上游产物，以便确认测试的是
正确文件并防止产物在执行前被替换。

#### Acceptance Criteria

1. `test.start` SHALL 接收绝对或可解析的本地产物路径，以及 64 位十六进制 SHA-256。
2. THE Platform_Core SHALL 在创建可执行 job 前确认产物存在、是普通文件且大小可由
   job 记录。
3. THE Platform_Core SHALL 计算输入文件的实际 SHA-256；源文件不可用或摘要不匹配
   时 SHALL 在返回 `job_id` 前以 `artifact_unavailable` 或
   `artifact_checksum_mismatch` 拒绝启动，不创建 job，且不调用 Test_Plugin。
4. THE Platform_Core SHALL 把输入产物复制到该 job 的 workspace，并只把 job 内副本
   交给 Test_Plugin。
5. THE staged artifact SHALL 通过临时文件写入后 rename 完成，保存后再次校验摘要；
   此阶段失败时 job 已存在，SHALL 进入 `failed`。
6. THE `macos-electron` plugin SHALL 只接受包含恰好一个 `.app` bundle 的 zip。
7. THE plugin SHALL 校验 `.app/Contents/Info.plist` 和
   `.app/Contents/MacOS/<executable>`，拒绝路径越界、零个或多个 `.app`。
8. THE Test_Job SHALL 保存原始路径、staged 路径、字节数和 SHA-256。
9. THE MVP artifact contract SHALL 是“本地产物文件 + SHA-256”；cd-platform 自动
   获取产物、远程下载和对象存储 SHALL 后置。
10. THE 后续 cd-platform 自动联动 SHALL 复用同一 artifact contract，不要求
    Test_Plugin 感知 cd-platform 的请求或存储协议。

### Requirement 5: 单并发异步 job 与明确状态机

**User Story:** 作为 agent，我想触发测试后立即取得 job ID 并轮询状态，以便测试期间
继续其他工作。

#### Acceptance Criteria

1. WHEN 收到有效 `test.start`，THE E2E_Platform SHALL 创建 job、立即返回
   `job_id`、`state` 和 `created_at`，并在后台执行测试。
2. WHILE 一个 job 处于 `running`，THE E2E_Platform SHALL 拒绝新的测试请求，返回
   `test_busy` 和占用中的 `job_id`，且不创建新 job。
3. THE Test_Job state SHALL 只能取 `running`、`succeeded`、`failed`、
   `interrupted`。
4. THE Test_Job stage SHALL 在运行期取 `preparing`、`running_test`、
   `recording_report`；终态时 SHALL 取 `finished`。
5. WHEN job 创建后的 staged artifact 校验、plugin 执行或报告保存失败，THE job
   SHALL 进入 `failed`，记录稳定错误码和脱敏消息。源 artifact 校验不通过属于启动
   拒绝，不创建 job。
6. WHEN 所有断言通过且报告保存成功，THE job SHALL 进入 `succeeded`。
7. WHEN 任一断言失败，THE job SHALL 进入 `failed`，但 SHALL 保存包含已执行断言的
   报告；仅在显式启用且已成功截取时包含截图路径。
8. THE Test_Job SHALL 记录创建、开始和结束时间。
9. THE MVP SHALL NOT 自动重试失败测试，不实现等待队列，不实现并发执行。
10. `test.start` MAY 接收合法的可选 `request_id`；格式 SHALL 为 1..128 个字符，首字符
    为字母或数字，其余只允许字母、数字、`.`、`_`、`:`、`-`。
11. WHEN `request_id` 已存在且规范化输入相同，THE E2E_Platform SHALL 返回原 job；
    WHEN 同键输入不同，THEN SHALL 返回 `idempotency_conflict`。
12. THE Test_Job SHALL 持久化 `request_id` 和规范化输入摘要，使服务重启后仍能去重；
    Gateway SHALL 使用 `<pipeline_run_id>:test` 避免响应丢失窗口重复启动。
13. `test_busy` SHALL 包含 `active_job_id`。失败或中断 SHALL NOT 触发下游，且每个 job
    SHALL 独立保留。

### Requirement 6: Job 与报告使用本地持久化并支持重启识别

**User Story:** 作为本机开发者，我想在服务重启后知道遗留测试发生了什么，并能继续读取
已完成报告。

#### Acceptance Criteria

1. THE Job_Store SHALL 为每个 Test_Job 写一份 `job.json`。
2. THE Report_Store SHALL 为每个 job 写一份 `report.json`。
3. THE Job_Store 和 Report_Store SHALL 使用“临时文件 + rename”原子替换正式文件。
4. WHEN E2E_Platform 启动，THE Job_Store SHALL 把所有遗留 `running` job 改为
   `interrupted`，记录结束时间和中断原因。
5. THE Job_Store SHALL 支持按 job ID 查询并保证进程内并发安全。
6. THE E2E_Platform SHALL 明确只支持一个进程独占一个数据目录，不实现跨进程文件锁。
7. THE 持久化 job、日志和报告 SHALL NOT 包含 token、完整环境变量、签名秘密或应用
   凭据。
8. THE job workspace SHALL 至少保留 staged artifact、`test.log` 和 `report.json`；
   `screenshot.png` 仅在显式启用截图时可选存在。
9. THE Job_Store SHALL 支持按 `request_id` 恢复查询并在创建临界区内保证键唯一；若损坏
   记录使唯一性无法可信判断，SHALL 失败关闭而不是创建可能重复的 job。

### Requirement 7: 报告可定位、可解释且供 agent 消费

**User Story:** 作为 agent 或维护者，我想读取与实际执行一致的结构化报告，以便判断
失败发生在产物、启动、交互还是断言阶段。

#### Acceptance Criteria

1. THE report SHALL 包含 `version`、`job_id`、`target_id`、`plugin_id`、artifact
   摘要、起止时间、耗时、state、summary 和 assertions。
2. EACH assertion SHALL 包含稳定名称、`passed` 或 `failed` 状态、耗时和脱敏说明。
3. THE report summary SHALL 包含通过数、失败数和错误数。
4. WHEN plugin 已截取截图，THE report SHALL 包含截图绝对路径；没有截图时字段为空。
5. WHEN job 在 plugin 启动前失败，THE E2E_Platform SHALL 仍生成一份最小失败报告。
6. WHEN job 为 `interrupted`，THE E2E_Platform SHALL 明确报告未执行完成，不得把缺失
   断言计为通过。
7. `test.report` SHALL 只返回已存在的本地报告，不临时猜测或补造断言结果。
8. THE report SHALL NOT 包含完整环境变量、进程堆栈、token 或第三方凭据。

### Requirement 8: MCP 对外能力恰好五个 tool

**User Story:** 作为 Codex、Claude Code 或 mako 中的 agent，我想通过统一 MCP 接口
触发测试和读取结果，以便把 e2e 纳入自动化开发流程。

#### Acceptance Criteria

1. THE E2E_Platform SHALL 暴露一个 MCP streamable HTTP endpoint，默认监听
   `127.0.0.1:8920`，路径为 `/mcp`。
2. THE MCP_Facade SHALL 恰好暴露 `test.start`、`test.list`、`test.status`、`test.log`、
   `test.report` 五个通用 tool，不为未实现的平台增加专属 tool。
3. `test.start` SHALL 接收可选 `request_id` 以及 `target_id`、`artifact_path`、
   `artifact_sha256`，返回 job 的 `job_id`、`request_id`、`state`、`created_at` 和
   `reused`。
4. `test.list` SHALL 无需 `job_id`，按可选 states、target_id 和 limit 返回最近 job、
   `has_more` 与损坏记录 issues。
5. `test.status` SHALL 接收 `job_id`，返回 state、stage、时间戳、脱敏错误和 report
   摘要。
6. `test.report` SHALL 接收 `job_id`，返回结构化报告和报告文件绝对路径。
7. `test.log` SHALL 只接收 `job_id`、可选非负字节偏移 `after` 和范围为
   `1..262144` 的 `limit_bytes`，返回脱敏 `text`、`next_after`、`eof`、`truncated`；
   路径 SHALL 只由 Job_Store 解析，调用方 SHALL NOT 传 path。
8. `test.start` SHALL 声明为非幂等，因为未提供 `request_id` 时仍创建新 job；
   `test.list`、`test.status`、`test.log` 和 `test.report` SHALL 声明为只读、幂等。
9. THE MCP_Facade SHALL 只做参数校验、调用平台核和结果映射，不包含测试目标或测试
   框架业务判断。
10. WHEN target、job、artifact、checksum、idempotency、busy、日志或报告不满足条件，THE
   MCP_Facade SHALL 返回稳定错误码和可行动的安全消息。
11. 未知 job、日志未创建、坏 offset SHALL 分别返回 `job_not_found`、`log_not_ready`、
    `invalid_log_offset`；日志 SHALL NOT 作为状态或报告事实源。
12. THE E2E_Platform SHALL 能用官方 MCP 客户端完成 `tools/list` 和五个 tool 的契约调用。
13. Portal 的节点、loading、状态和结果 SHALL 只依赖 `test.start/status/list/log/report` 的
    实际响应，不根据日志文本或前端本地状态补造测试事实。

### Requirement 9: macOS Electron plugin 使用 Playwright 而非自造测试框架

**User Story:** 作为测试平台维护者，我想复用成熟的 Playwright Electron 能力，以便
平台核不绑定测试框架并减少自研成本。

#### Acceptance Criteria

1. THE `macos-electron` Test_Plugin SHALL 使用 Node 子进程运行
   `playwright-core` 的 Electron API，不在 Go 中重写浏览器协议或测试框架。
2. THE Node runner SHALL 使用 `_electron.launch` 直接启动
   `.app/Contents/MacOS/<executable>`，不通过 shell 拼接命令。
3. THE plugin SHALL 把启动、首窗口、交互、断言和关闭设为有超时上限的步骤。
4. THE Node runner SHALL 通过结构化结果文件返回断言、错误和截图信息；Go 侧不解析
   自由格式的人类日志来判定结果。
5. THE Go plugin SHALL 通过 argv 调用 Node，并使用 job 内生成的请求和结果文件交换
   JSON。
6. THE plugin SHALL 只向 Node 和应用传递最小环境变量集合，移除常见 token、secret、
   password、credential 和签名相关变量。
7. THE MVP SHALL pin `playwright-core` 到审核通过的精确版本，并提交
   `package-lock.json`；不得使用版本区间或全局安装。
8. THE MVP SHALL NOT 下载 Chromium、Firefox 或 WebKit，也不安装或调用
   `@playwright/test`。
9. THE Playwright 依赖和 Node 版本前置条件 SHALL 在启动时检查；缺失时返回
   `prerequisite_missing`。
10. THE runner request SHALL 支持可选的 boolean `hidden`；未提供时 macOS 默认
    `true`，其他平台默认 `false`。
11. WHILE hidden 为 `true`，THE runner SHALL 向应用传 `E2E_HIDDEN=1`，调用
    `app.dock.hide()`，并隐藏且禁止聚焦所有 `BrowserWindow`；禁止主动调用
    `focus()`、`show()` 或 `bringToFront()`。
12. WHILE hidden 为 `true`，THE 首窗口断言 SHALL 验证窗口和主标题已挂载且窗口
    不可见、不可聚焦，不得要求主标题可见。
13. WHILE hidden 为 `false`，THE runner SHALL 保留窗口/主标题可见断言和真实点击。
14. THE 文档 SHALL 明确 hidden 模式无法阻止被测应用自行强制显示窗口，应用需配合
    `E2E_HIDDEN=1` 或在 E2E 模式下不主动显示。
15. THE runner request SHALL 包含 `capture_screenshot` boolean，默认 `false`；关闭时
    SHALL NOT 调用截图 API、创建或要求截图文件，报告截图路径 SHALL 为空且结构化
    断言 SHALL 继续执行。

### Requirement 10: 安全、错误边界与可信输入

**User Story:** 作为平台维护者，我想让本地测试服务只暴露必要能力并给出稳定错误，以便
控制测试执行风险。

#### Acceptance Criteria

1. THE E2E_Platform SHALL 默认只绑定 loopback 地址，不提供公网监听、鉴权或 TLS。
2. THE E2E_Platform SHALL NOT 通过 shell 执行路径、target settings 或测试参数。
3. THE E2E_Platform SHALL 校验所有 job 路径、解压目标和解包结果位于 job workspace
   内。
4. THE E2E_Platform SHALL 拒绝 zip 越界成员和符号链接逃逸。
5. THE MVP SHALL 只接受本地可信产物；上游产物会自动执行代码，远程不可信产物接入
   SHALL 后置到隔离、签名验证或专用测试机方案。
6. THE stable error codes SHALL 至少包含 `invalid_argument`、`invalid_target`、
   `test_busy`、`job_not_found`、`artifact_unavailable`、
   `artifact_checksum_mismatch`、`test_failed`、`prerequisite_missing`、
   `report_not_ready`、`internal`。
7. THE 对外错误消息 SHALL 不包含内部堆栈、token、完整环境变量或未脱敏的应用凭据。
8. THE E2E_Platform SHALL NOT 读取、生成、修改或传递签名、公证与发布凭据。

### Requirement 11: 为其他测试目标及 cd-platform 联动保留稳定接缝

**User Story:** 作为 polyforge 总架构，我想让当前 MVP 能自然扩展到移动端、Web 和
上游自动联动，以便后续不重写平台核。

#### Acceptance Criteria

1. WHEN 增加 iOS、Android 或 Web 测试目标，THE MCP_Facade 和通用 job 状态机 SHALL
   保持不变。
2. WHEN 增加新测试框架，框架适配 SHALL 位于对应 Test_Plugin，不进入 Platform_Core。
3. WHEN cd-platform 自动联动，触发方 SHALL 从 build job/artifact 元数据取得路径、
   大小和 SHA-256，再调用同一 `test.start` contract。
4. THE Test_Plugin SHALL NOT 知道触发来自 MCP、CI 还是 cd-platform。
5. THE 多并发队列的翻盘条件 SHALL 是出现可证明的并行测试等待需求，且单并发成为真实
   瓶颈。
6. THE Docker 或分布式节点的翻盘条件 SHALL 是宿主环境不可控、需要并行扩容，或本机
   执行无法满足隔离与吞吐要求。
7. THE 自动 cd-platform 联动的翻盘条件 SHALL 是 build-service 已稳定提供可消费
   artifact 元数据，且手工传递路径已成为真实操作瓶颈。

### Requirement 12: 使用真实 Electron 产物完成可诚实报告的验收

**User Story:** 作为总架构，我想看到真实应用被执行和真实断言通过，而不是只看到 mock
单测，以便确认平台 MVP 闭环成立。

#### Acceptance Criteria

1. THE integration fixture SHALL 使用 build-service 的
   `fixtures/sample-electron-app` 打包产物或由其生成的等价 `.app` zip。
2. THE 真实验收 SHALL 通过 MCP 调用 `test.start`，轮询到终态并调用 `test.report`。
3. THE 验收 SHALL 证明 Electron 首窗口真实出现，点击操作真实执行，断言基于运行中的
   页面。
4. THE 验收 SHALL 校验报告中的 artifact SHA-256、断言结果和 job 时间字段；默认截图
   关闭，截图不得作为验收门禁。
5. THE 验收 SHALL 覆盖未知 target、未知 job、checksum 不匹配、测试忙和报告未就绪。
6. THE `go test ./...` SHALL 全绿。
7. THE Property 1 SHALL 单独真实执行并证明平台核不含具体 plugin、测试框架或目标
   平台知识。
8. THE PBT SHALL 使用 `github.com/pgregory.net/rapid v1.3.0`，至少覆盖 job 状态不变式、
   SHA-256 校验关系和报告 JSON 往返。
9. THE 最终汇报 SHALL 给出实际 job ID、artifact SHA-256、断言摘要、测试命令和结果。
10. IF Playwright 依赖或真实 Electron 产物不可用，THEN 最终汇报 SHALL 明确阻塞，
    不得用 mock 结果声明真实 e2e 已通过。
