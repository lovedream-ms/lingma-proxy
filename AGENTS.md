# AGENTS.md

lingma-ipc-proxy — Lingma IDE Plugin API 适配层，提供 OpenAI/Anthropic 兼容接口。

## 项目定位

将 Lingma VS Code 插件的私有 IPC/HTTP 协议转换为标准的 OpenAI/Anthropic API，使第三方客户端（如 Claude Code、Continue、Cline 等）可以无缝接入 Lingma 后端模型（Qwen、Kimi、MiniMax 等）。

## 命令

```bash
# Windows（当前主工作区 C:\extern\externLib\lingma-proxy）
powershell -File scripts/build-all.ps1        # 统一构建入口：自带 cache/toolchain 下的 Go 1.23.6 / Node 20.20.2，产出桌面版
powershell -File scripts/build-all.ps1 -Target Headless   # 仅构建无头版

# 本地快速验证（bash，工具链用仓库内置的 cache/toolchain/go）
export PATH="C:\extern\externLib\lingma-proxy\cache\toolchain\go\bin:$PATH"
export GOPATH="C:\extern\externLib\lingma-proxy\cache\gopath"
export GOCACHE="C:\extern\externLib\lingma-proxy\cache\gocache"
export GOTOOLCHAIN=local
gofmt -w .                        # 格式化
go build ./...                    # 编译
go test ./...                     # 全部测试

# macOS 工作区（/Users/tiancheng/OpenSources/lingma-ipc-proxy）
./scripts/rebuild-local-app.sh    # 本地桌面版：打包 -> 制停旧进程 -> 覆盖 /Applications -> 重新打开
ENABLE_DEVTOOLS=0 ./scripts/rebuild-local-app.sh  # 本地桌面版：关闭 DevTools 右键菜单
```

## 强制规则（必须遵守）

### 1. 迭代文档维护（最高优先级）

**每次修改完代码后，必须立即更新 `ITERATION.md`。**

更新内容必须包括：
- 修改的文件和具体变更点
- 修改的原因/背景
- 遇到的问题和根因分析
- 解决状态（✅ 已解决 / ⚠️ 部分解决 / ❌ 未解决）
- 验证结果

**`ITERATION.md` 不提交到 Git，已加入 `.gitignore`。**

如果忘记更新，必须在下次对话开始时补全。

### 2. 代码修改规范

- 编译通过后再告知用户测试（`go build` 无错误）
- 修改后重启代理再测试（`pkill` + `nohup`）
- 本地桌面版覆盖安装必须使用 `./scripts/rebuild-local-app.sh`，禁止手工执行“退出/复制/打开”零散步骤
- Release workflow 和默认本地重建都必须保留 Wails `-devtools` + `main.devtoolsBuild=true`，让桌面包右键菜单可打开 Inspect Element；只允许用 `ENABLE_DEVTOOLS=0` 关闭本地调试包
- 优先用 `search_replace` 修改现有文件，避免创建新文件
- 不主动创建 README/文档，除非用户明确要求
- 中文回复用户，代码注释保持英文

## 架构

- `cmd/lingma-ipc-proxy/` — 无头版入口（含 CLI 工具参数）
- `internal/httpapi/` — HTTP API 层（OpenAI + Anthropic + Responses 路由）
- `internal/lingmaipc/` — Lingma IPC 传输层（pipe/stdio；注意目录名不是 ipc）
- `internal/service/` — 业务逻辑（prompt 构建、session 管理、图片处理、双后端调度）
- `internal/remote/` — Remote HTTP 后端（直连 Lingma/Qoder 云端 API、凭据加载与平台适配）
- `internal/toolemulation/` — Tool Emulation（prompt 注入 + action block 解析）
- `internal/modelmeta/` — 模型元数据（上下文窗口、vision 能力）
- `internal/observe/` — 请求观测/日志记录
- `internal/deploy/` — server bundle 导出
- `internal/utils/` — 共享工具（TokenEstimator 是 token 估算唯一实现）
- `internal/version/` — 版本号常量
- `desktop/` — Wails 桌面版（Go 后端 + Vue 前端，`desktop/frontend/`）

## 关键设计

- **图片传输**：通过本地缓存目录生成运行时专属 URI；QoderCN 使用 `qodercn:///agent/file?path=`，旧 Lingma 使用 `lingma:///agent/file?path=`
- **工具调用**：Prompt Injection 方式，模型输出 `{"tool":"NAME","parameters":{...}}` 格式 action block
- **Session 复用**：首次请求创建 session，后续请求复用以保持对话上下文
- **流式输出**：SSE 格式，Anthropic 使用 `content_block_start/delta/stop` 事件序列

## 已知限制

- 工具调用依赖模型配合，**Qwen3-Coder 最可靠**，其他模型可能拒绝
- 图片传输依赖本地缓存目录结构
- Session 长时间不活动可能失效
