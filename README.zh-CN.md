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
当前桌面应用版本：`v1.7.0`。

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
| 运行指标 | `GET /metrics` | Prometheus 文本；`?format=json` 返回桌面「运行统计」卡片快照 |
| LM Studio / Ollama 发现 | `GET /api/v1/models`, `GET /api/tags`, `GET /props` | 支持 |
| OpenAI Chat Completions | `POST /v1/chat/completions` | 流式和非流式 |
| OpenAI Chat 别名 | `POST /api/v1/chat/completions` | 支持 |
| OpenAI Responses | `POST /v1/responses`, `POST /api/v1/responses` | 流式和非流式；Codex CLI 必需 |
| Anthropic Messages | `POST /v1/messages` | 流式和非流式 |

## 功能概览

本分支相对原始协议概念验证新增的完整功能清单——函数调用与工具结果延续、Anthropic 流式工具调用加固、图像输入与规范化、远程模式图像直传、请求日志图像脱敏、请求参数兼容性、macOS / Windows 桌面应用与跨平台发布打包，以及 OpenAI / Anthropic 字段兼容列表、推理/思考支持、IPC 推理兼容性矩阵和图像兼容性验证表——统一记录在 [CHANGELOG.md](./CHANGELOG.md) 的「分支功能概览」一节。

## 架构与后端模式

系统架构、模块职责、请求流程、传输检测矩阵与部署细节（远程凭据、服务器导出包、企业代理、Docker、Linux 桌面与 Linux CLI）统一见 [docs/architecture.md](docs/architecture.md)。

两种后端模式速览：

| 模式 | 启动命令 | 适用场景 |
| --- | --- | --- |
| 远程 API（默认，推荐） | `lingma-proxy --backend remote --port 8095` | 直接调用 Lingma / QoderCN 远程 API；读取本地登录缓存或 `--remote-auth-file` 凭据文件；不受 IDE 插件会话状态限制 |
| IPC 插件 | `lingma-proxy --backend ipc --transport auto --port 8095` | 桥接本地 QoderCN / Lingma IDE 运行时，复用插件会话行为与本地插件暴露的模型列表 |

自动检测失败时，可在桌面设置页手动设置路径，或传递 `--transport`、`--ws-url`、`--pipe` 标志；各平台默认传输与检测来源见 [docs/architecture.md](docs/architecture.md)。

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

### 配置热重载

代理运行时会轮询正在使用的配置文件（`-config` / `LINGMA_PROXY_CONFIG` 指定的路径；未指定配置文件时不轮询），发现变更即校验并生效，无需重启：

- 校验失败（例如日志模式拼错、并发数越界）时保留原配置，只在日志里报告错误，运行中的代理不受坏文件影响。
- 生效范围是运行时设置：`model_aliases`、`api_key`、`admin_key`、`allowed_origins`、`log_mode`、`log_body_max_bytes`、`log_max_bytes`、`log_retention_days`、`max_request_bytes`、`queue_timeout_seconds`、`max_concurrent_requests`、`remote_retry_count`、`remote_retry_base_delay_ms`、`aggregate_tool_stream`。
- 其余键（`host`、`port`、`backend`、`transport`、`pipe`、`websocket_url`、`cwd`、`mode`、`session_mode` 等监听地址与会话身份相关项）仍需重启，重载日志会逐条点名，例如 `these config keys need a proxy restart to take effect: backend, host, port`。
- 重载沿用启动时的优先级：文件里显式写出的值生效，留空的键回落到环境变量与默认值（`LINGMA_PROXY_*` 始终优先）。
- 改动 `remote_retry_count` / `remote_retry_base_delay_ms` / `remote_base_url` / `remote_auth_file` / `remote_proxy_url` / `remote_version` / `timeout` 会丢弃缓存的上游客户端，下一个请求按新配置重建。
- 改动 `model_aliases` 会清空模型目录缓存，下一次请求按新别名重建对外模型名。
- `max_concurrent_requests` 由可伸缩的并发闸门承载：调小后随在途请求排空生效，调大会立刻唤醒排队中的请求。桌面「运行统计」卡片的并发上限与 `lingma_proxy_semaphore_capacity` 同步变化。
- 桌面版在设置页保存时仍会重启代理（会话与监听地址可能同时变化）；文件轮询主要服务无头版和 SSH 上手改配置的场景。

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

## 运行指标

`GET /metrics` 输出进程内累计的运行指标，默认是 Prometheus 文本 exposition 0.0.4，加 `?format=json` 返回桌面「运行统计」卡片使用的快照。它与 `/debug/requests` 共用同一套访问控制：配置了 `admin_key` 时必须带 `Authorization: Bearer <admin_key>`，否则只允许已认证的本机回环访问。抓取本身不会被记入调试历史，也不会推进 `/metrics` 里的请求计数。

```bash
curl -H 'Authorization: Bearer <admin_key>' http://127.0.0.1:8095/metrics
curl -H 'Authorization: Bearer <admin_key>' 'http://127.0.0.1:8095/metrics?format=json'
```

指标家族以 `lingma_proxy_` 为前缀：`requests_total{protocol,method,status}`、`request_duration_seconds{protocol}`、`queue_wait_seconds{protocol}`、`time_to_first_token_seconds{protocol}`、`tokens_total{model,direction,estimated}`、`upstream_attempts_total{model,outcome}`、`upstream_results_total{result}`、`errors_total{code}`、`llm_requests_total{protocol,model,outcome}`、`inflight_requests{phase}`、`semaphore_capacity`、`build_info{version,backend}` 以及 `runtime_goroutines` / `runtime_heap_alloc_bytes` / `runtime_uptime_seconds`。`protocol` 只取 `anthropic`、`openai_chat`、`openai_responses`、`other` 四个枚举值，标签里不会出现请求 ID、会话 ID 或客户端地址，因此基数可控。

语义要点：

- 计数器是进程累计值，重启归零；跨重启的趋势请用 Prometheus 的 `rate()` / `increase()` 拼接，而不是把两次抓取相加。
- 指标独立于 16 MiB / 7 天的调试日志环形缓冲，日志被淘汰后 `/metrics` 仍然能回答总量与分位延迟。
- `tokens_total` 的 `estimated="true"` 表示该请求的 token 来自本地估算而非上游 usage；估算占比同时出现在 JSON 快照的 `totals.estimatedShare`。
- 流式响应在返回响应头后客户端断开时，状态码仍记为 200，与 `/debug/requests` 的口径一致。
- `inflight_requests` 与 `semaphore_capacity` 在抓取时刻遍历在途请求计算，不额外增加请求路径上的锁竞争。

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

本地发布候选流程、GitHub 发布工作流与清单、`./scripts/release-check.sh` 门控顺序、DevTools 打包约定以及建议的发布摘要模板，统一见 [CHANGELOG.md](./CHANGELOG.md) 的「发布计划」一节。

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
