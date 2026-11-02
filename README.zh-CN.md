# Lingma Proxy

Lingma Proxy 将通义灵码 / QoderCN 暴露为标准的 **OpenAI 兼容**和**Anthropic 兼容**HTTP API。它可以使用推荐的远程 API 后端或本地 IDE IPC 通道，并提供适用于 macOS、Windows 和 Linux 的 CLI 代理服务，以及适用于 macOS、Windows 和 Linux 的桌面应用。

## Windows / Ubuntu 20.04 维护版本

此检出直接跟踪完整的应用程序源代码。使用 PowerShell 构建：

```powershell
.\scripts\build-all.ps1                    # Windows EXE + Ubuntu 20.04 DEB
.\scripts\build-all.ps1 -Target Windows    # 仅 Windows
.\scripts\build-all.ps1 -Target Linux      # 通过 WSL 的 Ubuntu 20.04
```

入口点会下载经过校验和验证的 Go 1.23.6 和 Node 20.20.2 到 `cache/toolchain`，并安装固定版本的 Wails CLI。Linux 构建需要一个现有的 WSL 发行版（默认为 `Ubuntu-24.04`，可通过 `-Distro` 选择），并准备一个隔离的 Focal rootfs。原生 Focal 构建使用 `scripts/build-ubuntu2004-gui.sh`。GUI 保留 DevTools 并链接 WebKitGTK 4.0 和传统 AppIndicator。完整构建发布一个 Windows EXE 和一个 Linux DEB 到 `dist`；中间材料保留在 `cache` 中。`-SkipFrontend` 重用之前构建的资源。使用 `sudo apt install --fix-broken ./dist/lingma-proxy-desktop-ubuntu20.04_1.6.18_amd64.deb` 安装 DEB。

关闭桌面窗口会保持代理继续服务；使用托盘恢复或显式退出。没有托盘主机的 Linux 最小化到任务栏。登录自动启动是单独的用户设置。设置暴露默认模型、并发数（1–16）、远程重试次数（0–10）、退避和工具流兼容性。显式的零/假设置会在重启和服务器包导出后保留。不需要额外的系统服务。

默认优先读取新版 Qoder CN 工作台的 `auth.v1.dat`，通过 OpenAPI 换取并缓存 JobToken，再以 COSY 签名直连模型网关。Windows 使用当前用户的 DPAPI/AES-GCM；Linux 支持 Chromium v10 基础存储和 v11 Secret Service，需安装 `python3`、`libsecret-tools` 并解锁同一桌面会话的钥匙环。其他钥匙环及 macOS 可使用导出的便携凭据。导出保留企业认证上下文和刷新凭据，支持无桌面 Linux 部署；便携凭据刷新后会保存轮换结果。完整模型目录保留上游 `enabled` 状态，模型存在不代表当前账号额度或策略允许调用。

GUI 和控制台共享由 `LINGMA_PROXY_CONFIG` 选择的配置文件；否则重用现有配置，默认保存路径为 `~/.config/lingma-proxy/config.json`。显式桌面配置文件具有单独的实例锁和 `<config>.state.json` 缓存。对于与现有 8095 实例并行的验证，使用端口 8096 和单独的配置文件。协议契约和客户端限制见 [usage-reporting.md](docs/usage-reporting.md)。构建前端后运行 `go test ./...` 和 `go vet ./...`；Linux 还需要 GTK/WebKit/AppIndicator 开发包和 `-tags legacy_appindicator`。


## 个人使用控制

- **诊断**检查凭据和模型目录，无需生成。单独的少量生成按钮消耗账户配额。请求详情显示请求 ID、队列时间、首次上游活动、重试和实际模型选择。
- **访问**默认为回环。非回环监听器需要 `api_key`（或 `LINGMA_PROXY_API_KEY`）。通过 `Authorization: Bearer <key>` 或 `x-api-key` 发送它。当配置时，调试端点需要 `admin_key`；否则它们仅限于经过身份验证的回环访问。`allowed_origins` 接受明确的浏览器来源，从不使用 `*`。导出的服务器包在 `ACCESS_KEY.txt` 中包含新的客户端密钥。
- **日志**默认为 `log_mode: "raw"`，完整保存成功与失败的原始正文，不脱敏、不设单条长度上限；旧 `errors` / `full` 自动迁移为 `raw`，仍可手动选择 `metadata`。默认 16 MiB 历史预算和七天保留期，超出时淘汰旧记录（最新一条即使超预算也保留）；反馈包可选原始或脱敏导出。鉴权头与登录凭据文件不记录。历史过期不会重置累积使用情况；每日/模型趋势仅覆盖保留的推理记录。大型请求体默认限制为 32 MiB。
- **客户端设置**预览并合并 Claude Code、Codex CLI 和 Continue 配置，仅在点击应用后生效。原始备份与客户端配置一起备份；拒绝后续更改后的陈旧预览和还原。Codex 添加 `lingma_proxy` 配置文件：运行 `codex --profile lingma_proxy`。现有默认值保持不变。TOML/YAML 注释在备份中保留，不在重新生成的配置中。
- **功能**描述实际的适配器路径。当前工具请求使用原生工具调用与 prompt/action 修复；Remote 图片通过 HTTP 直传，需模型支持视觉；不强制执行严格的 JSON Schema。功能标签不是每模型生成测试结果。不虚构未知的账户余额和费用。
- 可选的 `model_aliases` 映射稳定客户端名称到上游 ID，例如 `{"coding":"kmodel"}`。在设置中配置它们。

## 模型可用性免责声明

模型可用性对每个 Lingma 用户并不相同。

- 本仓库中的屏幕截图、推荐和示例反映了维护者当前的企业 Lingma 环境。
- 这**不**意味着个人账户、其他商业账户或其他企业租户会看到相同的目录。
- 实际模型可用性取决于 Lingma 账户类型、企业租户、远程 API 域、区域、产品计划和服务器端权限。
- Lingma Proxy 通常不会发明这些模型，也不会静默地从 `/v1/models` 中删除它们；列表主要反映活动的 Lingma 后端实际返回的内容。

代理现在支持两种后端模式：

- **远程 API 模式（默认，推荐）**：导入本地 Lingma / QoderCN 登录缓存或显式凭据文件，并直接调用远程 API。这最接近正常托管 API 的行为，避免 IDE/插件会话和环境限制，目前是 Claude Code / Hermes 风格 agent 的最佳模式。
- **IPC 模式**：通过 WebSocket / Named Pipe 连接到本地 Lingma / QoderCN 运行时。这使行为最接近本地 IDE 运行时，但它可能继承 IDE 会话生命周期、本地运行时状态和环境约束，因此主要是兼容性回退。

## 运行时兼容性

当前 macOS 验证状态如下：

对于完整的 Chat / Responses / Anthropic Messages 体验，请保持 QoderCN 桌面应用或支持的通义灵码桌面/旧版 Lingma 运行时运行。VS Code 扩展 `alibaba-cloud.tongyi-lingma` 本身不足以进行完整的 IPC 生成，因为它不暴露此代理使用的 `session/new` RPC。

| 运行时 | 远程 API | IPC WebSocket / Pipe | 状态 |
| --- | --- | --- | --- |
| 仅 QoderCN 桌面应用 | 已验证 | macOS WebSocket 上已验证 | 完整的 OpenAI / Anthropic 端点矩阵已通过。 |
| QoderCN 桌面应用 + `alibaba-cloud.tongyi-lingma` VS Code 扩展 | 已验证 | 已验证；自动检测优先选择 QoderCN | 完整的端点矩阵已通过。 |
| IntelliJ IDEA 中的 JetBrains Tongyi Lingma 插件 | 已验证 | macOS WebSocket 上已验证 | 使用 `~/.lingma`；模型列表、Chat Completions、Responses 和 Anthropic Messages 已通过。 |
| 通义灵码桌面应用/旧版 Lingma 运行时 | 作为回退支持 | 作为回退支持 | 为现有用户保留。 |
| 仅 `alibaba-cloud.tongyi-lingma` VS Code 扩展 | 远程缓存可能可用 | 部分可用 | 模型发现有效，但此扩展运行时不支持用于完整 Chat/Responses/Messages 生成的 `session/new` RPC。 |
| Windows QoderCN | 预期 | Windows 机器上尚未验证 | Named Pipe 兼容性仍需要在 Windows 真实机器或 VM 上验证。 |

自动检测优先选择 QoderCN 运行时文件，然后回退到 Lingma 运行时文件。在本地共存测试中，QoderCN 暴露了 `37109`，VS Code Lingma 扩展暴露了 `36510`，代理选择了 QoderCN。

## 运行时要求和推理边界

- 对于 Claude Code、Codex CLI、Hermes Agent、CodeBuddy 和类似客户端，代理进程必须在请求飞行期间保持运行。如果在流式响应期间手动退出桌面应用或 CLI 代理，当前请求必须由客户端重试。
- **远程 API 模式**仅转发推理/思考意图。模型仍可能执行内部推理，但当前上游远程 Lingma SSE 不暴露单独的结构化思考/推理块，因此代理无法转发且不虚构它。
- **IPC 插件模式**可以在客户端请求推理且上游 IPC 会话实际发出思维块时，转发 Lingma IDE 的原生独立思考流。在本地真实客户端验证中，一旦代理正确地将 Claude 的 `thinking.type=adaptive` 视为启用的推理请求，Hermes CLI 和 Claude Code 都显示了单独的推理/思考输出。

## 当前版本

<!-- VERSION:CURRENT:BEGIN -->
当前桌面应用版本：`v1.6.21`。

版本号以 [VERSION](./VERSION) 为准。运行 `./scripts/sync-version.sh`，将版本同步到 [desktop/wails.json](./desktop/wails.json)、桌面 UI 和发布文档。
<!-- VERSION:CURRENT:END -->

有关发布历史，请参阅 [CHANGELOG.md](./CHANGELOG.md)。

发布版本由 GitHub Actions 生成，用于：

| 资产 | 平台 | 用途 |
| --- | --- | --- |
| `lingma-proxy_<tag>_darwin_arm64.tar.gz` | macOS | CLI 代理 |
| `lingma-proxy_<tag>_windows_amd64.zip` | Windows | CLI 代理 |
| `lingma-proxy_<tag>_linux_amd64.tar.gz` | Linux x64 | CLI 代理 |
| `lingma-proxy_<tag>_linux_arm64.tar.gz` | Linux arm64 | CLI 代理 |
| `lingma-proxy-desktop_<tag>_darwin_arm64.dmg` | macOS Apple Silicon | 拖拽安装的桌面应用 |
| `lingma-proxy-desktop_<tag>_darwin_arm64.zip` | macOS Apple Silicon | 原始 `.app` 归档 |
| `lingma-proxy-desktop_<tag>_windows_amd64.zip` | Windows | 桌面应用 |
| `lingma-proxy-desktop_<tag>_linux_amd64.deb` | Linux x64 | Debian / Ubuntu 桌面应用 |
| `lingma-proxy-desktop_<tag>_linux_amd64.rpm` | Linux x64 | Fedora / RHEL 桌面应用 |
| `lingma-proxy-desktop_<tag>_linux_arm64.deb` | Linux arm64 | Debian / Ubuntu 桌面应用 |
| `lingma-proxy-desktop_<tag>_linux_arm64.rpm` | Linux arm64 | Fedora / RHEL 桌面应用 |
| `lingma-proxy_<tag>_sha256.txt` | 全部 | 校验和 |

### Feishu Bridge 预览版本

Feishu Bridge 功能位于 `feat/feishu-bridge-go` 分支上，不包含在正常的 `main` 发布资产中。

当前预览重点：

- Feishu/Lark bot 消息路由到 Lingma Proxy，因此相同的 Lingma 支持模型可以从 Feishu 聊天中回答。
- Bot 可以调用基于 `lark-cli` 的工具进行 Feishu 侧工作，如消息、文档、日历、知识库和相关工作区操作，具体取决于本地配置的凭据和权限。
- 回复使用 Feishu CardKit 风格的流式更新（如果可用），因此长答案可以逐步显示，而无需等待整个生成完成。
- 本地文件访问按权限范围限定。应用工作空间默认可用，额外的读写/删除路径在 Feishu Agent 高级设置中显式配置。
- 提醒样式的定时任务可以直接通过 Feishu 通道在到期时交付，而 agent 样式的定时任务仍可通过模型运行（如果需要该行为）。
- 对话上下文、工具结果、导入的技能和可选的 MCP 工具在 Feishu Agent 侧管理以支持更长的工作会话。

如果您想尝试或检查 Feishu 集成：

1. 切换到分支：
    ```bash
    git fetch origin
    git switch feat/feishu-bridge-go
    ```
2. 打开 GitHub Actions 并找到 `Feishu Bridge Artifacts` 工作流；
3. 从成功运行中下载最新的 `feishu-desktop-macos` 或 `feishu-desktop-windows` 工件；
4. 如果需要自定义构建，使用标准桌面打包脚本从同一分支构建。

这些工件是分支预览版本，不是稳定的发布资产。正常的 Release 页面仅发布上述主线 CLI 和桌面包。

### 我应该下载哪个包？

| 您的系统 | 推荐的资产 | 说明 |
| --- | --- | --- |
| Apple Silicon (M1/M2/M3/M4) 上的 macOS | `lingma-proxy-desktop_<tag>_darwin_arm64.dmg` | 打开 DMG 并将 `Lingma Proxy.app` 拖到 `Applications`。 |
| Apple Silicon 上的 macOS，便携归档 | `lingma-proxy-desktop_<tag>_darwin_arm64.zip` | 相同的 app，但以 zip 格式打包而不是拖拽安装的 DMG。 |
| Windows x64 / x86_64 / AMD64 | `lingma-proxy-desktop_<tag>_windows_amd64.zip` | 这是正常 64 位 Windows PC 的正确包，包括 Intel 和 AMD CPU。 |
| Ubuntu / Debian x64 桌面 | `lingma-proxy-desktop_<tag>_linux_amd64.deb` | 桌面 GUI 包。Linux 上推荐使用远程 API 模式。 |
| Fedora / RHEL x64 桌面 | `lingma-proxy-desktop_<tag>_linux_amd64.rpm` | 桌面 GUI 包。Linux 上推荐使用远程 API 模式。 |
| Ubuntu / Debian arm64 桌面 | `lingma-proxy-desktop_<tag>_linux_arm64.deb` | 用于 ARM64 Linux VM，包括 Apple Silicon 上 Parallels 中的 Ubuntu Desktop。 |
| Fedora / RHEL arm64 桌面 | `lingma-proxy-desktop_<tag>_linux_arm64.rpm` | ARM64 Linux 桌面包。Linux 上推荐使用远程 API 模式。 |
| 仅 macOS CLI | `lingma-proxy_<tag>_darwin_arm64.tar.gz` | 仅终端代理二进制文件。 |
| 仅 Windows CLI | `lingma-proxy_<tag>_windows_amd64.zip` | 64 位 Windows 的仅终端代理二进制文件。 |
| 仅 Linux CLI | `lingma-proxy_<tag>_linux_amd64.tar.gz` 或 `linux_arm64.tar.gz` | 仅终端代理二进制文件。Linux 上推荐使用远程 API 模式。 |

目前没有单独的 `windows_arm64` 包。在正常 x64 Windows 机器上，选择 `windows_amd64`。

## 桌面应用

桌面应用用原生感觉的控制面板包装代理：

- 启动、停止和重启代理。
- 检查健康、延迟、最近请求、模型、设置和日志。
- 从仪表板最近请求直接跳转到完整的 Requests 详细视图。
- 查看完整的请求和响应体，带有内部滚动和隐藏滚动条。
- 导出脱敏反馈包用于故障排除，而不捆绑原始登录缓存或无限请求负载。
- 复制端点 URL、模型 ID、请求日志和响应日志，带有可见反馈。
- 在 macOS 和 Windows 上自动检测 Lingma / QoderCN IPC 路径，带手动回退设置。
- 自动跟随系统主题，或手动切换浅色/深色模式。
- 关闭窗口时保持代理运行；从应用/菜单显式退出。
- 从桌面应用的右键菜单（`Inspect Element`）打开 WebView 检查器（本地和发布桌面版本）。

### 屏幕截图

浅色模式：

![Desktop light mode](./docs/images/desktop-light.png)

深色模式：

![Desktop dark mode](./docs/images/desktop-dark.png)

窄窗口布局：

![Desktop narrow layout](./docs/images/desktop-narrow.png)

## 支持的 API

| API | 端点 | 支持 |
| --- | --- | --- |
| 健康检查 | `GET /`, `HEAD /`, `GET /health`, `HEAD /health` | 支持 |
| 模型 | `GET /v1/models` | 支持 |
| 能力发现 | `GET /capabilities`, `GET /v1/capabilities` | 支持 |
| 调试请求 | `GET /debug/requests` | 最近 HTTP 请求检查记录 |
| 调试日志 | `GET /debug/access-logs`, `GET /debug/logs` | 最近 HTTP 访问日志行（`/debug/logs` 保留为兼容性别名） |
| 调试别名 | `GET /api/requests`, `GET /api/access-logs`, `GET /api/logs` | 请求/访问日志检查的别名 |
| LM Studio / Ollama 发现 | `GET /api/v1/models`, `GET /api/tags`, `GET /props` | 支持 |
| OpenAI Chat Completions | `POST /v1/chat/completions` | 流式和非流式 |
| OpenAI Chat 别名 | `POST /api/v1/chat/completions` | 支持 |
| OpenAI Responses | `POST /v1/responses`, `POST /api/v1/responses` | 流式和非流式；Codex CLI 必需 |
| Anthropic Messages | `POST /v1/messages` | 流式和非流式 |

## 此分支增加的内容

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

## 架构

```mermaid
flowchart LR
  Client["OpenAI / Anthropic Client"] --> HTTP["HTTP API Layer"]
  Desktop["Desktop App"] --> AppBridge["Wails Go Bridge"]
  AppBridge --> Service["Proxy Service"]
  HTTP --> Service
  Service --> Session["Session Manager"]
  Service --> Tools["Tool Emulation"]
  Service --> Models["Model Discovery"]
  Service --> Images["Image Router"]
  Service --> Backend{"Backend Mode"}
  Backend --> Transport["IPC Plugin Transport"]
  Backend --> Remote["Remote API Client"]
  Images -->|"image requests"| Transport
  Images -->|"image + tools: extract context"| Remote
  Transport --> Pipe["Windows Named Pipe"]
  Transport --> WS["macOS / Windows WebSocket"]
  Pipe --> Lingma["Tongyi Lingma IDE Plugin"]
  WS --> Lingma
  Remote --> Cloud["Lingma Remote API"]
```

### 模块布局

| 路径 | 职责 |
| --- | --- |
| `cmd/lingma-ipc-proxy` | CLI 入口点、配置加载、信号处理 |
| `internal/httpapi` | OpenAI/Anthropic HTTP 路由、流式 SSE 响应、请求记录 |
| `internal/service` | 请求编排、会话、模型发现、代理生命周期 |
| `internal/lingmaipc` | 基于 Named Pipe 和 WebSocket 的 Lingma JSON-RPC 传输 |
| `internal/remote` | 远程 Lingma 登录缓存导入、签名、模型列表和 SSE 解析 |
| `internal/toolemulation` | 工具定义注入、action block 解析、工具结果投影 |
| `desktop` | Wails 桌面 shell、原生窗口命令、代理控制桥接 |
| `desktop/frontend` | Vue UI 用于仪表板、请求、模型、设置和日志 |
| `.github/workflows/release.yml` | CI 发布管道，用于 macOS 和 Windows CLI/Desktop 包 |

## 传输检测

| 平台 | 默认传输 | 检测 |
| --- | --- | --- |
| macOS | WebSocket | 读取 QoderCN / Lingma `SharedClientCache` 文件、JetBrains Lingma `~/.lingma/.info.json` 和 `~/.lingma` 回退 |
| Windows | Named Pipe / WebSocket | 扫描 Lingma / QoderCN named pipes 加上 `%APPDATA%`、`%LOCALAPPDATA%`、`%ProgramData%`、`%USERPROFILE%\.lingma` 和 `%USERPROFILE%\.qoder-cn` 共享缓存提示 |
| Linux | WebSocket | 存在时读取 `~/.lingma` / XDG 提示；仍推荐手动 `--ws-url` |

如果自动检测失败，在桌面设置页面手动设置路径或传递 CLI 标志：

```bash
lingma-proxy --transport websocket --ws-url ws://127.0.0.1:36510 --port 8095
lingma-proxy --transport pipe --pipe '\\.\pipe\lingma-ipc'
```

## 后端模式

### 远程 API 模式（默认，推荐）

远程模式直接调用 Lingma 的远程 API：

```bash
lingma-proxy --backend remote --port 8095
```

默认情况下，它以只读模式读取本地 Lingma 登录缓存：

```text
~/.lingma/cache/user
~/.lingma/cache/id
~/.lingma/cli/.auth/id
~/.lingma/logs/lingma.log
~/.qoder-cn/shared_client/cache/user
~/.qoder-cn/shared_client/cache/id
~/.qoder-cn/shared_client/cli/.auth/id
%APPDATA%\Lingma\cache\user
%LOCALAPPDATA%\Lingma\cache\user
%USERPROFILE%\.qoder-cn\shared_client\cache\user
XDG config/state Lingma 缓存路径（如果存在），以及 Linux `~/.config/QoderCN/SharedClientCache` / `~/.config/Lingma/SharedClientCache` 和 VS Code 系列 `User/globalStorage/alibaba-cloud.tongyi-lingma` 目录
```

您也可以传递显式凭据文件：

```bash
lingma-proxy \
  --backend remote \
  --remote-base-url https://lingma.alibabacloud.com \
  --remote-auth-file ~/.config/lingma-proxy/credentials.json
```

对于私有服务器或容器，首先从已登录机器导出便携式凭据文件或完整部署包。Docker 仅是可选捷径；捆绑的 `credentials.json` 和 `lingma-proxy.json` 也适用于 Linux CLI 二进制文件直接：

```bash
# 仅导出 credentials.json
lingma-proxy --export-remote-auth ./credentials.json

# 导出 credentials.json + lingma-proxy.json + docker-compose.yml
lingma-proxy --export-server-bundle ./lingma-proxy-server-bundle.zip

# 可选：选择剩余令牌寿命最长的登录缓存。
# 也支持 newest / auto。
lingma-proxy --export-server-bundle ./lingma-proxy-server-bundle.zip --remote-auth-pick longest
```

上传包到服务器后，您可以不通过 Docker 运行，只需下载 Linux CLI 包并启动 `lingma-proxy --config ./lingma-proxy.json`。

桌面设置页面也有服务器部署包导出操作。导出的 `credentials.json` 包含登录秘密。保持私密，不要提交到 Git 或公开分享。

服务器能力边界：部署包仅迁移 Remote API 凭据和代理配置。它不移动 QoderCN / Lingma 客户端、IDE 插件或本地 IPC 运行时到服务器。如果服务器未安装并运行 QoderCN / Lingma：

- OpenAI / Anthropic 兼容文本 API、远程模型列表和 Remote API 工具调用可与 `credentials.json` 工作。
- IPC 插件模式不起作用，因为没有本地插件套接字、named pipe 或 WebSocket 运行时。
- 图片及图片 + 工具请求可直接使用 Remote API；需所选模型支持视觉，并满足上游账号额度和策略要求。

如果您的企业网络需要 HTTP(S) 代理，显式配置：

```bash
lingma-proxy \
  --backend remote \
  --remote-proxy-url http://127.0.0.1:7890
```

相同设置可作为 JSON 配置键 `remote_proxy_url` 或环境变量 `LINGMA_REMOTE_PROXY_URL`。当为空时，Lingma Proxy 保持 Go 的默认传输行为，仍尊重进程环境中的 `HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`。

凭据文件格式：

```json
{
  "source": "manual",
  "token_expire_time": "1777520000000",
  "auth": {
    "cosy_key": "xxx",
    "encrypt_user_info": "xxx",
    "user_id": "123",
    "machine_id": "xxxxxxxxxxxxxxxx"
  }
}
```

说明：

- 远程 API 模式是日常 agent 使用的推荐默认值。它绕过 IDE/插件 IPC 运行时，因此受插件会话状态、IDE 工作目录或本地扩展环境限制的影响较小。
- 远程模式不写入或迁移登录状态。它仅读取本地 Lingma 缓存或您提供的凭据文件。
- 如果您的 Lingma 插件使用专用域，远程模式首先使用 `--remote-base-url`、`LINGMA_REMOTE_BASE_URL` 或 JSON 配置字段。如果这些为空，它在 macOS、Windows 和 Linux 上扫描 Lingma 的本地日志以查找端点提示，如 `endpoint config:` 和市场服务 URL。
- `--remote-proxy-url`、`LINGMA_REMOTE_PROXY_URL` 或 `remote_proxy_url` 仅影响 Remote API 上游 HTTP 请求。本地 IPC WebSocket / named-pipe 连接不使用此代理。
- 桌面设置页面显示解析的远程域、代理源和检测源，而不暴露令牌。
- 远程模式中的 `/v1/models` 返回远程 API 模型键，可能与 IPC 插件显示 ID 如 `MiniMax-M2.7` 或 `Kimi-K2.6` 不匹配。
- 即使远程登录导入成功，模型集仍可能与本仓库中显示的示例不同。特别是 `Kimi-K2.6`、`MiniMax-M2.7`、某些 `Qwen3` 变体或 `Auto / org_auto` 可能因账户和租户而异。
- 远程模式中的图像请求通过 IPC 图像管道路由，因为直接远程聊天端点忽略本地 `file://` 和 data URL 图像负载。如果请求还包含工具，Lingma Proxy 首先通过 IPC 提取图像上下文，然后通过 Remote API 原生工具调用发送工具能力轮次。
- QoderCN IPC 图像回合使用 QoderCN 原生 `qodercn:///agent/file?path=...` URI。旧版 Lingma 运行时保留旧版 `lingma:///agent/file?path=...` URI。
- 本地验证通过 `/health`、`/v1/models`、OpenAI 流式/非流式聊天，以及 Claude Code Anthropic + Bash 工具使用。Claude Code 完整工具运行比简单 OpenAI 请求慢得多，因为客户端发送大上下文并执行第二轮工具结果轮次。
- 此模式受 [ZipperCode/lingma2api](https://github.com/ZipperCode/lingma2api) 中的远程 API 和凭据签名研究启发，在此作为现有 OpenAI / Anthropic / 桌面应用架构下的可切换后端集成。

### IPC 插件模式

IPC 模式与本地 Lingma IDE 插件通信：

```bash
lingma-proxy --backend ipc --transport auto --port 8095
```

当 QoderCN、IntelliJ IDEA 带 Tongyi Lingma 插件、VS Code 带 Lingma 插件或另一个支持的 Lingma 运行时已运行时使用此模式，当您想要插件会话行为时，或当您想要本地插件暴露的确切模型列表时。与远程 API 模式相比，IPC 模式更紧密耦合到 IDE/插件进程，可能受该进程的会话、当前项目和本地环境影响。

### Docker

官方镜像发布到 GitHub Container Registry：

```bash
docker run --rm -p 8095:8095 ghcr.io/lutiancheng1/lingma-proxy:<tag>
```

容器镜像仅包含 CLI 代理。它不捆绑桌面应用、Wails 运行时、Node、浏览器、QoderCN / Lingma 客户端、IDE 插件或任何本地登录缓存。容器无法自动读取主机机器的 Lingma / QoderCN 登录状态。远程 API 模式是推荐的容器模式，默认情况下覆盖文本/工具导向的远程能力。

可选 Docker 流程：使用 `--export-server-bundle` 或桌面设置页面导出包，上传到您的私有服务器，解压，然后运行：

```bash
docker compose up -d
```

对于同主机容器，用户通过 Lingma / QoderCN 在主机登录后，您也可以只读绑定挂载主机登录缓存：

```bash
docker run --rm -p 8095:8095 \
  -v "$HOME/.lingma:/home/lingma/.lingma:ro" \
  -v "$HOME/.qoder-cn:/home/lingma/.qoder-cn:ro" \
  ghcr.io/lutiancheng1/lingma-proxy:<tag> \
  --backend remote --host 0.0.0.0 --port 8095
```

这保持凭据不在镜像中，并允许容器重用与主机相同的本地登录状态。如果主机只有其中一个目录，仅挂载存在的目录。

替代方案：提供显式凭据文件：

```bash
docker run --rm -p 8095:8095 \
  -v "$PWD/credentials.json:/credentials.json:ro" \
  ghcr.io/lutiancheng1/lingma-proxy:<tag> \
  --backend remote --remote-auth-file /credentials.json
```

企业代理示例。在 Docker 内，`127.0.0.1` 指向容器本身；当代理软件在主机上运行时，使用 `host.docker.internal`：

```bash
docker run --rm -p 8095:8095 \
  -e LINGMA_REMOTE_PROXY_URL=http://host.docker.internal:7890 \
  ghcr.io/lutiancheng1/lingma-proxy:<tag>
```

IPC 模式不是默认容器目标。它可能需要手动暴露主机 IDE 套接字、named pipes 或 WebSocket 端点，不属于 Docker 兼容性保证。

### Linux 桌面

Linux 桌面包适用于 x64 和 arm64 Debian / Ubuntu 和 Fedora / RHEL 风格系统：

```bash
sudo apt install ./lingma-proxy-desktop_<tag>_linux_amd64.deb
# 或，在 ARM64 Linux 上：
sudo apt install ./lingma-proxy-desktop_<tag>_linux_arm64.deb
```

```bash
sudo rpm -i ./lingma-proxy-desktop_<tag>_linux_amd64.rpm
# 或，在 ARM64 Linux 上：
sudo rpm -i ./lingma-proxy-desktop_<tag>_linux_arm64.rpm
```

从系统启动器启动应用或运行：

```bash
lingma-proxy-desktop
```

Linux 桌面是围绕与 CLI 相同的代理核心的 GUI 包装。推荐远程 API 模式。它仍需要可读的本地 Lingma / QoderCN 登录缓存或显式凭据文件；包不包括或复制用户登录状态。

### Linux CLI

下载与您 CPU 架构匹配的 Linux 资产，然后安装二进制文件：

```bash
tar -xzf lingma-proxy_<tag>_linux_amd64.tar.gz
chmod +x lingma-proxy
./lingma-proxy --backend remote --host 127.0.0.1 --port 8095
```

在真实 Linux 主机上，远程 API 模式需要以下凭据源之一：

- 用户通过支持的 Lingma / QoderCN 运行时登录，且本地缓存可从运行 `lingma-proxy` 的 Linux 用户账户读取。
- 或用户提供显式凭据文件：

```bash
./lingma-proxy \
  --backend remote \
  --remote-auth-file ~/.config/lingma-proxy/credentials.json
```

对于企业网络，传递显式代理：

```bash
LINGMA_REMOTE_PROXY_URL=http://127.0.0.1:7897 \
  ./lingma-proxy --backend remote --host 127.0.0.1 --port 8095
```

使用 Linux CLI 用于终端、服务器、SSH 和无头场景。当有本地 GUI 可用时使用 Linux 桌面。Docker 仍是推荐的容器/服务器包。

## 快速开始

### 桌面应用

1. 安装 VS Code 和通义灵码扩展。
2. 登录通义灵码并验证灵码面板可以正常聊天。
3. 从 [Releases](https://github.com/Lutiancheng1/lingma-proxy/releases) 下载桌面资产。
4. 启动 `Lingma Proxy`。
5. 代理运行后点击 `探测模型`。
6. 配置客户端使用 `http://127.0.0.1:8095`。

### CLI

```bash
git clone https://github.com/Lutiancheng1/lingma-proxy.git
cd lingma-proxy
go build -o ./dist/lingma-proxy ./cmd/lingma-ipc-proxy
./dist/lingma-proxy --host 127.0.0.1 --port 8095 --session-mode auto
```

Windows：

```powershell
.\scripts\build.ps1
.\dist\lingma-proxy.exe --host 127.0.0.1 --port 8095 --session-mode auto
```

## 客户端配置

这些示例基于我们实际针对 Lingma Proxy 验证的客户端。它们不是声称每个 Lingma 账户暴露相同的模型列表。

- 下面显示的模型 ID 来自我们自己的企业 Lingma 环境。
- 个人、商业、校园或不同企业租户可能暴露不同的模型集、别名、配额和远程域。
- 始终信任您自己的 `/v1/models` 响应，而不是本仓库的屏幕截图或 README 示例。

### 已验证客户端兼容性

| 客户端 | 状态 | 已验证功能 | 说明 |
| --- | --- | --- | --- |
| **Claude Code** | ✅ 完全测试 | 文本聊天、工具使用、图像输入、图像 + 工具 | Anthropic API 兼容 |
| **Hermes Agent** | ✅ 完全测试 | 文本聊天、工具启用编码、`--image` 标志 | OpenAI API 兼容 |
| **CodeBuddy** | ✅ 完全测试 | 标准聊天、令牌使用计费 | OpenAI 兼容自定义模型 |
| **Codex CLI** | ✅ 完全测试 | 纯文本执行、多步骤工具使用、文件编辑 + diff、图像输入、图像 + 工具后续 | 需要 `/v1/responses` 端点、`wire_api = "responses"`、在 `desktop/wails.json` 中定义的当前桌面应用行验证、重试恢复也已验证 |

### Claude Code

参考：Anthropic Claude Code 概述和设置文档：[code.claude.com/docs/en/overview](https://code.claude.com/docs/en/overview)

```bash
export ANTHROPIC_BASE_URL="http://127.0.0.1:8095"
export ANTHROPIC_API_KEY="any"
```

然后在 Claude Code 中选择模型：

```text
/model kmodel
```

说明：

- `ANTHROPIC_BASE_URL` 不应包含 `/v1`；Claude Code 自己附加 Anthropic 路径。
- 本地验证通过文本聊天、工具使用、粘贴图像和同一对话中的图像 + 工具。
- IPC 推理透传在本地 IPC 环境中完全验证：Claude Code 发送 `thinking.type=adaptive`，代理保留它， resulting SSE 现在包括 Claude Code 在 `stream-json` 输出中显示的单独 `thinking` 块。
- Claude Code + IPC 复杂探针矩阵：`Auto`、`Kimi-K2.6`、`MiniMax-M2.7`、`Qwen3-Thinking` 和 `Qwen3.6-Plus` 都显示可见结构化思考；`Qwen3-Coder` 和 `Qwen3-Max` 没有。

### Hermes Agent

参考：Hermes 提供者集成文档：[NousResearch/hermes-agent providers.md](https://github.com/NousResearch/hermes-agent/blob/main/website/docs/integrations/providers.md)

环境文件示例（`~/.hermes/.env`）：

```bash
OPENAI_API_KEY=any
```

IPC 推理说明：

- Hermes IPC 验证完全确认。使用 `api_mode: anthropic_messages` 并启用推理，代理发出 `thinking_delta` 事件，Hermes 在最终答案之前渲染独立的 `Reasoning` 面板。
- Hermes + IPC 复杂探针矩阵：`Auto`、`MiniMax-M2.7`、`Qwen3-Thinking` 和 `Qwen3.6-Plus` 渲染可见 `Reasoning` 面板；`Kimi-K2.6`、`Qwen3-Coder` 和 `Qwen3-Max` 在当前 Hermes 请求形状中没有。

配置示例（`~/.hermes/config.yaml`）：

```yaml
providers:
  custom:
    api_key_env: OPENAI_API_KEY
    base_url: http://127.0.0.1:8095/v1
    models:
      - id: kmodel
        label: Lingma Proxy Kimi

default_provider: custom
default_model: kmodel
```

本地验证通过文本聊天、工具启用编码任务和 `hermes chat --image` 图像理解。

### CodeBuddy

CodeBuddy 当前未发布更详细的公共 Lingma Proxy 指南供我们直接参考。下面的示例是我们使用其 OpenAI 兼容自定义模型流本地验证的导入形状。

```json
{
  "name": "Lingma Proxy",
  "provider": "openai-compatible",
  "baseURL": "http://127.0.0.1:8095/v1",
  "apiKey": "any",
  "model": "kmodel"
}
```

本地验证通过标准聊天请求和令牌使用计费。

### Codex CLI

参考：OpenAI Codex CLI 概述：[developers.openai.com/codex/cli](https://developers.openai.com/codex/cli)。下面的提供者片段是我们针对 `codex-cli 0.130.0` 验证的本地配置。

测试的本地提供者设置是：

```toml
model = "kmodel"
model_provider = "lingma_proxy"
approval_policy = "never"
sandbox_mode = "danger-full-access"

[model_providers.lingma_proxy]
name = "Lingma Proxy"
base_url = "http://127.0.0.1:8095/v1"
env_key = "OPENAI_API_KEY"
wire_api = "responses"
```

```bash
export OPENAI_API_KEY="any"
codex exec --skip-git-repo-check --dangerously-bypass-approvals-and-sandbox --json '只回复 OK'
```

如果您希望 Codex CLI 为 Lingma 自定义模型 ID 如 `kmodel` 或 `Qwen3-Thinking` 发送 OpenAI Responses `reasoning`，您还需要通过 `model_catalog_json` 提供模型能力元数据。没有此目录，Codex 将这些 ID 视为未知自定义模型，并回退到不发出 `reasoning` 的元数据。

目录示例（`/absolute/path/to/codex-model-catalog.json`）：

```json
{
  "models": [
    {
      "slug": "kmodel",
      "display_name": "Kimi-K2.6",
      "description": "Lingma remote Kimi model",
      "default_reasoning_level": "high",
      "supported_reasoning_levels": [
        { "effort": "low", "description": "Fast reasoning" },
        { "effort": "medium", "description": "Balanced reasoning" },
        { "effort": "high", "description": "Deep reasoning" },
        { "effort": "xhigh", "description": "Maximum reasoning" }
      ],
      "supports_reasoning_summaries": true,
      "default_reasoning_summary": "detailed",
      "input_modalities": ["text", "image"]
    },
    {
      "slug": "Qwen3-Thinking",
      "display_name": "Qwen3-Thinking",
      "description": "Lingma remote Qwen reasoning model",
      "default_reasoning_level": "high",
      "supported_reasoning_levels": [
        { "effort": "low", "description": "Fast reasoning" },
        { "effort": "medium", "description": "Balanced reasoning" },
        { "effort": "high", "description": "Deep reasoning" },
        { "effort": "xhigh", "description": "Maximum reasoning" }
      ],
      "supports_reasoning_summaries": true,
      "default_reasoning_summary": "detailed",
      "input_modalities": ["text", "image"]
    }
  ]
}
```

然后将 Codex CLI 指向该目录：

```toml
model = "kmodel"
model_provider = "lingma_proxy"
approval_policy = "never"
sandbox_mode = "danger-full-access"
model_catalog_json = "/absolute/path/to/codex-model-catalog.json"
model_reasoning_effort = "high"
model_reasoning_summary = "detailed"
show_raw_agent_reasoning = true

[model_providers.lingma_proxy]
name = "Lingma Proxy"
base_url = "http://127.0.0.1:8095/v1"
env_key = "OPENAI_API_KEY"
wire_api = "responses"
```

目录验证结果：

- 没有 `model_catalog_json`，Codex CLI **不**为 `kmodel` / `Qwen3-Thinking` 发送 `reasoning` 对象。
- 有 `model_catalog_json`，Codex CLI 发送：
  - `reasoning: {"effort":"high","summary":"detailed"}`
  - `include: ["reasoning.encrypted_content"]`
- 即使如此，当前 **远程 API** 上游仍仅流式正常 `delta.content` 文本块。它可能在文本中包含诸如 `推理过程：...` 的短语，但**不**返回单独的结构化推理块。这意味着剩余限制是上游响应形状，而非 Lingma Proxy 中缺失的 `/v1/responses` 映射，也不是模型未能内部推理的证明。

对于 **IPC 模式**，重要的是分离协议能力和 Codex CLI 实际渲染的内容。以下矩阵使用此固定复杂推理探针验证：

> `请比较 9.11 和 9.8，逐步解释推理过程，如果存在单独的推理字段，请单独返回它，而不是将其折叠到最终答案中。`

| 模型 | 直接 `/v1/responses` 探针（IPC，带推理） | Codex CLI + IPC + `model_catalog_json` 渲染推理 |
| --- | --- | --- |
| `Auto` | ✅ 返回单独的 `reasoning` 项 | ❌ 无单独推理项渲染 |
| `Kimi-K2.6` | ✅ 返回单独的 `reasoning` 项 | ❌ 无单独推理项渲染 |
| `MiniMax-M2.7` | ✅ 返回单独的 `reasoning` 项 | ❌ 无单独推理项渲染 |
| `Qwen3-Coder` | ❌ 无单独 `reasoning` 项返回 | ❌ 无单独推理项渲染 |
| `Qwen3-Max` | ❌ 无单独 `reasoning` 项返回 | ❌ 无单独推理项渲染 |
| `Qwen3-Thinking` | ✅ 返回单独的 `reasoning` 项 | ✅ 单独推理项渲染 |
| `Qwen3.6-Plus` | ✅ 返回单独的 `reasoning` 项 | ❌ 无单独推理项渲染 |

说明：

- 左列是**协议层结果**：IPC 上游是否发出独立思维块，Lingma Proxy 可将其映射到 Responses `reasoning` 项。
- 右列是当前真实请求形状的**实际 Codex CLI 渲染结果**：JSONL 流是否包含独立的 `type=reasoning` 项。
- 不要假设"模型支持思维块"自动意味着"Codex 总会显示推理面板"。Codex 系统上下文、请求形状和上游路由仍影响单独推理项是否出现。
- 当前最安全的建议是：**如果您希望 Codex CLI 在 IPC 上显示可见推理面板，优先选择 `Qwen3-Thinking`。**
- 与 Claude Code 和 Hermes 相比，Codex IPC 推理显示目前是我们测试中最严格的客户端路径。

添加 `/v1/responses` 兼容性后本地验证。以下流程全部通过代理验证：

- 纯文本执行（`只回复 OK`）
- 多步骤工具使用（`查看一下当前项目结构...`）
- 文件编辑 + 统一 diff（`编辑 /tmp/... 并只返回 unified diff`）
- 图像输入（`codex exec --image /absolute/path.jpg -- '这张图片里是什么？'`）
- 同一轮次中的图像 + 工具后续（描述图像，然后编辑本地文件并返回 diff）
- 重试后的桌面应用恢复（停止桌面应用，让 Codex 进入重试，在 `8095` 重新打开桌面应用，然后成功继续）

示例图像命令：

```bash
export OPENAI_API_KEY="any"
codex exec --skip-git-repo-check --dangerously-bypass-approvals-and-sandbox --json \
  --image /Users/tiancheng/Pictures/ik2.jpg \
  -- '先用一句话描述这张图片的氛围，再运行 pwd，并只返回命令结果。'
```

## 模型

代理报告 Lingma 插件暴露的模型。桌面应用不强制全局模型切换；调用客户端应指定 `model` 字段。点击桌面应用中的模型复制其模型 ID。

重要：以下列表反映我们在自己企业 Lingma 环境中观察到的模型。您的账户可能暴露更少的模型、不同的别名，或根本没有 `kmodel` / `mmodel` 风格的远程 ID。

观察到的模型 ID 包括：

- `Auto`
- `Kimi-K2.6`
- `MiniMax-M2.7`
- `Qwen3-Coder`
- `Qwen3-Max`
- `Qwen3-Thinking`
- `Qwen3.6-Plus`

### 模型元数据和推荐

代理仅报告您的 Lingma 插件实际暴露的模型。下表结合官方模型信息（如果可用）与本地代理测试。如果 Lingma 暴露模型名称而没有公共模型卡元数据，README 将其标记为观察到的，而不是虚构上下文长度。

| 模型 | 最佳用途 | 上下文/能力基础 |
| --- | --- | --- |
| `Kimi-K2.6`（远程模式中的 `kmodel`）| 远程 API 模式和第三方 agent 的默认推荐 | Kimi 的 [官方 API 文档](https://platform.kimi.ai/docs/guide/kimi-k2-6-quickstart) 描述了原生文本/图像/视频输入、`256k` 上下文窗口和多步骤工具调用支持。本地 Claude Code 测试显示远程模式中原生工具执行更清晰。 |
| `MiniMax-M2.7`（远程模式中的 `mmodel`）| 快速回退 | NVIDIA 的 [MiniMax M2.7 模型卡](https://developer.nvidia.com/blog/minimax-m2-7-advances-scalable-agentic-workflows-on-nvidia-platforms-for-complex-ai-applications/) 描述了一个具有 `200k` 输入上下文和 agent 用例的语言 MoE 模型；本地代理测试通过了 read/search/terminal/web/patch/vision 冒烟测试，之前运行中速度很快。 |
| `Qwen3-Coder` | 代码专用回退 | Qwen 的 [官方资料](https://github.com/qwenlm/qwen-code/blob/main/docs/users/configuration/model-providers.md) 将其定位为编码专注模型。此仓库使用保守的 `256k` 上下文措辞，而不是在 Lingma 集成中将 `1M` 宣传为稳定默认值。 |
| `Qwen3.6-Plus` | 通用/视觉回退 | 用户验证的阿里云百炼元数据显示 `1M` 上下文窗口。在本地 Lingma Proxy 测试中，它表现为通用/视觉能力回退。 |
| `Qwen3-Max` | 快速通用/视觉模型 | 用户验证的阿里云百炼元数据显示 `256k` 上下文窗口。在此代理中，它在简单工具/视觉任务上表现强劲，但在强制编辑/读取链上稳定性较差。 |
| `Qwen3-Thinking` | 推理优先的 IPC 推荐 | 用户验证的阿里云百炼元数据显示 `1M` 上下文窗口。当您希望在测试的客户端中看到可见的 IPC 推理面板时，它仍然是当前最安全的选择。 |

当客户端省略 `model` 时的默认模型：`kmodel`（远程模型列表中的 `Kimi-K2.6`）。

远程模式默认启用回退。默认代理请求超时为 `0`，这意味着 Lingma Proxy 不为每个请求设置自己的截止时间，适合长 agent 工作流。如果您将 `"timeout"` 设置为正数秒数，超时错误也会触发回退。无论超时设置如何，上游 5xx/429 或网络中断都可能触发回退，但代理仅在尚未向客户端发送任何流式字节时才切换模型。回退候选者根据实际的 `/v1/models` 响应过滤，因此不可用的模型会被跳过。默认顺序：

`Kimi-K2.6 -> MiniMax-M2.7 -> Qwen3-Coder -> Qwen3.6-Plus -> Qwen3-Max -> Qwen3-Thinking`

## 配置

默认配置文件：

```text
./lingma-proxy.json
./lingma-ipc-proxy.json  # 旧版回退
```

示例：

```json
{
  "host": "127.0.0.1",
  "port": 8095,
  "backend": "ipc",
  "transport": "auto",
  "remote_base_url": "",
  "remote_auth_file": "",
  "remote_proxy_url": "",
  "remote_version": "",
  "mode": "agent",
  "shell_type": "zsh",
  "session_mode": "auto",
  "timeout": 0,
  "remote_fallback_enabled": true,
  "remote_fallback_models": [
    "kmodel",
    "mmodel",
    "dashscope_qwen3_coder",
    "dashscope_qmodel",
    "dashscope_qwen_max_latest",
    "dashscope_qwen_plus_20250428_thinking"
  ],
  "cwd": "/Users/you/project",
  "current_file_path": ""
}
```

优先级顺序：

1. 内置默认值
2. JSON 配置文件
3. 环境变量
4. 命令行标志
5. 桌面设置页面更新

## 并发

旧版本构建会拒绝并发聊天请求，并返回 `rate_limit_error`，表示代理一次只处理一个请求。当前构建使用小型执行池代替：

- 默认最大并发聊天请求：`4`
- 使用 `LINGMA_PROXY_MAX_CONCURRENT` 覆盖
- 允许范围：`1` 到 `16`
- `session_mode=auto` 使用新的 Lingma 会话，因此并行编辑器请求不共享一个粘性会话

示例：

```bash
LINGMA_PROXY_MAX_CONCURRENT=8 lingma-proxy --port 8095
```

## 函数调用/工具调用

Lingma 不暴露原生的公共 OpenAI/Anthropic 工具调用协议，因此此代理模拟工具调用：

1. 规范化 OpenAI 或 Anthropic 工具定义。
2. 将工具契约注入到 Lingma prompt 中。
3. 从响应中解析模型 action blocks。
4. 将解析的动作转换回 OpenAI `tool_calls` 或 Anthropic `tool_use`。
5. 将工具结果反馈回 Lingma 以继续。

当前代理加固包括：

- 基于客户端实际工具名称生成的工具路由表
- `read_file`、`search_files`、`terminal` 和 `web_search` 的专用示例
- 当模型说无法访问文件、终端或 web 但工具存在时自动重试
- 常见工具别名规范化，如 `Bash` -> `terminal`、`Read` -> `read_file`、`Grep` -> `search_files` 和 `Edit` -> `patch`
- 带有工具的 Anthropic `stream=true` 请求默认保持增量流式传输，同时将解析的 action blocks 过滤为标准 `tool_use` 事件。设置 `LINGMA_AGGREGATE_TOOL_STREAM=1` 以便在流式最终 `tool_use` blocks 之前在内部解析工具轮次。

在此加固后的本地冒烟测试中，`MiniMax-M2.7`、`Kimi-K2.6`、`Qwen3.6-Plus` 和 `Qwen3-Coder` 都完成了 read/search/terminal/web/patch/vision 检查。带 `kmodel` 的远程 API 模式现在是默认值，因为它避免了 Lingma IDE IPC 会话限制，并且与 Claude Code 和 Hermes 风格的本地工具表现更好。

## 请求和日志检查

桌面应用保持可视请求流，HTTP 服务器也暴露小型只读调试历史用于 CLI 故障排除。

有用的端点：

```bash
curl http://127.0.0.1:8095/health
curl -I http://127.0.0.1:8095/
curl 'http://127.0.0.1:8095/debug/requests?limit=20'
curl 'http://127.0.0.1:8095/debug/access-logs?limit=20'
```

`/debug/requests` 和 `/debug/access-logs` 首先返回最新记录。

`/debug/requests` 记录包括：

- 请求时间
- HTTP 方法和路径
- 状态码
- 毫秒持续时间
- 脱敏请求体
- 脱敏响应体

`/debug/access-logs` 记录包括：

- 事件时间
- 级别
- 汇总的 HTTP 访问日志消息

在新工具中优先使用 `/debug/access-logs` 和 `/api/access-logs`。`/debug/logs` 和 `/api/logs` 保留为相同 HTTP 访问日志馈送的向后兼容别名。

服务器在内存中保留最近 200 条 HTTP 记录。图像负载和大型 base64 字符串在记录前被脱敏，非常大的体被截断以保持桌面 UI 响应。

这些调试端点旨在用于本地开发和客户端适配器故障排除。它们应该只在可信的 localhost 网络上暴露。

## 本地桌面构建

安装 Wails：

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@v2.12.0
```

构建 macOS：

```bash
npm ci --prefix desktop/frontend
cd desktop
wails build -platform darwin/arm64 -clean -devtools -ldflags "-X main.devtoolsBuild=true"
```

在 Windows 上构建 Windows：

```powershell
npm ci --prefix desktop/frontend
cd desktop
wails build -platform windows/amd64 -clean -devtools -ldflags "-X main.devtoolsBuild=true"
```

在 Ubuntu 上构建 Linux 桌面：

```bash
sudo apt-get install -y build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
npm ci --prefix desktop/frontend
cd desktop
wails build -platform linux/amd64 -tags webkit2_41 -clean -devtools -ldflags "-X main.devtoolsBuild=true"
```

桌面包名称始终是 `Lingma Proxy`。

桌面包有意包含 Wails DevTools，以便默认右键菜单可以打开 `Inspect Element` 进行本地样式和运行时故障排除。除非使用 `LINGMA_DESKTOP_DEBUG=1` 启动，否则应用不会自动打开检查器。

## 发布计划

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

## Star 历史

[![Star History Chart](https://api.star-history.com/svg?repos=Lutiancheng1/lingma-proxy&type=Date)](https://star-history.com/#Lutiancheng1/lingma-proxy&Date)

## 致谢

**IPC 插件模式**基于 [coolxll/lingma-ipc-proxy](https://github.com/coolxll/lingma-ipc-proxy) 的协议洞察和初始发现工作。该项目首次证明了 Lingma 的私有本地 IPC 协议可以桥接到标准 HTTP API 端点。Lingma Proxy 保留该 IPC 路径作为兼容性后端，并使用更广泛的 OpenAI/Anthropic 兼容性、工具模拟、图像处理、桌面应用支持、请求/日志检查、跨平台打包和发布自动化对其进行扩展。默认的**远程 API 模式**是一个独立后端，直接调用 Lingma 远程 API，在上面单独记录。

## 许可证

此仓库现在包含 `LICENSE` 文件，用于在此仓库中进行的原始贡献。

重要边界：

- MIT 许可适用于 Tiancheng Lu 和贡献者在此仓库中的原始贡献。
- IPC 插件模式设计受 `coolxll/lingma-ipc-proxy` 启发。
- 由于上游仓库在添加此文件时未发布明确的开源根许可证，此仓库不代表上游作者重新许可第三方材料。

如果上游项目后来发布明确许可证，此仓库可以简化并相应对齐。
