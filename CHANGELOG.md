# Changelog

## 分支功能概览（自 README「此分支增加的内容」移入）

与原始协议概念验证相比，此仓库专注于使代理可用作完整的本地产品：

- **函数调用/工具**适用于 OpenAI 和 Anthropic 客户端。
- **工具结果延续**用于多步骤 agent 循环。
- **工具稳定性加固**带有代理侧路由提示、核心工具示例、未命中工具重试和常见别名映射，如 `Bash` 到 `terminal` 和 `Read` 到 `read_file`。
- **Anthropic 流式工具调用加固**以便流式客户端如 Claude Code 接收解析的 `tool_use` 事件，同时默认流保持增量；完整聚合可用 `LINGMA_AGGREGATE_TOOL_STREAM=1`。
- **图像输入**用于 OpenAI `image_url` 和 Anthropic 图像块。
- **本地和远程图像规范化**用于 data URLs、HTTP URLs、`file://` URLs 和绝对本地路径，大型图像自动 JPEG 降采样。
- **远程模式图像直传**将图片和图像 + 工具请求直接发送到 Remote API，工具修复请求保留原图片，不依赖 IDE IPC。
- **请求日志图像脱敏**以便大型 base64 负载显示为图像标记，而不是破坏桌面日志视图。
- **更多请求参数兼容性**以便更严格的客户端可以连接而无需自定义补丁。
- **完整的请求和响应记录**在桌面应用中用于调试 400/500 错误。
- **macOS 和 Windows 桌面应用**带有启动/停止/重启、设置、日志、模型发现、主题和窗口生命周期处理。
- **跨平台发布打包**用于 CLI 和桌面构建。

### OpenAI 兼容性

代理接受常见的 OpenAI 请求字段：

- `model`, `messages`, `stream`
- `temperature`, `top_p`, `stop`
- `max_tokens`, `max_completion_tokens`
- `presence_penalty`, `frequency_penalty`
- `tools`, `tool_choice`, `parallel_tool_calls`
- `response_format`, `seed`, `user`, `reasoning_effort`
- 通过 `image_url` data URLs、HTTP URLs、`file://` URLs 和绝对本地路径的图像输入

### Anthropic 兼容性

代理接受常见的 Anthropic 请求字段：

- `model`, `system`, `messages`, `stream`
- `temperature`, `top_p`, `top_k`, `stop_sequences`
- `max_tokens`, `metadata`
- `tools`, `tool_choice`
- 通过 base64 源的图像块
- 工具结果延续块

### 推理/思考支持

推理支持以后端为准：

| 后端模式 | 请求意图 | 结构化推理输出 |
| --- | --- | --- |
| 远程 API | 转发 | 当前上游远程 SSE 不可用；这意味着上游响应形状不暴露单独的推理块，并非模型未执行内部推理 |
| IPC 插件 | 转发 | 当 Lingma IPC 发出 `agent_thought_chunk` 事件时支持 |

当前行为：

- Anthropic `/v1/messages`
  - 远程模式：接受 `thinking`，但通常仅返回标准文本块。这不证明模型未进行内部推理；这意味着上游远程 API 未将其作为单独块暴露。
  - IPC 模式：当请求推理且 Lingma IPC 发出思维块时，在非流模式下返回单独的 `thinking` 块，在流模式下返回 `thinking_delta`。
- OpenAI `/v1/responses`
  - 远程模式：接受 `reasoning`，但不暴露单独的 `reasoning` 项，因为上游远程流不提供。这是上游响应形状限制，而非代理侧过滤。
  - IPC 模式：当请求推理且 Lingma IPC 发出思维块时，在非流模式下返回专用的 `reasoning` 项，在流模式下返回 `response.reasoning_summary_*` 事件。

真实客户端 IPC 验证：

- **Hermes CLI**：端到端确认。代理发出 `thinking_delta`，Hermes 渲染可见的独立 `Reasoning` 面板，然后在最终答案之前。
- **Claude Code**：`thinking.type=adaptive` 兼容性修复后端到端确认。代理发出 `thinking_delta`，Claude Code 的 `stream-json` 输出在最终文本块之前暴露独立思考块。

代理不合成上游 Lingma 通道实际未发出的思维链文本。

### IPC 推理兼容性矩阵（真实客户端）

以下矩阵使用相同的固定复杂探针跨客户端：

> `请比较 9.11 和 9.8，逐步解释推理过程，如果存在单独的推理字段，请单独返回它，而不是将其折叠到最终答案中。`

协议层结果意味着针对 Lingma Proxy（`/v1/messages` 或 `/v1/responses`）的直接 IPC 支持探针确认上游 IPC 会话发出真实思维块，且代理将其映射到结构化推理/思考负载。客户端渲染结果意味着最终用户在该客户端中实际看到独立的推理面板/块。

| 模型 | IPC 协议层结构化推理 | Claude Code + IPC | Hermes CLI + IPC | Codex CLI + IPC |
| --- | --- | --- | --- | --- |
| `Auto` | ✅ | ✅ 可见思考块 | ✅ 可见推理面板 | ❌ 无单独推理项渲染 |
| `Kimi-K2.6` | ✅ | ✅ 可见思考块 | ❌ 当前 Hermes 请求形状中无可见推理面板 | ❌ 无单独推理项渲染 |
| `MiniMax-M2.7` | ✅ | ✅ 可见思考块 | ✅ 可见推理面板 | ❌ 无单独推理项渲染 |
| `Qwen3-Coder` | ❌ | ❌ 无结构化思考块 | ❌ 无可见推理面板 | ❌ 无单独推理项渲染 |
| `Qwen3-Max` | ❌ | ❌ 无结构化思考块 | ❌ 无可见推理面板 | ❌ 无单独推理项渲染 |
| `Qwen3-Thinking` | ✅ | ✅ 可见思考块 | ✅ 可见推理面板 | ✅ 单独推理项渲染 |
| `Qwen3.6-Plus` | ✅ | ✅ 可见思考块 | ✅ 可见推理面板 | ❌ 无单独推理项渲染 |

说明：

- **远程 API 模式有意排除在此矩阵之外**，因为上游远程 SSE 仍未暴露单独的结构化推理块。模型仍可能内部推理；限制在于远程 API 不将该推理作为我们可以透传的结构化负载返回。
- 返回真实 IPC 思维块的模型**不保证**每个客户端都会显示它。Claude Code、Hermes 和 Codex 都有不同的请求形状和不同的渲染规则。
- 今天，在所有三个测试的 IPC 客户端中显示可见推理面板的最可靠通用选择是 **`Qwen3-Thinking`**。
- `Kimi-K2.6` 是协议和渲染之间区别的好例子：IPC 协议可以返回思维块，Claude Code 可以显示它，但当前 Hermes 和 Codex 请求/渲染路径仍不将其作为单独的推理面板显示。

### 图像兼容性和验证

图像支持在代理协议层实现，然后针对真实客户端形状验证。当前状态如下：

| 客户端/请求形状 | 状态 | 说明 |
| --- | --- | --- |
| OpenAI Chat Completions `image_url` data URL | 已验证 | 通过 `/v1/chat/completions` 测试；模型正确描述了图像内容。 |
| OpenAI Chat Completions `image_url` 本地路径 / `file://` | 代理规范化支持 | 代理加载并规范化本地文件，然后发送到图像管道。 |
| Anthropic Messages base64 图像块 | 已验证 | 通过 `/v1/messages` 测试；模型正确描述了图像内容。 |
| Claude Code 粘贴图像 | 已验证 | 使用包含长历史、工具、base64 图像块和 Claude 图像缓存路径标记的 Claude Code 风格 Anthropic 消息测试。 |
| Claude Code 粘贴图像 + 工具 | 已验证 | 远程模式通过 IPC 提取最新图像轮次，然后继续使用 Remote API 原生工具调用。 |
| QoderCN IPC 图像请求 | 已验证 | 代理现在发出 QoderCN 原生 `qodercn:///agent/file?path=...` 图像 URI 方案，而不是旧版 Lingma URI；使用 `/Users/tiancheng/Pictures/ik2.jpg` 验证。 |
| Hermes CLI `hermes chat --image` | 已验证 | 使用 `--provider custom --model kmodel --image /Users/tiancheng/Pictures/ik2.jpg` 测试；Hermes 发送 OpenAI `image_url` 到 `/v1/chat/completions`，模型正确描述了图像。 |
| OpenClaw `infer image describe --file` | 已验证 | 配置为 `text+image` 的 `lingma-proxy/kmodel` 提供者；OpenClaw 发送 OpenAI `image_url`，模型正确描述了图像。 |
| OpenClaw `agent` 图像标记 | 部分验证 | 在引用图像在 OpenClaw 每会话沙箱内可用后有效。主机路径如 `/Users/.../Pictures/ik2.jpg` 被 OpenClaw 自己的沙箱拒绝，在到达代理作为图像之前。 |
| 使用标准 OpenAI 或 Anthropic 图像请求的自定义 agent | 预期兼容 | 当它们发送相同的 OpenAI `image_url` 或 Anthropic base64 图像形状时涵盖。它们自己的聊天网关、截图传递或文件发送功能在代理层之外。 |

重要行为：

- Remote API 模式将规范化后的图片直接发送到上游模型；已验证 OpenAI/Anthropic 图片请求及图片 + 工具调用，不需要本地 IDE IPC。
- IPC 图像 URI 方案是运行时特定的：QoderCN 使用 `qodercn:///agent/file?path=...`，而旧版 Lingma 运行时继续使用 `lingma:///agent/file?path=...`。
- 图像和工具一起保留在 Remote 请求中；需要 prompt/action 修复时，修复请求也会携带图片。
- Remote 图像理解依赖所选模型的视觉能力及账号可用性。IPC 模式仍需要运行中的本地 IPC；Remote 模式无需此管道。
- 请求日志脱敏大型图像负载，因此使用调试端点或桌面请求详情确认图像标记存在，而不暴露完整 base64 体。

## Unreleased (target: v1.7.0)

- 新增 `GET /metrics`：自实现的 Prometheus 文本 exposition（0.0.4）与 `?format=json` 快照，覆盖请求计数、延迟/排队/首字分位、Token（含估算占比）、上游尝试结果、在途并发与运行时指标；复用调试端点的 `admin_key` / 本机回环访问控制，抓取本身不写入调试历史也不计入自身指标。
- 桌面仪表盘新增「运行统计」卡片：今日请求与协议分布、成功率、首字与排队分位、Token 消耗与估算占比、每小时 Token 柱状、模型分布、上游尝试结果，数据源与 `/metrics?format=json` 同源，不受日志 7 天淘汰影响。
- 指标口径与卡片字段说明见 [docs/usage-reporting.md](docs/usage-reporting.md) 的「运行指标与统计口径」。
- 运行指标随应用状态落盘并在启动时单调恢复：`今日请求`、Token 累计与每小时柱状不再因重启归零，跨重启的计数只增不减。
- 新增配置热重载：运行时设置（密钥、模型别名、日志与并发上限、远程重试参数、工具流聚合）改文件即生效；校验失败保留原配置，需要重启的键会在重载日志里点名；`max_concurrent_requests` 改由可伸缩闸门承载。
- 上游瞬时故障（5xx、408、超时、连接重置、EOF）现在会在同一模型上按指数退避重试；429 的 `Retry-After` 语义与模型回退链路保持不变。新增 `lingma_proxy_upstream_retries_total{protocol}` 记录同模型重试次数。

## v1.7.0 - 2026-11-05

- Use upstream display names as public model IDs by default. Support explicit public-name-to-upstream-ID mappings in Settings; keep raw IDs accepted for existing clients.
- Apply names consistently to model discovery, OpenAI Chat/Responses and Anthropic streaming/non-streaming replies, default selection, IPC routing, context limits, diagnostics and fallback models. Preserve vision and thinking metadata; reject ambiguous custom names and retain raw IDs for duplicate upstream display names.
- Default the built-in Kimi K2.8/K3.1 routes to temperature 1 when callers omit it. The previous generic default of 0.1 returned upstream HTTP 400; explicit caller temperatures remain unchanged.
- Add discovery, cold-start, cross-protocol alias, metadata preservation, IPC routing and temperature regressions. Live text checks cover all 11 listed models and all declared effort settings: 37/37 combinations passed with retries and proxy fallback disabled after the Kimi fix. Transient upstream 429s occurred before successful retests; this does not establish image/tool behavior or reasoning quality.
- 模型目录、请求和响应统一使用对外名称，默认采用上游显示名称，支持设置自定义映射；修复 Kimi 默认温度导致的 400 错误。

## v1.6.21 - 2026-11-02

- Restore Remote API access with the new Qoder CN workbench login: read encrypted auth.v1.dat, exchange and cache JobTokens, and retain enterprise authentication context in portable exports. Refresh and persist rotated portable credentials before subsequent requests.
- Support Windows DPAPI/AES-GCM and Linux Chromium v10/basic storage or v11/Secret Service login files. Add Python/libsecret package dependencies for Linux credential discovery; unsupported keyrings require a portable export.
- Use the bundled CLI protocol version instead of the desktop shell version for COSY requests. Preserve the full workbench model catalog, including Fast, and expose the upstream enabled flag through compatible discovery routes and the desktop model page.
- Send Remote image requests and image/tool combinations directly over HTTP instead of requiring an IDE IPC pipe. Preserve images in tool-repair requests and update adapter capability labels.
- Add authentication rotation, catalog availability, platform decryption, and image/tool/repair regressions. Windows and Linux live checks cover catalog discovery, generation, image recognition, and image tool calls; model availability remains subject to account quota and policy.
- 修复新版 Qoder CN 认证、模型目录缺项及图片请求误连旧 IPC；支持新版便携凭据和 Linux 登录读取。

## v1.6.20 - 2026-10-27

- Default local history to complete original request/response bodies for successes and failures. Migrate legacy errors/full modes to raw; retain explicitly selected metadata-only mode.
- Remove per-body and upstream-attempt truncation in raw mode; capture upstream request context, repair input and outputs. Keep HTTP authentication headers and credential files outside logging.
- Keep retention and total history budgets, evicting older records while preserving the newest record even if it alone exceeds the budget.
- Offer original and sanitized feedback exports. Original export preserves captured bodies; sanitized export retains redaction and size limits without modifying local history.
- Add large Unicode body persistence/reload, legacy-config migration, newest-record retention and export-isolation regressions.
- 本地默认完整原始记录，取消正文脱敏和单条限长；支持原始／脱敏导出，保留历史容量控制。

## v1.6.19 - 2026-10-27

- Preserve bounded, redacted upstream text and tool calls before normalization, with advertised tool names, tool choice, model/request IDs, per-attempt usage, rejection reasons and repair outcomes.
- Display upstream tool diagnostics in request details and include them in persisted history and feedback exports. Respect metadata/errors/full logging modes, body limits and history retention; omit reasoning text.
- Classify malformed tool output as a tool protocol error instead of suggesting a network failure. Keep existing execution validation, retry limits and loop protection unchanged.
- Add HTTP/SSE regressions for rejected output, bounded repair, repair skipped after emission, redaction and logging policy.
- 新增上游工具诊断，支持分析被拒绝的模型输出及纠偏结果；默认仅失败请求保留脱敏、限长正文。

## v1.6.18 - 2026-10-26

- Forward reasoning effort to the Remote API as parameters.reasoning_effort and enable_thinking instead of reducing every nonempty value to a boolean. Preserve upstream defaults when omitted.
- Support OpenAI Chat reasoning_effort, Responses reasoning.effort, and Anthropic output_config.effort; thinking.type=disabled and effort=none disable reasoning. Reject invalid effort values before upstream calls.
- Preserve per-model thinking_config in model discovery and /v1/models so clients can inspect available levels instead of assuming every model supports every level.
- Add protocol-to-remote integration regressions, default/disabled behavior checks, and duplicate-scene metadata coverage.
- Live gateway checks accepted low/xhigh, emitted no reasoning for none, and rejected an invalid effort. Model-specific availability still depends on the account; further live comparisons encountered upstream quota/backend errors.
- 新增真实思考强度参数透传，兼容 Chat / Responses / Anthropic；支持关闭思考并公开各模型可选档位。

## v1.6.17 - 2026-10-22

- Add non-generating diagnostics, explicitly requested minimal generation checks, live request stages, request IDs, queue deadlines, first-upstream-activity timing, and model/retry/fallback history.
- Protect non-loopback listeners with client keys; isolate debug access with an optional management key and restrict browser origins. Deployment bundles include a fresh client key.
- Default to failure-only bodies; cap request size, retained body bytes, history age and total history size. Remove raw Anthropic stdout dumps and preserve usage independently of body logging and client usage opt-out.
- Add previewed Claude Code / Codex CLI / Continue configuration merges with exact original backups, conflict checks and guarded restore. Codex uses a named profile without replacing the existing default.
- Add stable model aliases, explicit adapter capability profiles and daily/model usage trends scoped to retained history. Strict JSON Schema and upstream account balances remain unsupported/unknown.
- Personal-use defaults: 30-second queue wait, 32 MiB request body limit, 64 KiB recorded body limit, seven-day retention and 16 MiB history budget.
- 新增诊断、请求过程、访问保护、日志容量控制、客户端配置助手、能力说明和用量趋势；保留现有 API 与工具回归。

## v1.6.16 - 2026-10-21

- Preserve inline/quoted tool syntax, ordinary JSON and nested documentation fences instead of rejecting or truncating normal assistant explanations. Share Markdown action boundaries between parsing, validation and streaming while retaining invalid-action rejection and bounded tool repair.
- Restore the two Ubuntu build helpers required by the unified release entry point and remove deleted translated-README references from version synchronization.
- 修复介绍工具协议时误报 unrecognized tool action / PI_AI_ERROR 及流式正文截断；保留正常工具调用、非法调用拦截与循环保护，并恢复完整双平台构建。

## v1.6.15 - 2026-10-21

- Repository cleanup release (existing v1.6.15 tag); canonical source version was still 1.6.14.

## v1.6.14 - 2026-10-21

- Detect repeated tool cycles of one to four calls when execution arguments and corresponding results remain unchanged; withhold the next duplicate, allow one correction, then reject persistent loops with non-retryable `tool_loop_detected` metadata.
- Validate complete tool calls before emitting native tool fragments; preserve normal text streaming and apply the guard to Chat Completions, Responses, Anthropic Messages and IPC results.
- Keep detection local to each request history, preserve new instructions and changing results, and provide bounded configurable allowances for named polling tools. Correction usage includes both attempts while context occupancy reflects the final attempt.
- 新增 A/AB/ABC/ABCD 工具循环保护：结果不变时先纠偏一次，仍重复则阻止下发；保留正常进展、并行调用结果关联和有限轮询，避免跨子代理共享状态。

## v1.6.13 - 2026-10-21

- Restored the maintained features directly on the upstream v1.6.12 source tree: modern Windows QoderCN login, portable gateway credentials, complete model metadata and independent context/input limits.
- Restored standard streaming usage, upstream token details, estimated-count attribution, request/session accounting, incremental reasoning/tool deltas and bounded tool repair.
- Preserved upstream HTTP/SSE rate-limit details, Retry-After, bounded retries and configured model fallback without replay after output begins.
- Added saved runtime strategy controls, zero/false persistence, close-to-tray, per-user login startup and isolated desktop config profiles.
- Added reproducible Windows / Ubuntu 20.04 builds with WebKitGTK 4.0 and legacy AppIndicator; source, regressions and release configuration are tracked together.
- 将完整应用源码直接纳入 Git；恢复新版认证、模型目录、usage/TPS、工具兼容、请求策略、托盘和自启动，并提供 Windows EXE 与 Ubuntu 20.04 DEB。


## v1.6.12 - 2026-06-10

- Fixed Linux Remote API login-cache auto-detection for QoderCN / Lingma config installs by scanning `.config/<App>/SharedClientCache` and corresponding XDG config roots, while also tolerating VS Code-family `User/globalStorage/alibaba-cloud.tongyi-lingma` layouts when present.
- Documented the Linux `QoderCN/SharedClientCache` credential path so headless / server deployments can diagnose remote-auth discovery failures faster.
- 修复 Linux 远端模式自动识别登录缓存：新增扫描 `.config/<App>/SharedClientCache` 及对应 XDG 配置根，同时兼容存在时的 VS Code 系 `User/globalStorage/alibaba-cloud.tongyi-lingma` 布局。
- 补充 Linux `QoderCN/SharedClientCache` 登录缓存说明，便于无头 / 服务器部署时快速定位远端认证探测失败。

## v1.6.11 - 2026-06-09

- Added portable Remote API credential export via `--export-remote-auth`, with selectable local cache policies for default priority, newest cache, or longest remaining token lifetime.
- Added `--export-server-bundle` and a desktop Settings export action that generate a private server deployment zip containing `credentials.json`, `lingma-proxy.json`, `docker-compose.yml`, and a short deployment note.
- Updated server/Docker documentation and `config.example.json` for explicit Remote API credential deployment.
- Clarified the headless server capability boundary: exported credentials enable Remote API text/tool usage, but servers without QoderCN / Lingma do not provide IPC plugin mode or full image fallback.
- 新增远端登录态导出能力：`--export-remote-auth` 支持按默认优先级、最新缓存或最长剩余有效期选择本机缓存。
- 新增 `--export-server-bundle` 和桌面端设置页导出入口，可生成包含 `credentials.json`、`lingma-proxy.json`、`docker-compose.yml` 与部署说明的私有服务器部署包。
- 更新服务器 / Docker 部署说明和 `config.example.json`，补齐显式远端凭据部署配置。
- 明确无头服务器能力边界：导出凭据可用于 Remote API 文本 / 工具能力，但没有 QoderCN / Lingma 的服务器不具备 IPC 插件模式和完整图片兜底。

## v1.6.10 - 2026-06-08

- Documented the Feishu Bridge preview build path in both English and Chinese READMEs, including the branch name, GitHub Actions artifact workflow, and the difference from mainline Releases.
- Added a short Feishu Bridge preview feature summary covering bot routing, Feishu tools, streaming cards, scoped local file access, reminders, and context/tool memory.
- Added the QoderWork CN integration plan, documenting why direct Gateway API access is impractical and why spawning `qodercli` is the viable integration path.
- 在中英文 README 补充飞书分支预览包说明，明确分支名、Actions artifact 获取路径以及与主分支正式 Release 的区别。
- 补充飞书分支预览能力简介，覆盖 Bot 接入、飞书工具、流式卡片、本地文件分级授权、定时提醒以及上下文 / 工具记忆。
- 新增 QoderWork CN 集成方案文档，说明直连 Gateway API 的签名/加密限制，以及通过 spawn `qodercli` 集成的可行路径。

## v1.6.9 - 2026-05-31

- Fixed desktop log retention so realtime log events and persisted request records keep their full bodies for detail inspection and feedback export.
- Kept the Logs list readable by truncating only the table cell preview to 240 characters while preserving the full message for the detail view.
- 修复桌面日志保留逻辑：实时日志事件和持久化请求记录保留完整正文，方便详情查看和反馈导出。
- 日志列表只在表格预览层截断到 240 字符，详情视图仍展示完整消息。

## v1.6.8 - 2026-05-31

- Hardened Remote API tool calling for Claude Code-style clients: requests that include tools now enable prompt-based tool emulation fallback while still passing through native `tools/tool_choice`.
- Fixed Remote API prompt delivery for emulated tools by sending the full tool contract as the upstream chat message when tool emulation is active, instead of building a prompt that the remote message path ignored.
- Tightened tool instructions for local shell workflows: tool calls should be emitted before explanatory text, `cd` must be combined with the dependent command or replaced by absolute paths, dependent shell commands should not be split across calls, and optional commands such as `tree` should not be assumed available.
- Preserved the default incremental streaming behavior for tool requests; full tool-turn aggregation remains an explicit compatibility mode via `LINGMA_AGGREGATE_TOOL_STREAM=1`.
- Verified the fix with real Claude Code v2.1.158 pointed at a temporary Remote API proxy: the natural request to inspect `/Users/tiancheng/ai-workspace` produced an immediate Bash `tool_use` and completed against the correct directory.
- 加强 Remote API 工具调用兼容：当 Claude Code 这类客户端请求携带 tools 时，代理会启用 prompt tool-emulation 兜底，同时继续透传原生 `tools/tool_choice`。
- 修复 Remote API 工具提示生成后没有真正进入上游消息的问题：启用工具模拟时，完整工具契约会作为上游 chat message 发送。
- 收紧本地 shell 工具提示：需要工具时先输出 tool call；`cd` 必须和后续命令放在同一次调用或改用绝对路径；依赖 shell 命令不能跨调用拆分；不默认假设 `tree` 等可选命令存在。
- 保持 tools 请求默认增量流式输出；如需先内部完成工具轮次再输出最终 `tool_use`，仍通过 `LINGMA_AGGREGATE_TOOL_STREAM=1` 显式开启。
- 已用真实 Claude Code v2.1.158 指向临时 Remote API 代理验证：自然提示检查 `/Users/tiancheng/ai-workspace` 时首轮直接产出 Bash `tool_use`，并基于正确目录结果完成回答。

## v1.6.7 - 2026-05-27

- Added complete log detail inspection in the desktop Logs page, including ID-based lookup so same-second log records no longer open the wrong entry.
- Added full-log copy for filtered results and a single continuous range selection/copy workflow, making feedback collection easier without relying on truncated table text.
- Fixed Logs page layout regressions: long messages now wrap inside the table instead of pushing content off-screen, the clear-selection button stays on one line, and detail timestamps use the same relative date format as the list.
- Synced the Dashboard configuration copy and reduced the Models panel height so the first screen keeps only key configuration and avoids extra wrapping.
- Added the Feishu Bridge artifact workflow registration to main so the branch packaging workflow is tracked with the repository.
- 桌面日志页新增完整日志详情，按日志 ID 精准读取，避免同秒多条日志打开到错误记录。
- 新增筛选结果完整复制和单段连续区间复制，收集反馈日志时不再依赖列表里的截断文本。
- 修复日志页布局问题：长消息在表格内换行，不再撑出右侧内容；“清除选择”保持单行；详情弹窗时间使用与列表一致的相对日期格式。
- 同步首页配置说明文案，并调低 Models 面板高度，让首页只保留关键配置且减少换行。
- 主分支纳入 Feishu Bridge artifact workflow 配置，便于后续分支包打包流程随仓库追踪。

## v1.6.6 - 2026-05-25

- Enabled the desktop WebView inspector in packaged release builds, so installed desktop apps keep the right-click `Inspect Element` menu for UI/style/runtime troubleshooting.
- Fixed QoderCN IPC image requests by using QoderCN's native `qodercn:///agent/file?path=...` image URI scheme while preserving `lingma:///agent/file?path=...` compatibility for legacy Lingma runtimes.
- Removed the ineffective IPC image `contextParams` branch and restored image payloads to the `session/prompt` image item shape that both QoderCN and Lingma consume.
- Verified the full IPC image path with `/Users/tiancheng/Pictures/ik2.jpg` on both QoderCN and Lingma runtimes; both returned correct visual descriptions of the coastal rocks / cloudy seascape.
- 正式 Release 桌面包保留 WebView Inspector，安装后的桌面 App 也可以通过右键 `Inspect Element` 排查 UI 样式和运行时问题。
- 修复 QoderCN IPC 图片请求：连接 QoderCN 时使用原生 `qodercn:///agent/file?path=...` 图片 URI，同时保留旧 Lingma 运行时的 `lingma:///agent/file?path=...` 兼容。
- 移除无效的 IPC 图片 `contextParams` 挂载分支，恢复为 QoderCN 与 Lingma 都实际消费的 `session/prompt` image item 结构。
- 已用 `/Users/tiancheng/Pictures/ik2.jpg` 分别验证 QoderCN 与 Lingma 两条 IPC 图片链路，二者均能正确描述海边礁石 / 阴云海景。

## v1.6.5 - 2026-05-22

- Cached the last successful auto-detected Remote API domain and made it the first candidate on the next launch, avoiding repeated slow retries through stale default or runtime-discovered domains.
- Reduced desktop startup model probing cost: startup now uses a single `/v1/models` path for warmup plus model refresh, uses a short probe when cached models already exist, and keeps the full configured warmup timeout for manual model refresh.
- Persisted the last successful model list in desktop state so the Dashboard can show known models immediately after reopening while the background refresh runs.
- Fixed the Logs table header layout so the header background spans the full log panel width while row content keeps its inner padding.
- 缓存上一次自动探测成功的远端 API 域名，并在下次启动时优先使用，避免每次重新打开都先尝试过期默认域名或错误运行时候选导致探测变慢。
- 优化桌面端启动模型探测：启动阶段改为单一路径完成 warmup 与模型刷新；已有模型缓存时使用短探测；手动“探测模型”仍保留设置页配置的完整 warmup 超时。
- 持久化上一次成功的模型列表，重新打开桌面端时仪表盘可以先展示已知模型，再由后台刷新更新。
- 修复日志页表头布局：表头背景铺满整个日志面板宽度，日志内容行继续保留内边距。

## v1.6.4 - 2026-05-21

- Fixed Remote API endpoint auto-detection for enterprise QoderCN/Lingma environments by reading real runtime request logs under shared-client CLI log directories and prioritizing actual chat/model API URLs over default or marketplace hosts.
- Added startup model-list retry and post-warmup refresh in the desktop app so Windows first launch no longer gets stuck with an empty model cache after an early `/v1/models` race.
- Kept explicit `Remote API domain` settings authoritative: manually configured enterprise domains are not overwritten by automatic runtime candidates.
- Included the mainline polish that refreshes README screenshots, keeps the Requests table headers consistent with the Dashboard (`Time / Method / Path / Model / Status / Duration / Size`), and adds a generic Logs table header (`Time / Source / Level / Message`).
- 修复企业版 QoderCN / Lingma 的远端 API 域名自动探测：现在会读取 shared-client CLI 日志里的真实请求，并优先使用真实 chat/model API 域名，不再被默认域名或 marketplace/download URL 覆盖。
- 桌面端启动时模型列表自动探测增加短重试，并在 warmup 成功后补刷新一次，降低 Windows 首次打开后模型列表为空、需要手动探测的概率。
- 显式填写的“远端 API 域名”仍保持最高优先级，自动探测不会覆盖用户手动配置的企业域名。
- 合入主线 UI 文档整理：刷新 README 桌面截图，请求流表头统一为与仪表盘一致的英文列名，并补齐日志页通用表头。

## v1.6.3 - 2026-05-21

- Not released as standalone assets; changes were folded into `v1.6.4`.
- Hardened Remote API candidate discovery for QoderCN/Lingma enterprise domains and added verified fallback probing for missing `kmodel` / `mmodel` list entries instead of blindly adding unavailable models.
- Added JetBrains Windows runtime/config/log candidates and automatic fallback to the next discovered Remote API domain when the first auto-detected candidate cannot list models.
- Changed Remote fallback behavior so configured fallback models can still be tried during generation even when the upstream model list omits their aliases.
- 未单独发布安装包；相关修复合并进入 `v1.6.4`。
- 加强 QoderCN / Lingma 企业域名候选探测，并且对上游模型列表缺失的 `kmodel` / `mmodel` 做真实可用性探测后再展示，不再盲目补模型。
- 补齐 Windows JetBrains 系 IDE 的运行时、配置和日志候选路径；自动探测到的首个域名无法列模型时，会继续尝试后续候选域名。
- Remote fallback 生成链路不再依赖模型列表是否返回对应 alias，配置了兜底模型时仍会在真实生成失败后按顺序尝试。

## v1.6.2 - 2026-05-21

- Added official Linux CLI release assets for `linux_amd64` and `linux_arm64`, plus Linux Desktop `.deb` / `.rpm` release assets for both `linux_amd64` and `linux_arm64` built from the Wails desktop app with nFPM.
- Added a multi-stage Docker image and tag workflow for GHCR (`ghcr.io/lutiancheng1/lingma-proxy:<tag>` and `latest`) without bundling desktop runtime, Node, browser, or local login caches.
- Added explicit Remote API proxy configuration via `--remote-proxy-url`, `LINGMA_REMOTE_PROXY_URL`, JSON `remote_proxy_url`, and the desktop Settings page. Empty proxy config preserves Go's default `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY` behavior.
- Added Linux-safe desktop defaults: the Linux desktop package exits on window close instead of hiding without a tray restore path, and Linux session shell defaults to `bash`.
- Documented Docker bind-mount and explicit credential-file startup examples, including the container support boundary that IPC is not guaranteed inside Docker.
- 新增 Linux CLI 官方 release 资产：`linux_amd64` 与 `linux_arm64`，并新增基于 Wails 桌面端和 nFPM 打包的 `linux_amd64` / `linux_arm64` Desktop `.deb` / `.rpm` release 资产。
- 新增多阶段 Docker 镜像与 GHCR 发布链路，镜像标签为 `ghcr.io/lutiancheng1/lingma-proxy:<tag>` 和 `latest`，不内置桌面端、Node、浏览器或本机登录缓存。
- 新增显式远端代理配置：`--remote-proxy-url`、`LINGMA_REMOTE_PROXY_URL`、JSON `remote_proxy_url` 和桌面设置页均可配置；留空时保留 Go 默认的 `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY` 行为。
- 新增 Linux 桌面安全默认行为：Linux 桌面端关闭窗口时直接退出，避免无托盘恢复入口；Linux 会话默认 shell 改为 `bash`。
- 文档补充 Docker bind mount 登录态、显式凭据文件和代理示例，并明确 Docker 场景不承诺 IPC 开箱即用。

## v1.6.1 - 2026-05-21

- Fixed Windows QoderCN credential discovery for dashed `%USERPROFILE%\.qoder-cn` layouts, including `shared_client` cache/config/log/socket candidates.
- Reduced noisy Remote API credential errors: the default error now summarizes missing or incompatible QoderCN/Lingma login caches, while `LINGMA_VERBOSE_CREDENTIAL_ERRORS=1` still exposes full candidate paths for diagnostics.
- Added machine-id fallback discovery from `cli/.auth/id` and JetBrains Lingma `Generated uuid:` log lines, covering IntelliJ IDEA plugin installs that have `cache/user` but no `cache/id`.
- Verified JetBrains Tongyi Lingma plugin compatibility on macOS: Remote API and IPC WebSocket both passed model list, Chat Completions, Responses, and Anthropic Messages.
- Documented the JetBrains plugin support boundary and updated QoderCN/Lingma cache path notes in README and architecture docs.
- 修复 Windows QoderCN 使用 `%USERPROFILE%\.qoder-cn` 目录时的登录态发现，补齐 `shared_client` 下的 cache/config/log/socket 候选路径。
- 精简远端 API 登录态错误：默认只提示未找到或缓存格式不兼容；需要完整路径时可设置 `LINGMA_VERBOSE_CREDENTIAL_ERRORS=1` 重新诊断。
- 增加 `cli/.auth/id` 与 JetBrains Lingma 日志 `Generated uuid:` 的 machine-id 兜底解析，覆盖 IntelliJ IDEA 插件只有 `cache/user`、没有 `cache/id` 的安装形态。
- 已在 macOS 实测 JetBrains 通义灵码插件：Remote API 与 IPC WebSocket 的模型列表、Chat Completions、Responses、Anthropic Messages 均通过。
- 文档补充 JetBrains 插件支持边界，并更新 QoderCN/Lingma 缓存路径说明。

## v1.6.0 - 2026-05-20

- Added QoderCN runtime compatibility for Remote API credential discovery and IPC transport discovery, including QoderCN shared-client cache paths, macOS socket/WebSocket discovery, and QoderCN-first runtime selection when both QoderCN and Lingma runtimes are installed.
- Added dual Lingma / QoderCN desktop branding, QoderCN icon support, and updated user-facing Settings, Models, diagnostics, and runtime-copy text to describe the shared Lingma / QoderCN support boundary.
- Wired the HTTP `/version` endpoint into the repository-level `VERSION` source so API diagnostics now return the real release version instead of a service-name placeholder.
- Documented the runtime compatibility matrix: QoderCN desktop app is fully verified on macOS; QoderCN plus `alibaba-cloud.tongyi-lingma` still prefers QoderCN; VS Code extension-only mode is partial because it does not expose the full `session/new` IPC generation path.
- Verified the full OpenAI / Anthropic endpoint matrix in QoderCN-only and QoderCN-plus-VS-Code-extension coexistence modes, including Chat Completions, Responses, Anthropic Messages, debug requests, access logs, and compatibility aliases.
- Kept repository, module, binary, and config-path naming stable for this release; QoderCN support is introduced as a compatibility expansion rather than a breaking product rename.
- 新增 QoderCN 运行时兼容：远端 API 登录态发现和 IPC 传输探测都支持 QoderCN SharedClientCache、macOS socket/WebSocket，并在 QoderCN 与 Lingma 同时安装时优先选择 QoderCN。
- 桌面端品牌位改为 Lingma / QoderCN 双图标共存，新增 QoderCN 图标支持，并统一设置页、模型页、诊断和运行时文案，明确 Lingma / QoderCN 共享支持边界。
- HTTP `/version` 接入根级 `VERSION` 单一来源，诊断接口现在返回真实发布版本，不再返回服务名占位值。
- 文档补充运行环境兼容矩阵：macOS QoderCN 桌面端已完整验证；QoderCN 与 `alibaba-cloud.tongyi-lingma` 共存时优先 QoderCN；单独 VS Code 扩展模式为部分支持，因为缺少完整的 `session/new` IPC 生成路径。
- 完整验证 QoderCN-only 与 QoderCN + VS Code 扩展共存两种场景下的 OpenAI / Anthropic 接口矩阵，覆盖 Chat Completions、Responses、Anthropic Messages、请求调试、访问日志与兼容别名。
- 本版本保持仓库、Go module、二进制名和配置路径不变；QoderCN 作为兼容能力扩展进入 `1.6.0`，不做破坏性改名。

## v1.5.4 - 2026-05-19

- Fixed desktop model discovery timeout handling so manual model refresh now honors the configured warmup timeout instead of failing after a stale hard-coded 5-second path.
- Removed the extra low-level timeout clamp from remote model listing so the warmup / refresh timeout configured in desktop settings can propagate end-to-end.
- Verified the hotfix build line on top of `v1.5.3`, keeping the packaged desktop release flow intact.
- 修复桌面端模型探测超时链路：手动“刷新模型”现在真正遵循“探测超时秒数”配置，不再走遗留的 5 秒硬编码超时。
- 移除底层模型列表请求的额外固定超时截断，确保设置页里的 warmup / 探测超时能够端到端生效。
- 基于 `v1.5.3` 完成热修验证，桌面端打包和发布链路保持不变。

## v1.5.3 - 2026-05-18

- Replaced fragile native `window.confirm` usage with a shared in-app confirmation dialog for destructive actions and unified the quit-confirm flow between the title-bar power button and the menu `Cmd/Ctrl+Q` path.
- Split debug inspection endpoints so `/debug/requests` returns request inspection records and `/debug/access-logs` returns HTTP access-log summaries; `/debug/logs` and `/api/logs` remain compatibility aliases with explicit access-log semantics.
- Moved the desktop app version to a single repository source via [VERSION](./VERSION), added `scripts/sync-version.sh` and `scripts/check-version-sync.sh`, and added CI drift detection for versioned release-facing files.
- Removed stale desktop dashboard state/quit branches that were no longer wired into the UI, reducing dead logic around health probes and legacy quit confirmation.
- Rebuilt and validated the packaged desktop line as `1.5.3`.
- 把原生 `window.confirm` 替换为统一的应用内确认弹层，请求流清空、日志清空以及顶部电源按钮/菜单 `Cmd+Q` 现在都走同一套确认交互。
- 拆分调试接口语义：`/debug/requests` 只返回请求检查记录，`/debug/access-logs` 返回 HTTP 访问日志摘要；`/debug/logs` 和 `/api/logs` 保留为兼容别名，但语义已经明确为 access log。
- 版本号改为仓库单一来源：新增根级 [VERSION](./VERSION)、`scripts/sync-version.sh`、`scripts/check-version-sync.sh`，并增加 CI 漂移校验，避免 `wails.json`、README、CHANGELOG 再各自手工维护。
- 清理桌面端 Dashboard 中未接线的 health / quit 旧状态机和方法，减少后续在旧分支上再踩回归的概率。
- 桌面端正式版本线提升到 `1.5.3` 并完成本地重建验证。

## v1.5.2 - 2026-05-18

- Tightened desktop-side request/log rendering to keep only summaries in hot UI state and load full request or log bodies on demand.
- Reduced dashboard refresh pressure further by polling lightweight request summaries instead of full request payloads.
- Added in-panel `Cmd/Ctrl+F` search for desktop request/response detail viewers, including scoped search boxes, highlighted matches, and next/previous navigation inside the active content pane.
- Fixed desktop request-stream selection edge cases: same-second requests now use stable UUIDs, Dashboard-to-Requests first-click jump no longer loses selection, and request rows keep a stable “has body / no body” summary to avoid layout jitter.
- Corrected desktop and README model metadata copy: `Qwen3-Coder` now uses a conservative `256k` label, while `Qwen3.6-Plus` and `Qwen3-Thinking` are documented as `1M` and `Qwen3-Max` as `256k` based on the latest verified Bailian-side metadata.
- Bumped the local desktop validation line to `1.5.2`.
- 请求流和日志页进一步收紧为“摘要列表 + 详情按需加载”，避免前端热路径长期持有完整正文。
- 仪表盘继续降载，轮询时优先拉取轻量请求摘要而不是完整请求体。
- 请求内容 / 响应内容区域新增 `Cmd/Ctrl+F` 局部搜索，支持右上角搜索框、命中高亮、上下跳转，并且只作用于当前激活的内容面板。
- 修复请求流选中与跳转细节：同秒请求改用 UUID 防止多条同时高亮；首页最近请求首次跳转到请求流时不再丢失选中；列表稳定保留“包含请求体 / 无请求体”摘要，避免点击后行高抖动。
- 修正文案：模型上下文单位统一为 `256k / 1M` 口径，`Qwen3-Coder` 为保守的 `256k`，`Qwen3.6-Plus`、`Qwen3-Thinking` 为 `1M`，`Qwen3-Max` 为 `256k`。
- 本地桌面端候选版本线提升到 `1.5.2`。

## v1.5.1 - 2026-05-15

- Clarified the Remote API reasoning boundary: the proxy forwards `thinking` / `reasoning` intent, but the current upstream remote SSE does not expose a separate structured reasoning block. This should not be interpreted as “the model did not reason internally”.
- Added a unified IPC reasoning compatibility matrix for Claude Code, Hermes CLI, and Codex CLI, using the same fixed complex probe and explicitly separating protocol-layer capability from client-side rendering.
- Documented per-model IPC reasoning behavior across `Auto`, `Kimi-K2.6`, `MiniMax-M2.7`, `Qwen3-Coder`, `Qwen3-Max`, `Qwen3-Thinking`, and `Qwen3.6-Plus`.
- Confirmed the current safest cross-client IPC recommendation for visible reasoning panels is `Qwen3-Thinking`.
- Rebuilt the desktop app line to `1.5.1` for the next packaged release.
- 收紧 Remote API 模式的 reasoning 文案边界：代理会透传 `thinking` / `reasoning` 请求意图，但当前上游远端 SSE 不会返回独立的结构化 reasoning block；这不应被误解成“模型没有进行内部推理”。
- 增加 Claude Code、Hermes CLI、Codex CLI 三客户端统一的 IPC 思考兼容矩阵，统一使用同一条复杂固定探针，并明确区分“协议层能力”和“客户端展示层行为”。
- 文档化 `Auto`、`Kimi-K2.6`、`MiniMax-M2.7`、`Qwen3-Coder`、`Qwen3-Max`、`Qwen3-Thinking`、`Qwen3.6-Plus` 的逐模型 IPC 思考表现。
- 当前最稳的三客户端统一 IPC 思考推荐模型明确为 `Qwen3-Thinking`。
- 桌面端版本线提升到 `1.5.1`，用于本轮正式打包发布。

## v1.5.0 - 2026-05-14

- Added stable OpenAI Responses API compatibility for Codex CLI, including `/v1/responses` and `/api/v1/responses` streaming/non-streaming support.
- Fixed Codex CLI multi-step tool workflows so project-structure inspection, command execution, file edits, and unified diff responses now complete through the proxy instead of retrying with 502 errors.
- Fixed the Remote API image-context branch so image-bearing Codex requests no longer lose tool emulation after IPC image extraction.
- Verified Codex CLI image input, image + tool follow-up, multi-step tool use, and file-edit + diff flows against Brew-installed `codex-cli 0.130.0`.
- Verified the installed desktop app line `v1.5.0` on `http://127.0.0.1:8095/v1`, including retry recovery after stopping and reopening the desktop app during Codex CLI retries.
- Bumped the desktop app line to `1.5.0` for the next packaged local verification build.
- 增加 OpenAI Responses API 兼容层，补齐 `/v1/responses` 和 `/api/v1/responses` 的流式 / 非流式支持，满足 Codex CLI 接入要求。
- 修复 Codex CLI 多步工具工作流：项目结构读取、命令执行、文件修改和 unified diff 返回现在都能通过代理稳定完成，不再因为事件序列不完整而反复重试 502。
- 修复 Remote API 图片上下文分叉在 IPC 提取图片后丢失 tool-emulation 的问题，带图请求可以继续走后续工具调用。
- 完整验证 Brew 安装版 `codex-cli 0.130.0`：纯文本、图片输入、图片 + 工具后续调用、多步工具调用、文件修改 + diff 全部通过。
- 进一步基于已安装桌面端 `v1.5.0` 和 `http://127.0.0.1:8095/v1` 做回归，验证桌面端重启期间 Codex CLI 的重试恢复链路也可用。
- 桌面端版本线提升到 `1.5.0`，作为下一轮本地打包验证基线。

## v1.4.15-fix1 - 2026-05-13

- Added a dedicated desktop warmup-timeout setting for startup/model-detection flows. The default is now 30 seconds, independent from the main per-request timeout.
- Added `scripts/rebuild-local-app.sh` as the standard local macOS desktop rebuild flow: package -> stop old app -> replace `/Applications` -> reopen.
- Removed the accidentally tracked `lingma-ipc-proxy.macos.json` machine-local config from the repository and ignored it for future commits.
- Ignored the local `.playwright-mcp/` workspace to keep browser-testing artifacts out of Git.
- Clarified license scope and model-availability disclaimers in the README: screenshots and recommended models reflect the maintainer's enterprise Lingma environment and may differ across personal, business, or other enterprise tenants.
- 增加桌面端单独的探测超时秒数配置，默认 30 秒，仅作用于启动代理和手动探测模型，不再与正式请求超时混用。
- 增加 `scripts/rebuild-local-app.sh` 本地标准重建脚本，固定执行“打包 -> 停旧进程 -> 覆盖 `/Applications` -> 重新打开”。
- 删除误提交的 `lingma-ipc-proxy.macos.json` 本机配置文件，并加入忽略规则，避免个人开发机配置继续进入仓库。
- 忽略本地 `.playwright-mcp/` 目录，避免浏览器测试临时目录进入 Git。
- 补充许可证和模型可用性说明：README 中已明确当前截图和推荐模型来自维护者企业版 Lingma 环境，不代表个人账号、商业账号或其他企业租户一定拥有相同模型集合。

## v1.4.15 - 2026-05-13

- Added desktop request-detail jump flow: clicking a recent request on the Dashboard now opens the Requests page, scrolls to the matching record, and expands its full request/response details after data loads.
- Added smarter desktop request timestamps: request tables now show `今天` / `昨天` / `MM/DD HH:mm:ss` instead of time-only values, making cross-day debugging easier.
- Added backward-compatible timestamp recovery for legacy desktop request history that only stored `HH:mm:ss`; if old entries still look wrong after migration, clear request history once and all newly recorded entries will use full timestamps.
- Added a desktop feedback-package export workflow. Users can choose a time range and generate a redacted local ZIP bundle for issue reporting, including app logs, request logs, config summary, environment summary, and detection info without bundling raw credentials.
- Added a dedicated desktop warmup-timeout setting for startup/model-detection flows. The default is now 30 seconds, independent from the main per-request timeout.
- Added `scripts/rebuild-local-app.sh` as the standard local macOS desktop rebuild flow: package -> stop old app -> replace `/Applications` -> reopen.
- Removed the accidentally tracked `lingma-ipc-proxy.macos.json` machine-local config from the repository and ignored it for future commits.
- Clarified license scope and model-availability disclaimers in the README: screenshots and recommended models reflect the maintainer's enterprise Lingma environment and may differ across personal, business, or other enterprise tenants.
- Refined Dashboard health metrics with explicit `ms` / `s` / `min` units, restored `Avg / P50 / P95 / Max` labels, and hover explanations for each latency statistic.
- 增加桌面端请求详情跳转能力：点击首页最近请求可直接打开请求流页面，自动滚动并展开对应记录，减少手动查找路径。
- 增加桌面端请求时间智能格式化：请求列表改为显示“今天 / 昨天 / 月日+时间”，跨天排查时不再只有裸时间。
- 增加旧桌面请求历史的时间兼容修复：对只保存 `HH:mm:ss` 的旧记录做回填；如果历史记录迁移后仍不准确，清空一次请求记录，后续新记录会完整保存时间戳并稳定显示日期。
- 增加桌面端“反馈日志包导出”功能：用户可选择时间范围，一键生成本地脱敏 ZIP 反馈包，包含应用日志、请求日志、配置摘要、运行环境与探测信息，默认不打包明文登录态和无限长原始请求体。
- 增加桌面端单独的探测超时秒数配置，默认 30 秒，仅作用于启动代理和手动探测模型，不再与正式请求超时混用。
- 增加 `scripts/rebuild-local-app.sh` 本地标准重建脚本，固定执行“打包 -> 停旧进程 -> 覆盖 `/Applications` -> 重新打开”，避免桌面端旧进程残留导致覆盖不彻底。
- 删除误提交的 `lingma-ipc-proxy.macos.json` 本机配置文件，并加入忽略规则，避免个人开发机配置继续进入仓库。
- 补充许可证和模型可用性说明：README 中已明确当前截图和推荐模型来自维护者企业版 Lingma 环境，不代表个人账号、商业账号或其他企业租户一定拥有相同模型集合。
- 优化首页健康指标显示：延迟数值改为明确的 `ms / s / min` 单位，恢复 `Avg / P50 / P95 / Max` 标签，并提供悬浮解释说明。

## v1.4.13 - 2026-05-12

- Fixed desktop Dashboard token statistics when third-party clients return flat token fields such as `prompt_tokens`, `completion_tokens`, and `total_tokens` without wrapping them inside a `usage` object.
- 修复桌面端首页 Token 统计在第三方客户端返回平铺 token 字段时显示为 0 的问题；现在即使没有 `usage` 包裹，也会正确累计 `prompt_tokens`、`completion_tokens` 和 `total_tokens`。
- Added desktop regression coverage for standard usage-wrapped responses, flat token responses, and SSE `data:` events carrying flat token fields.
- 增加桌面端回归测试，覆盖标准 `usage` 结构、平铺 token 结构，以及 SSE `data:` 事件中的平铺 token 字段，避免后续兼容再次回退。

## v1.4.12 - 2026-05-08

- Fixed OpenClaw-style image requests where the prompt is sent as a short OpenAI `system` message and the user message contains only `image_url`.
- Added regression coverage for image-only user turns with prompt fallback from short system instructions.
- Verified Hermes CLI `--image`, OpenClaw `infer image describe --file`, and OpenClaw agent sandbox image-marker flows through Lingma Proxy.
- Updated the image compatibility documentation with the tested Hermes/OpenClaw behavior and the OpenClaw sandbox file-delivery limitation.

## v1.4.11 - 2026-05-08

- Fixed Claude Code image paste requests in Remote API mode when the request also includes tools and long conversation history.
- Remote image + tools requests now extract image context through IPC using only the latest image-bearing user turn, preventing stale project context from making the model answer as if it cannot see the image.
- Added regression coverage for compact image-context extraction while preserving normal Remote native tool handling.
- Documented the tested image compatibility matrix for OpenAI image URLs, Anthropic image blocks, Claude Code pasted images, and expected Hermes / OpenClaw compatibility boundaries.

## v1.4.10 - 2026-05-08

- Fixed a streaming regression introduced in v1.4.9: requests with `tools` now stream incrementally by default instead of being aggregated until the full response is complete.
- Kept `LINGMA_AGGREGATE_TOOL_STREAM=1` as an explicit compatibility switch for clients that need full aggregation before tool-call emission.
- Added regression coverage for tool-stream aggregation opt-in behavior.
- Verified OpenAI and Anthropic streaming endpoints with tool schemas return incremental text deltas.
- Added an IPC setup guard for image requests: if the Lingma app/plugin has been fully exited and `session/new` no longer responds, the proxy now fails fast with a clear reopen-Lingma hint instead of hanging until the client times out.

## v1.4.9 - 2026-05-07

- Added Remote-mode image routing: image requests now use the proven Lingma IPC image pipeline instead of sending local/data URLs directly to the remote chat endpoint.
- Added mixed image + tool handling: the proxy extracts image context through IPC, then returns to Remote API native tool calling so clients still receive proper `tool_calls` / `tool_use`.
- Fixed multi-turn image follow-ups by reusing the most recent user image from request history when the latest user turn says things like "continue based on the previous image".
- Improved Remote API tool compatibility by forwarding structured messages, tool definitions, tool choice, and native remote tool-call deltas instead of prompt-emulating tools in Remote mode.
- Added regression tests for remote structured tools, image routing, image-context injection, and previous-turn image reuse.
- Verified the production desktop app launch path from `/Applications/Lingma Proxy.app`, including pure image, multi-turn image, and image + forced tool-call requests.

## v1.4.8 - 2026-05-06

- Fixed Remote API base URL auto-detection so Lingma OSS/static asset hosts are rejected and cannot be used as API endpoints.
- Improved Remote API model-list 404 errors with a clear hint to manually set the official or enterprise remote API domain.
- Restored desktop input editing shortcuts by using the native Wails edit menu, fixing copy, paste, cut, undo, redo, and select-all in app input fields.
- Added regression tests for Windows/Lingma log URL parsing, missing leading `h` repair, and OSS-host rejection.

## v1.4.7 - 2026-05-06

- Renamed user-facing product, desktop app, release assets, and documentation from Lingma IPC Proxy to Lingma Proxy.
- Clarified that Remote API mode is the recommended default and that only IPC plugin mode is based on the `coolxll/lingma-ipc-proxy` protocol discovery.
- Added `lingma-proxy.json` and `~/.config/lingma-proxy/config.json` config lookup/write paths while keeping legacy `lingma-ipc-proxy` config fallback.
- Added a desktop top-bar force quit button that stops the proxy and exits the app on macOS and Windows.
- Added Anthropic `/v1/messages/count_tokens` compatibility for Claude Code v2.1.129+.
- Reduced prompt-emulated tool loops by allowing final answers after tool results and dropping tool calls with missing required arguments.
- Prevented hosted Anthropic `web_search` from being short-circuited again after a `tool_result` follow-up.
- Changed the default proxy request timeout to `0`, meaning no proxy-level per-request deadline. Positive timeout values still enable timeout-triggered remote fallback.

## v1.4.6 - 2026-05-06

- Added the VS Code Lingma plugin shared cache directory `~/.lingma/vscode/sharedClientCache` to remote credential auto-detection.
- This fixes Windows setups where Lingma is installed through the VS Code extension and stores `cache/user` plus `cache/id` under the plugin shared client cache.

## v1.4.5 - 2026-05-06

- Improved Windows remote credential detection for Lingma App installations.
- Remote API mode now checks `cache/user` before machine-id lookup so missing-login errors are more accurate.
- Expanded machine-id discovery to recursive Lingma app logs and VS Code Lingma plugin logs instead of only `logs/lingma.log`.
- Added support for additional machine-id log formats such as `machine_id`, `machineId`, and JSON-style fields.

## v1.4.4 - 2026-05-05

- Enabled real SSE streaming for OpenAI `/v1/chat/completions` and Anthropic `/v1/messages` requests that include tools.
- Added a tool-stream filter so normal text can stream immediately while prompt-emulated action blocks are buffered and emitted as proper `tool_calls` / `tool_use` events at the end.
- Added `LINGMA_AGGREGATE_TOOL_STREAM=1` as a compatibility switch to restore the previous aggregate output behavior for tool requests.
- Tightened tool-emulation instructions so conceptual chat and explanation requests do not trigger unnecessary terminal/tool calls.
- Added tests for hosted Anthropic web search handling, tool-stream filtering, and updated tool prompt guidance.

## v1.4.3 - 2026-04-30

- Added remote API timeout fallback with a configurable model order. The default order is Kimi-K2.6, MiniMax-M2.7, Qwen3-Coder, Qwen3.6-Plus, Qwen3-Max, and Qwen3-Thinking.
- Fallback only runs before any streaming bytes are sent and only uses models returned by the active `/v1/models` response.
- Changed the default request timeout from 120 seconds to 300 seconds.
- Added a desktop Settings switch and fallback model list editor.
- Added persistent desktop app state for request history, app logs, and cumulative token usage.
- Added a Dashboard token usage card and model-list specification chips for context window and capability summaries.
- Added model display to the desktop request stream table and model-aware request search.
- Fixed Dashboard "recent model" tracking so health/model-list requests no longer override the last real chat model.
- Updated architecture documentation to cover the IPC and Remote API dual-backend design.
- Disabled desktop Inspector and default context menu in production builds; local development can opt in with `LINGMA_DESKTOP_DEBUG=1`.

## v1.4.2 - 2026-04-30

- Default backend changed to remote API mode for new CLI and desktop configurations.
- Default model changed to `kmodel` (`Kimi-K2.6` in Lingma remote model list).
- Removed the proxy-injected fake `Auto` model in remote mode so the model list only shows models returned by Lingma.
- Fixed Dashboard recent requests showing `MiniMax-M2.7` for model discovery and health/debug requests that do not contain a model field.
- Added request record model and payload size fields for the desktop app request table.
- Updated Dashboard transport display to show `Remote API` when remote backend is active.
- Updated Hermes local config to use Lingma Proxy with `kmodel` and remote model IDs.
- Updated README / README.zh-CN for remote-first mode, Kimi recommendation, package selection, protocol support, and debug/log endpoints.

## v1.4.1 - 2026-04-30

- Improved remote enterprise endpoint detection from Lingma logs.
- Added support for showing detected remote base URL and credential source in desktop Settings.
- Added macOS DMG packaging in GitHub Actions.

## v1.4.0 - 2026-04-30

- Added experimental remote API backend alongside the original IPC plugin backend.
- Added remote credential import from local Lingma login cache or explicit credential files.
- Added OpenAI / Anthropic compatible routing over the remote backend.
- Added request and log debug endpoints for troubleshooting.

## 发布计划（自 README 移入）

### 本地发布候选流程

对于 macOS 上的本地验证构建，始终使用标准脚本而不是手动退出/替换应用：

```bash
./scripts/rebuild-local-app.sh
```

该脚本执行所需序列：

1. 构建桌面应用
2. 对已安装的应用发出 macOS 双重退出序列
3. 替换 `/Applications/Lingma Proxy.app`
4. 重新打开已安装的应用

推荐的本地发布候选清单：

1. `go test ./...`
2. `npm run build --prefix desktop/frontend`
3. `./scripts/rebuild-local-app.sh`
4. 验证 `/Applications/Lingma Proxy.app` 显示预期版本
5. 运行关键桌面工作流（仪表板、请求、模型、设置、日志、反馈导出）
6. 针对 `http://127.0.0.1:8095/v1` 运行已验证的 Codex CLI 冒烟套件

### GitHub 发布流程

GitHub 发布工作流由以下触发：

- 推送标签如 `v1.5.2`
- 使用标签输入手动运行 `Release` 工作流

推荐的远程发布清单：

1. 更新 [VERSION](./VERSION)
2. 为同一版本在 [CHANGELOG.md](./CHANGELOG.md) 中添加专门的 `## vX.Y.Z - YYYY-MM-DD` 条目
3. 运行 `./scripts/release-check.sh`
4. 审查生成的 diff 并提交
5. 将发布提交推送到 `main`
6. 从 `VERSION` 创建并推送发布标签
    `VERSION=$(cat VERSION)`
    `git tag "v$VERSION" && git push origin main "v$VERSION"`
7. 等待 GitHub Actions 构建 CLI + 桌面资产
8. 在 Release 页面验证 DMG / ZIP / Windows 包和 SHA256 文件

`./scripts/release-check.sh` 按顺序运行标准本地发布门控：

1. `./scripts/sync-version.sh`
2. `./scripts/check-version-sync.sh`
3. `./scripts/check-release-notes.sh`
4. `npm run build --prefix desktop/frontend`
5. `go test ./...`
6. `go build -o lingma-ipc-proxy ./cmd/lingma-ipc-proxy`
7. macOS 上 `./scripts/rebuild-local-app.sh`

当您只需要代码级门控而不重新构建已安装的桌面应用时，使用 `./scripts/release-check.sh --skip-rebuild-local-app`。

`./scripts/rebuild-local-app.sh` 和发布工作流使用 Wails `-devtools` 和 `main.devtoolsBuild=true` 构建桌面包，因此已安装包保留右键 `Inspect Element` 菜单。仅当此调试菜单应禁用的本地重新构建时设置 `ENABLE_DEVTOOLS=0`。

版本维护是脚本驱动的，发布门控现在是脚本检查的，但发布仍然是手动操作：您选择何时更新 `VERSION`、何时推送发布提交以及何时推送标签。

如果您需要临时打包标签而不更改应用的内部版本行，请使用后缀标签如 `v1.4.15-fix1`。GitHub 工作流仍将打包最新代码，因为工作流匹配 `v*`。

### 建议的发布摘要模板

将以下内容用作下一个主线的 GitHub Release body 草稿：

- 通过使用 QoderCN 原生 `qodercn:///agent/file?path=...` URI 方案修复了 QoderCN IPC 图像输入，同时保持对旧版 Lingma 运行时的 `lingma:///...` 兼容性。
- 使用 `/Users/tiancheng/Pictures/ik2.jpg` 验证了 QoderCN IPC 图像路径；模型正确描述了海岸岩石和波浪，QoderCN 日志报告 `image detect success` / `upload image success`，没有 `invalid uri`。
- 在打包的桌面发布和本地构建中保留了 WebView 检查器可用性，因此可以使用右键 `Inspect Element` 来调试已安装的 UI/样式/运行时问题。
- 保留了正常发布门控：版本同步、发布说明检查、Go 测试、前端构建和打标签前的本地桌面重新构建。

