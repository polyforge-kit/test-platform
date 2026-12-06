# Implementation Plan: e2e-platform

## Overview

按“审核通过 -> 契约与核 -> 产物输入 -> macOS plugin -> MCP -> 真实 e2e 验收”的顺序
实现。先让平台核对具体测试目标和框架零知识，再接入唯一真实 plugin。

Design v1.0 已经总架构审核通过，以下为已实施并验收的 MVP 任务。

## Tasks

- [x] 1. 完成 Design v1.0 审批门禁
  - 上报 Playwright 选型：Go -> Node 子进程 -> `playwright-core`
  - 上报新增依赖：`playwright-core@1.64.1`、Node `>=20`、`npm ci`
  - 上报 artifact 接缝：MVP 先消费本地 `.app` zip 路径 + SHA-256
  - 只有总架构明确批准后才创建 Go/npm 实现文件
  - _Requirements: 2.1-2.9, 4.9-4.10, 9.1-9.9, 11.1-11.7_

- [x] 2. 建立 e2e-platform Go 子项目骨架
  - 在既有 `test-platform/e2e-platform/` 内创建 `go.mod`
  - 模块名固定为 `github.com/xt-line/polyforge-kit/test-platform/e2e-platform`
  - Go 固定 `1.27.3`
  - 锁定 `github.com/modelcontextprotocol/go-sdk v1.8.0` 和
    `github.com/pgregory.net/rapid v1.3.0`
  - 按 design 建立 `cmd/e2e-platform`、`internal/app`、`internal/platform`、
    `internal/testtarget`、`internal/artifactinput`、`internal/jobstore`、
    `internal/reportstore`、`internal/mcpfacade`、`internal/architecture`
  - 建立 `.gitignore`、README 和运行数据目录忽略规则
  - _Requirements: 1.1-1.8, 2.1-2.9_

- [x] 3. 实现通用 domain、target 配置和 plugin registry
  - 定义 `Target`、`TestJob`、`Artifact`、`Report`、状态、阶段和稳定错误码
  - 严格解析 target 顶层 JSON，拒绝未知字段、空 ID、重复 ID
  - 保持 `settings` 为不透明 `json.RawMessage`
  - 实现 `Plugin`、`Request`、`Result`、`AssertionResult`
  - 实现 plugin 注册、重复 ID 拒绝、启动时 `Validate`
  - 增加配置、状态转换和 registry 单测
  - _Requirements: 2.1-2.8, 3.1-3.7, 5.1-5.9_

- [x] 4. 实现 Job_Store、Report_Store 和启动恢复
  - 为每个 job 创建独立目录和 `job.json`
  - 为终态 job 写 `report.json`
  - 使用 temp + flush + rename 原子替换
  - 实现按 job ID 查询和进程内并发安全
  - 启动时把遗留 `running` job 改为 `interrupted`，写结束时间和原因
  - 覆盖损坏记录、重启恢复、终态不可变和并发读写
  - _Requirements: 5.3-5.9, 6.1-6.8, 7.6_

- [x] 5. 实现本地产物校验与 job workspace staging
  - 校验路径、普通文件、SHA-256 格式和实际摘要
  - checksum 不匹配时不创建可执行 job
  - 把 artifact 流式复制到 job 的 `input/artifact.zip`
  - 使用 temp + rename，复制后再次计算摘要
  - 保留 source path、staged path、size 和 SHA-256
  - 覆盖缺失文件、符号链接、checksum 不匹配和复制失败
  - _Requirements: 4.1-4.10, 10.1-10.8_

- [x] 6. 实现 Platform_Core 单并发 job 编排
  - 实现 `Start`、`Status`、`Report`
  - 单并发槽位在 `test.start` 时原子占用，任务结束必定释放
  - 实现 `preparing -> running_test -> recording_report -> finished`
  - 断言失败写 `failed` 终态和完整报告
  - 执行错误写稳定错误码和脱敏消息
  - 不实现队列、自动重试和并发执行
  - 覆盖忙冲突、成功、checksum 失败、plugin 错误和报告保存失败
  - _Requirements: 1.1-1.8, 4.1-4.10, 5.1-5.9, 7.1-7.8_

- [x] 7. 实现 `macos-electron` plugin 的 Go 部分
  - 严格校验 `test_timeout_seconds`，默认 120 秒、上限 600 秒
  - 检查 `node`、`ditto`、`plutil`、runner 和 `playwright-core` 是否存在
  - 预检 zip 成员，拒绝绝对路径、`..` 越界和逃逸符号链接
  - 用 `ditto -x -k` 解包到 job workspace
  - 确认恰好一个 `.app`，读取 `CFBundleExecutable`
  - 校验 `Contents/MacOS/<executable>` 是 workspace 内可执行普通文件
  - 通过 argv 启动 Node，不经过 shell
  - 读取结构化 result，保存日志、断言和显式启用时的截图路径
  - 覆盖零/多 `.app`、缺 Info.plist、缺 executable、越界、超时和 Node 非零退出
  - _Requirements: 1.1-1.8, 4.1-4.10, 9.1-9.9, 10.1-10.8_

- [x] 8. 建立并锁定 Playwright Electron runner
  - 只有依赖审批通过后，在 `internal/plugins/macoselectron/runner/` 创建 Node package
  - 固定 `playwright-core@1.64.1` 并提交 `package-lock.json`
  - 执行 `npm ci --no-audit --no-fund`，提交 lock 但不提交 `node_modules`
  - 使用 `_electron.launch` 的 `executablePath` 启动打包应用
  - 取得首窗口，等待 DOM ready，确认主标题可见
  - 点击主标题，断言窗口标题和文本
  - 默认不截图；仅 `capture_screenshot:true` 时保存截图，始终尝试关闭 app
  - 通过 request/result JSON 交换数据，不靠解析人类日志判定结果
  - 向 Node/应用传最小环境 allowlist，移除凭据类变量
  - _Requirements: 1.1-1.8, 7.1-7.8, 9.1-9.9, 10.1-10.8_

- [x] 9. 实现 MCP_Facade 初始契约
  - 用 go-sdk v1.8.0 注册初始 `test.start`、`test.list`、`test.status`、`test.report`
  - 实现输入输出 DTO 和稳定错误映射
  - `test.start` 标记非只读、非幂等
  - 查询 tool 标记只读、幂等
  - 默认监听 `127.0.0.1:8920`，在 `/mcp` 提供 streamable HTTP
  - `tools/list` 暴露初始四个 tool
  - 覆盖未知 target、未知 job、checksum 不匹配、忙和报告未就绪
  - _Requirements: 7.1-7.8, 8.1-8.10, 10.5-10.7_

- [x] 10. 启动装配、active 配置与占位示例
  - `cmd/e2e-platform/main.go` 只注册 `macos-electron`
  - 加载并校验 active target catalog
  - 启动前把遗留 running job 改为 interrupted
  - 支持 `E2E_PLATFORM_ADDR`、`E2E_PLATFORM_DATA_DIR`、
    `E2E_PLATFORM_CONFIG_DIR`、`E2E_PLATFORM_RUNNER_DIR`
  - 增加唯一 active `configs/macos-electron.json`
  - 增加不可加载的 `ios.json.example`、`android.json.example`、
    `web.json.example`
  - 不创建 iOS、Android、Web Go plugin
  - _Requirements: 2.1-2.9, 3.1-3.7, 6.1-6.8, 8.1-8.10, 11.1-11.7_

- [x] 11. 建立 Property 1 与 PBT 门禁
  - 静态扫描平台核包，拒绝具体 plugin import
  - 拒绝 `playwright`、`electron`、`appium`、`xcuitest`、`espresso`、
    `macos-electron`、`ditto`、`plutil` 等目标或框架知识
  - 证明只有 `cmd/e2e-platform/main.go` 可以 import 具体 plugin
  - 用 rapid v1.3.0 覆盖终态不可变、SHA-256 staged 关系和 Report JSON 往返
  - 单独运行 Property 1，不以其他测试通过代替
  - _Requirements: 2.1-2.9, 12.6-12.8_

- [x] 12. 完成真实 Electron e2e 集成验收
  - 使用 build-service 的 `PolyforgeElectronSample.app` 生成或读取 `.app` zip
  - 用真实 MCP client 调 `test.start`
  - 轮询 `test.status` 到终态
  - 调 `test.report` 并校验三条断言全部通过
  - 校验 artifact SHA-256、job 时间、测试日志和结构化断言
  - 确认 Electron 窗口真实启动并完成点击，默认流程不依赖截图取证
  - 覆盖未知 target、未知 job、checksum 不匹配、忙和报告未就绪
  - _Requirements: 1.1-1.8, 7.1-7.8, 8.1-8.10, 12.1-12.10_

- [x] 13. 文档、自 review 与最终验收
  - README 写清启动、MCP client、当期 tool、数据目录和依赖安装
  - 明确只有 `macos-electron` 可用，其他目标只是配置示例
  - 明确本地路径/SHA 是 MVP 接缝，cd-platform 自动联动后置
  - 运行 `go test ./...` 和 `go vet ./...`
  - 单独运行 Property 1
  - 单独运行真实 `TestMCPMacOSElectronE2E`
  - 用唯一哨兵 secret 搜索日志、job、报告、Node 环境和错误结果
  - 记录实际 job ID、artifact SHA-256 和断言摘要
  - 如实区分“真实 Electron 本地 e2e 已验证”和“iOS/Android/Web、Docker、
    cd-platform 自动联动未验证”
  - _Requirements: 1.1-1.8, 9.1-9.9, 10.1-10.8, 12.1-12.10_

- [x] 14. 默认 hidden 渲染与 visible 回归
  - runner request 增加可选 boolean `hidden`，缺省按宿主平台决定
  - macOS 默认向 Electron 传 `E2E_HIDDEN=1`
  - hidden 模式隐藏 Dock 和已有/新增 `BrowserWindow`，禁止 focus/show/bringToFront
  - hidden 窗口断言改为主标题已挂载，并拒绝可见、聚焦或 focusable 窗口
  - hidden 交互使用 DOM click，默认不截图
  - 显式 `hidden:false` 的 visible 集成测试继续验证可见窗口和真实点击
  - README 说明应用强制 show 时 external runner 的固有边界
  - _Requirements: 1.4-1.5, 1.9, 9.10-9.14_

- [x] 15. Leader 全局测试状态查询
  - 新增只读幂等 `test.list`，支持 states / target_id / limit
  - 返回 items / has_more / issues 与确定性三级排序
  - 持久化 `updated_at`，兼容旧记录回退且幂等 Save 不刷新
  - 单条损坏 job/report 返回 issue，不遮蔽健康结果
  - evidence_refs 只列实际存在的 job/report/log，不包含 screenshot

- [x] 16. 默认关闭截图
  - settings 与 runner request 增加 `capture_screenshot`，默认 false
  - active config 显式 false，关闭时不传 screenshot_path、不调用截图 API
  - 报告截图路径为空，结构化断言继续完整执行
  - true 时保留可选诊断能力，但不作为默认验收门禁

- [x] 17. Portal/Gateway MCP 正式接缝
  - `test.start` 增加可选 request_id，限制格式和长度，持久化规范化输入摘要
  - 同键同输入恢复原 job，同键不同输入返回 `idempotency_conflict`
  - busy 保持单并发无队列，并返回 `active_job_id`
  - 新增只读幂等 `test.log`，只接 job_id、after、limit_bytes，不接受 path
  - 日志按原始字节游标读取，限制 256 KiB，脱敏凭据和跨块残行
  - 官方 MCP client 覆盖五个 tool、schema、annotation 和结构化输出
  - Job_Store 覆盖 request_id 重启恢复、唯一性与损坏记录失败关闭
  - 保持唯一真实 `macos-electron` fixture，不扩张任意 Electron、Qt、Flutter 或移动/Web
