# Lingma Proxy Architecture

This document describes the current architecture of **Lingma Proxy**, including both backend modes:

- `remote`: the default and recommended mode, calling Lingma / QoderCN remote HTTP APIs directly with detected credentials
- `ipc`: a compatibility mode that bridges to the local Lingma / QoderCN runtime transport

---

## 1. System Overview

```mermaid
flowchart LR
    A["Clients<br/>Claude Code / Hermes / Cline / Continue / OpenAI SDK / Anthropic SDK"]
    B["internal/httpapi<br/>OpenAI + Anthropic compatible routes"]
    C["internal/service<br/>request normalization / session policy / streaming / fallback"]
    D["internal/toolemulation<br/>tool prompt injection + action block parsing"]
    E["internal/lingmaipc<br/>WebSocket / Named Pipe"]
    F["internal/remote<br/>credential detection / model list / chat / SSE"]
    G["Lingma / QoderCN local runtime"]
    H["Lingma / QoderCN remote API"]
    I["Desktop app<br/>Wails GUI / logs / token stats / persisted state"]

    A --> B
    I --> B
    B --> C
    C --> D
    C --> E
    C --> F
    E --> G
    F --> H
```

---

## 2. Runtime Modes

### 2.1 Remote API mode

`backend=remote`

- Reads Lingma / QoderCN remote base URL from config, environment, or detected local runtime logs
- Loads credentials from:
  - explicit `remote_auth_file`
  - or detected Lingma / QoderCN login cache
- Calls remote model list and chat endpoints directly
- Supports timeout / 429 / 5xx fallback across available remote models
- Does not use local plugin session environment knobs
- Avoids IDE/plugin IPC session lifetime, working directory, and extension environment limitations

### 2.2 IPC plugin mode

`backend=ipc`

- Reads local runtime transport information
- Connects through:
  - WebSocket on macOS / Linux
  - Named Pipe on Windows
- Reuses Lingma / QoderCN session semantics
- Session/environment options in the desktop UI apply only here
- This mode is based on the IPC protocol insight from `coolxll/lingma-ipc-proxy`

Validated runtime behavior:

Full IPC generation requires a runtime that exposes the session creation RPCs used by the proxy. In practice, keep the QoderCN desktop app or a supported Tongyi Lingma desktop / legacy Lingma runtime running. The VS Code extension alone is only a partial discovery/runtime surface.

| Runtime | IPC status |
| --- | --- |
| QoderCN desktop app only | Full endpoint matrix passed on macOS WebSocket. |
| QoderCN desktop app plus `alibaba-cloud.tongyi-lingma` VS Code extension | Full endpoint matrix passed; auto-detection prefers QoderCN. |
| JetBrains Tongyi Lingma plugin in IntelliJ IDEA | Full endpoint matrix passed on macOS WebSocket using `~/.lingma`. |
| Tongyi Lingma / legacy Lingma runtime | Supported as fallback. |
| `alibaba-cloud.tongyi-lingma` VS Code extension only | Partial only: model discovery works, but full generation fails because this runtime does not support the `session/new` RPC. |
| Windows QoderCN | Not yet verified on a Windows machine or VM. |

---

## 3. Module Responsibilities

### 3.1 `cmd/lingma-ipc-proxy`

Entry point and config loading.

Responsibilities:

- parse CLI flags
- merge config file + environment + flags
- choose backend mode
- build `service.Config`
- start `internal/httpapi.Server`

Important config fields:

- `backend`
- `transport`
- `websocket_url`
- `pipe`
- `remote_base_url`
- `remote_auth_file`
- `remote_version`
- `remote_fallback_enabled`
- `remote_fallback_models`

### 3.2 `internal/httpapi`

Compatibility layer for OpenAI and Anthropic style APIs.

Primary routes:

- `GET /v1/models`
- `POST /v1/chat/completions`
- `POST /v1/messages`
- `GET /health`
- `GET /props`

Responsibilities:

- normalize OpenAI / Anthropic requests into `service.ChatRequest`
- convert service results back to OpenAI / Anthropic payloads
- stream SSE responses
- sanitize and record request / response payloads for debug UI

### 3.3 `internal/service`

Core orchestration layer.

Responsibilities:

- choose active backend
- warm up backend connection / credentials
- list models
- generate non-streaming responses
- generate streaming responses
- apply session reuse policy in IPC mode
- inject / parse tool emulation
- normalize image inputs
- apply remote fallback order

Important behavior split:

- IPC path uses `internal/lingmaipc`
- Remote path uses `internal/remote`

### 3.4 `internal/lingmaipc`

Local transport client for Lingma / QoderCN IPC.

Responsibilities:

- detect WebSocket / pipe endpoint, preferring QoderCN runtime files before Lingma runtime files
- provide the runtime-specific IPC image URI scheme (`qodercn:///...` for QoderCN, `lingma:///...` for legacy Lingma)
- dial and reconnect
- send RPC messages such as:
  - `session/new`
  - `session/prompt`
  - `session/set_model`
  - `chat/deleteSessionById`
- consume `session/update` notifications

### 3.5 `internal/remote`

Remote HTTP client for Lingma / QoderCN cloud APIs.

Responsibilities:

- resolve base URL
- load and validate credentials
- derive machine / user identity for remote auth
- list remote models
- call remote chat endpoint
- handle remote SSE streaming

### 3.6 `internal/toolemulation`

Prompt-based tool bridge for models that do not expose native tool calling in Lingma transport.

Responsibilities:

- extract tool definitions from OpenAI / Anthropic requests
- append tool contract to prompt
- parse JSON action blocks from model output
- project tool calls back to:
  - Anthropic `tool_use`
  - OpenAI `tool_calls`

---

## 4. Request Flow

### 4.1 Shared ingress flow

```mermaid
sequenceDiagram
    participant Client
    participant HTTP as httpapi
    participant Service as service

    Client->>HTTP: OpenAI/Anthropic request
    HTTP->>HTTP: normalize request
    HTTP->>Service: Generate / GenerateStream
```

### 4.2 IPC backend flow

```mermaid
sequenceDiagram
    participant Service
    participant Tool as toolemulation
    participant IPC as lingmaipc
    participant Plugin as Lingma plugin

    Service->>Tool: inject tool contract if needed
    Service->>IPC: ensure connected
    Service->>IPC: create/reuse session
    Service->>IPC: session/prompt
    IPC->>Plugin: RPC message
    Plugin-->>IPC: session/update chunks
    IPC-->>Service: stream events
    Service-->>Service: parse tool blocks / image references / stop reason
```

### 4.3 Remote backend flow

```mermaid
sequenceDiagram
    participant Service
    participant Remote as remote client
    participant API as Lingma remote API

    Service->>Remote: load credentials / ensure client
    Service->>Remote: list models if needed
    Service->>Remote: chat request
    Remote->>API: HTTPS request
    API-->>Remote: JSON or SSE response
    Remote-->>Service: normalized result
    Service-->>Service: fallback to next model when allowed
```

---

## 5. Remote Fallback Strategy

Remote fallback is used only when all conditions are true:

- `backend=remote`
- `remote_fallback_enabled=true`
- request has not emitted stream output yet
- upstream error matches timeout / 429 / 5xx class

Current default order:

1. `kmodel`
2. `mmodel`
3. `dashscope_qwen3_coder`
4. `dashscope_qmodel`
5. `dashscope_qwen_max_latest`
6. `dashscope_qwen_plus_20250428_thinking`

Before using that order, the service filters candidates against the actual `/v1/models` result from the remote backend so unavailable models are skipped.

---

## 6. Desktop App Architecture

The Wails desktop app is a management UI around the local proxy process.

Responsibilities:

- start / stop / restart proxy
- show current backend and resolved endpoints
- persist:
  - request history
  - logs
  - token statistics
- show detected IPC and remote credentials metadata
- edit config and restart proxy on save

Persisted local state:

- config: `~/.config/lingma-proxy/config.json`
- legacy config fallback: `~/.config/lingma-ipc-proxy/config.json`
- UI/runtime state: `~/.config/lingma-ipc-proxy/app-state.json`

Production packaging rules:

- desktop packages keep Wails DevTools enabled so the right-click default context menu can open `Inspect Element`
- packaged apps should not auto-open inspector by default
- launch with `LINGMA_DESKTOP_DEBUG=1` only when the inspector should open immediately on startup
- local-only rebuilds may opt out with `ENABLE_DEVTOOLS=0 ./scripts/rebuild-local-app.sh`

---

## 7. Key Design Decisions

### 7.1 Why keep both IPC and remote modes?

Because the two modes solve different problems:

- Remote mode avoids plugin runtime coupling and is usually better for third-party agent clients.
- IPC mode preserves plugin session semantics and remains useful when the caller specifically wants the local plugin's context or model list.

### 7.2 Why keep tool emulation even with remote mode?

Because Lingma-exposed models are not guaranteed to speak OpenAI/Anthropic native tool protocol consistently across all routes. The proxy must keep a stable external contract even when the upstream model capability is uneven.

### 7.3 Why persist requests and token stats in the desktop app?

Because the GUI is used as an operational console, not a transient preview. Users need model usage, logs, and recent traffic to survive app restarts.

---

## 8. Known Boundaries

- IPC mode still has stronger environment coupling with the local Lingma plugin
- remote credential detection depends on local Lingma cache / auth file layout
- image payloads are sanitized in persisted request logs to avoid oversized local state
- request history may contain mixed models in remote mode when fallback is triggered or when different clients specify different models

---

## 9. Files to Read First

If you are extending the system, start here:

- `cmd/lingma-ipc-proxy/main.go`
- `internal/httpapi/server.go`
- `internal/service/service.go`
- `internal/lingmaipc/*`
- `internal/remote/*`
- `desktop/app.go`
- `desktop/main.go`

---

## 10. 架构、传输检测与后端部署参考（自 README「架构 / 传输检测 / 后端模式」章节移入）

以下三节自 `README.zh-CN.md` 移入，内容保持原样（仅标题层级调整）；README 现只保留速览与配置要点并链接本文。

### 架构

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

#### 模块布局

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

### 传输检测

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

### 后端模式

#### 远程 API 模式（默认，推荐）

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

#### IPC 插件模式

IPC 模式与本地 Lingma IDE 插件通信：

```bash
lingma-proxy --backend ipc --transport auto --port 8095
```

当 QoderCN、IntelliJ IDEA 带 Tongyi Lingma 插件、VS Code 带 Lingma 插件或另一个支持的 Lingma 运行时已运行时使用此模式，当您想要插件会话行为时，或当您想要本地插件暴露的确切模型列表时。与远程 API 模式相比，IPC 模式更紧密耦合到 IDE/插件进程，可能受该进程的会话、当前项目和本地环境影响。

#### Docker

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

#### Linux 桌面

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

#### Linux CLI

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

---

Document version: 2026-11-18
