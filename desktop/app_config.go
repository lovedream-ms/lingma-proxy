package main

import (
	"encoding/json"
	"fmt"
	"lingma-ipc-proxy/internal/lingmaipc"
	"lingma-ipc-proxy/internal/remote"
	"lingma-ipc-proxy/internal/service"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"
)

// DetectionInfo exposes non-sensitive resolved connection details for the UI.
type DetectionInfo struct {
	ListenURL               string `json:"listenUrl"`
	Backend                 string `json:"backend"`
	BackendLabel            string `json:"backendLabel"`
	IPCSuccess              bool   `json:"ipcSuccess"`
	IPCTransport            string `json:"ipcTransport,omitempty"`
	IPCEndpoint             string `json:"ipcEndpoint,omitempty"`
	IPCError                string `json:"ipcError,omitempty"`
	RemoteBaseURL           string `json:"remoteBaseUrl"`
	RemoteBaseURLSource     string `json:"remoteBaseUrlSource,omitempty"`
	RemoteProxyURL          string `json:"remoteProxyUrl,omitempty"`
	RemoteProxySource       string `json:"remoteProxySource,omitempty"`
	RemoteProxyError        string `json:"remoteProxyError,omitempty"`
	RemoteCredentialSuccess bool   `json:"remoteCredentialSuccess"`
	RemoteCredentialSource  string `json:"remoteCredentialSource,omitempty"`
	RemoteUserID            string `json:"remoteUserId,omitempty"`
	RemoteMachineID         string `json:"remoteMachineId,omitempty"`
	RemoteTokenExpireAt     string `json:"remoteTokenExpireAt,omitempty"`
	RemoteTokenExpired      bool   `json:"remoteTokenExpired"`
	RemoteCredentialError   string `json:"remoteCredentialError,omitempty"`
}

// GetConfig returns the current configuration.
// Timeout is returned in seconds for frontend convenience.
func (a *App) GetConfig() service.Config {
	a.mu.RLock()
	cfg := a.cfg
	a.mu.RUnlock()
	cfg.Timeout = cfg.Timeout / time.Second
	cfg.WarmupTimeout = cfg.WarmupTimeout / time.Second
	return cfg
}

// GetDetectionInfo returns resolved IPC/remote details without exposing tokens.
func (a *App) GetDetectionInfo() DetectionInfo {
	a.mu.RLock()
	cfg := a.cfg
	addr := a.addr
	a.mu.RUnlock()

	if strings.TrimSpace(addr) == "" {
		addr = fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	}
	baseURL := remote.ResolveBaseURLWithSource(cfg.RemoteBaseURL)
	proxyURL, proxySource := remote.ProxySource(cfg.RemoteProxyURL)
	info := DetectionInfo{
		ListenURL:           "http://" + addr,
		Backend:             string(cfg.Backend),
		BackendLabel:        backendLabel(cfg.Backend),
		RemoteBaseURL:       baseURL.URL,
		RemoteBaseURLSource: baseURL.Source,
		RemoteProxyURL:      proxyURL,
		RemoteProxySource:   proxySource,
	}
	if err := remote.ValidateProxyURL(proxyURL); err != nil {
		info.RemoteProxyError = err.Error()
	}

	if opts, err := lingmaipc.ResolveDialOptions(cfg.Transport, cfg.Pipe, cfg.WebSocketURL); err == nil {
		info.IPCSuccess = true
		info.IPCTransport = string(opts.Transport)
		switch opts.Transport {
		case lingmaipc.TransportPipe:
			info.IPCEndpoint = opts.PipePath
		case lingmaipc.TransportWebSocket:
			info.IPCEndpoint = opts.WebSocketURL
		}
	} else {
		info.IPCError = err.Error()
	}

	if cred, err := remote.LoadCredential(cfg.RemoteAuthFile); err == nil {
		info.RemoteCredentialSuccess = true
		info.RemoteCredentialSource = cred.Source
		info.RemoteUserID = maskIdentifier(cred.UserID)
		info.RemoteMachineID = maskIdentifier(cred.MachineID)
		info.RemoteTokenExpired = remote.IsExpired(cred, 0)
		if cred.TokenExpireTime > 0 {
			info.RemoteTokenExpireAt = time.UnixMilli(cred.TokenExpireTime).Format(time.RFC3339)
		}
	} else {
		info.RemoteCredentialError = err.Error()
	}

	return info
}

// UpdateConfig updates the configuration, saves to file, and restarts the proxy if running.
// Frontend sends Timeout in seconds; we convert to time.Duration.
func (a *App) UpdateConfig(cfg service.Config) error {
	cfg = service.NormalizeRuntimeSettings(cfg)
	if err := cfg.ValidateRuntimeSettings(); err != nil {
		return err
	}
	if err := remote.ValidateProxyURL(cfg.RemoteProxyURL); err != nil {
		return err
	}
	// Convert seconds -> Duration if frontend sent a small value
	if cfg.Timeout > 0 && cfg.Timeout < time.Second {
		cfg.Timeout = cfg.Timeout * time.Second
	}
	if cfg.WarmupTimeout > 0 && cfg.WarmupTimeout < time.Second {
		cfg.WarmupTimeout = cfg.WarmupTimeout * time.Second
	}
	if cfg.WarmupTimeout <= 0 {
		cfg.WarmupTimeout = proxyWarmupTimeout
	}

	a.mu.RLock()
	previousConfig := a.cfg
	wasRunning := a.running
	a.mu.RUnlock()
	if err := a.applyAutoStart(cfg.AutoStartOnBoot); err != nil {
		return fmt.Errorf("configure login startup: %w", err)
	}
	if err := a.saveConfig(cfg); err != nil {
		if rollbackErr := a.applyAutoStart(previousConfig.AutoStartOnBoot); rollbackErr != nil {
			return fmt.Errorf("save config: %v; restore login startup: %w", err, rollbackErr)
		}
		return fmt.Errorf("save config: %w", err)
	}
	a.mu.Lock()
	a.cfg = cfg
	a.pruneHistoryLocked()
	a.flushAppStateLocked()
	a.mu.Unlock()
	a.emitLog("info", "Config saved to file")

	if wasRunning {
		if err := a.StopProxy(); err != nil {
			return fmt.Errorf("stop failed: %w", err)
		}
		return a.StartProxy()
	}
	return nil
}

func (a *App) applyAutoStart(enabled bool) error {
	if a.autostarter == nil {
		if !enabled {
			return nil
		}
		return fmt.Errorf("cannot resolve executable for login startup")
	}
	if enabled {
		// Refresh the executable path after an application upgrade or move.
		return a.autostarter.Enable()
	}
	registered, err := a.autostarter.IsEnabled()
	if err != nil || !registered {
		return err
	}
	return a.autostarter.Disable()
}

func (a *App) saveConfig(cfg service.Config) error {
	path, err := configSavePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}

	timeoutSec := int(cfg.Timeout.Seconds())
	fileCfg := map[string]any{
		"host":                       cfg.Host,
		"port":                       cfg.Port,
		"backend":                    string(cfg.Backend),
		"transport":                  string(cfg.Transport),
		"pipe":                       cfg.Pipe,
		"websocket_url":              cfg.WebSocketURL,
		"remote_base_url":            cfg.RemoteBaseURL,
		"remote_auth_file":           cfg.RemoteAuthFile,
		"remote_proxy_url":           cfg.RemoteProxyURL,
		"remote_version":             cfg.RemoteVersion,
		"cwd":                        cfg.Cwd,
		"current_file_path":          cfg.CurrentFilePath,
		"mode":                       cfg.Mode,
		"model":                      cfg.Model,
		"shell_type":                 cfg.ShellType,
		"session_mode":               string(cfg.SessionMode),
		"timeout":                    timeoutSec,
		"warmup_timeout":             int(cfg.WarmupTimeout.Seconds()),
		"remote_fallback_enabled":    cfg.RemoteFallbackEnabled,
		"remote_fallback_models":     cfg.RemoteFallbackModels,
		"auto_start_on_boot":         cfg.AutoStartOnBoot,
		"max_concurrent_requests":    cfg.MaxConcurrentRequests,
		"remote_retry_count":         cfg.RemoteRetryCount,
		"remote_retry_base_delay_ms": cfg.RemoteRetryBaseDelayMS,
		"aggregate_tool_stream":      cfg.AggregateToolStream,
		"model_aliases":              cfg.ModelAliases,
		"api_key":                    cfg.APIKey,
		"admin_key":                  cfg.AdminKey,
		"allowed_origins":            cfg.AllowedOrigins,
		"log_mode":                   cfg.LogMode,
		"log_body_max_bytes":         cfg.LogBodyMaxBytes,
		"log_max_bytes":              cfg.LogMaxBytes,
		"log_retention_days":         cfg.LogRetentionDays,
		"max_request_bytes":          cfg.MaxRequestBytes,
		"queue_timeout_seconds":      cfg.QueueTimeoutSeconds,
	}

	// Preserve configuration fields not managed by the current UI version.
	existing := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &existing); err != nil {
			return fmt.Errorf("read existing config: %w", err)
		}
	}
	if existing == nil {
		existing = map[string]any{}
	}
	for key, value := range fileCfg {
		existing[key] = value
	}
	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return err
	}

	return atomicClientWrite(path, data)
}

func effectiveWarmupTimeout(cfg service.Config) time.Duration {
	if cfg.WarmupTimeout <= 0 {
		return proxyWarmupTimeout
	}
	return cfg.WarmupTimeout
}

func defaultConfig() service.Config {
	cfg := service.Config{
		Host:                  "127.0.0.1",
		Port:                  8095,
		Backend:               service.BackendRemote,
		Transport:             lingmaipc.TransportAuto,
		Cwd:                   defaultCwd(),
		Mode:                  "agent",
		Model:                 "kmodel",
		ShellType:             defaultShellType(),
		SessionMode:           service.SessionModeAuto,
		Timeout:               0,
		WarmupTimeout:         proxyWarmupTimeout,
		RemoteFallbackEnabled: true,
		RemoteFallbackModels:  service.DefaultRemoteFallbackModels(),
	}

	// Try to load config file from multiple locations
	configPaths := configSearchPaths()
	for _, configPath := range configPaths {
		if info, err := os.Stat(configPath); err == nil && !info.IsDir() {
			if data, err := os.ReadFile(configPath); err == nil {
				var fileCfg struct {
					service.RuntimeSettingsFile
					Host                  string   `json:"host"`
					Port                  int      `json:"port"`
					Backend               string   `json:"backend"`
					Transport             string   `json:"transport"`
					Pipe                  string   `json:"pipe"`
					WebSocketURL          string   `json:"websocket_url"`
					RemoteBaseURL         string   `json:"remote_base_url"`
					RemoteAuthFile        string   `json:"remote_auth_file"`
					RemoteProxyURL        string   `json:"remote_proxy_url"`
					RemoteVersion         string   `json:"remote_version"`
					Cwd                   string   `json:"cwd"`
					CurrentFilePath       string   `json:"current_file_path"`
					Mode                  string   `json:"mode"`
					Model                 string   `json:"model"`
					ShellType             string   `json:"shell_type"`
					SessionMode           string   `json:"session_mode"`
					TimeoutSeconds        int      `json:"timeout"`
					WarmupTimeoutSeconds  int      `json:"warmup_timeout"`
					RemoteFallbackEnabled *bool    `json:"remote_fallback_enabled"`
					RemoteFallbackModels  []string `json:"remote_fallback_models"`
					AutoStartOnBoot       bool     `json:"auto_start_on_boot"`
				}
				if err := json.Unmarshal(data, &fileCfg); err == nil {
					fileCfg.RuntimeSettingsFile.Apply(&cfg)
					if fileCfg.Host != "" {
						cfg.Host = fileCfg.Host
					}
					if fileCfg.Port > 0 {
						cfg.Port = fileCfg.Port
					}
					if fileCfg.Backend != "" {
						cfg.Backend = service.BackendMode(fileCfg.Backend)
					}
					if fileCfg.Transport != "" {
						if t, err := lingmaipc.ParseTransport(fileCfg.Transport); err == nil {
							cfg.Transport = t
						}
					}
					if fileCfg.Pipe != "" {
						cfg.Pipe = fileCfg.Pipe
					}
					if fileCfg.WebSocketURL != "" {
						cfg.WebSocketURL = fileCfg.WebSocketURL
					}
					if fileCfg.RemoteBaseURL != "" {
						cfg.RemoteBaseURL = fileCfg.RemoteBaseURL
					}
					if fileCfg.RemoteAuthFile != "" {
						cfg.RemoteAuthFile = fileCfg.RemoteAuthFile
					}
					if fileCfg.RemoteProxyURL != "" {
						cfg.RemoteProxyURL = fileCfg.RemoteProxyURL
					}
					if fileCfg.RemoteVersion != "" {
						cfg.RemoteVersion = fileCfg.RemoteVersion
					}
					if fileCfg.Cwd != "" {
						cfg.Cwd = fileCfg.Cwd
					}
					if fileCfg.CurrentFilePath != "" {
						cfg.CurrentFilePath = fileCfg.CurrentFilePath
					}
					if fileCfg.Mode != "" {
						cfg.Mode = fileCfg.Mode
					}
					if fileCfg.Model != "" {
						cfg.Model = fileCfg.Model
					}
					if fileCfg.ShellType != "" {
						cfg.ShellType = fileCfg.ShellType
					}
					if fileCfg.SessionMode != "" {
						cfg.SessionMode = service.SessionMode(fileCfg.SessionMode)
					}
					if fileCfg.TimeoutSeconds >= 0 {
						cfg.Timeout = time.Duration(fileCfg.TimeoutSeconds) * time.Second
					}
					if fileCfg.WarmupTimeoutSeconds > 0 {
						cfg.WarmupTimeout = time.Duration(fileCfg.WarmupTimeoutSeconds) * time.Second
					}
					if fileCfg.RemoteFallbackEnabled != nil {
						cfg.RemoteFallbackEnabled = *fileCfg.RemoteFallbackEnabled
					}
					if len(fileCfg.RemoteFallbackModels) > 0 {
						cfg.RemoteFallbackModels = cleanConfigStrings(fileCfg.RemoteFallbackModels)
					}
					cfg.AutoStartOnBoot = fileCfg.AutoStartOnBoot
				}
				break // loaded successfully
			}
		}
	}

	return service.NormalizeRuntimeSettings(cfg)
}

func backendLabel(backend service.BackendMode) string {
	switch backend {
	case service.BackendRemote:
		return "远端 API"
	default:
		return "IPC 插件"
	}
}

func cleanConfigStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		item := strings.TrimSpace(value)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

func configSavePath() (string, error) {
	if path := strings.TrimSpace(os.Getenv("LINGMA_PROXY_CONFIG")); path != "" {
		return path, nil
	}
	for _, path := range configSearchPaths() {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "lingma-proxy", "config.json"), nil
}

func configSearchPaths() []string {
	if path := strings.TrimSpace(os.Getenv("LINGMA_PROXY_CONFIG")); path != "" {
		return []string{path}
	}
	var paths []string
	// 1. Executable directory (for dev / portable mode)
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), "lingma-proxy.json"))
		paths = append(paths, filepath.Join(filepath.Dir(exe), "lingma-ipc-proxy.json"))
	}
	// 2. Current working directory
	if wd, err := os.Getwd(); err == nil {
		paths = append(paths, filepath.Join(wd, "lingma-proxy.json"))
		paths = append(paths, filepath.Join(wd, "lingma-ipc-proxy.json"))
	}
	// 3. User home directory
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, "lingma-proxy.json"))
		paths = append(paths, filepath.Join(home, "lingma-ipc-proxy.json"))
		paths = append(paths, filepath.Join(home, ".config", "lingma-proxy", "config.json"))
		paths = append(paths, filepath.Join(home, ".config", "lingma-ipc-proxy", "config.json"))
	}
	return paths
}

func defaultCwd() string {
	// Use the user's home directory as the default working directory
	// so it works out-of-the-box regardless of where the app is launched.
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

func defaultShellType() string {
	if goruntime.GOOS == "windows" {
		return "powershell"
	}
	if goruntime.GOOS == "darwin" {
		return "zsh"
	}
	return "bash"
}

func transportFallbackHint() string {
	return "请确认 Lingma / QoderCN 已启动并登录；如果自动探测失败，请到设置页手动填写：远端 API 官方默认域名 https://lingma.alibabacloud.com，企业版请填写你的专属域名；macOS WebSocket 示例 ws://127.0.0.1:36510/，macOS Socket 示例 ~/Library/Application Support/QoderCN/SharedClientCache/qodercn.sock，Windows Named Pipe 示例 \\\\.\\pipe\\lingma-xxxx 或 \\\\.\\pipe\\qodercn-xxxx。"
}

func warmupFallbackHint(backend service.BackendMode) string {
	if backend == service.BackendRemote {
		return "请检查设置页“当前解析结果”里的远端域名是否为官方或企业专属 API 域名；如果出现 OSS/静态资源域名或模型列表 404，请手动填写远端 API 官方默认域名 https://lingma.alibabacloud.com，企业版请填写你的专属域名，并确认登录态未过期。"
	}
	return "请确认 Lingma / QoderCN 已启动并登录；如果自动探测失败，请到设置页手动填写：macOS WebSocket 示例 ws://127.0.0.1:36510/，macOS Socket 示例 ~/Library/Application Support/QoderCN/SharedClientCache/qodercn.sock，Windows Named Pipe 示例 \\\\.\\pipe\\lingma-xxxx 或 \\\\.\\pipe\\qodercn-xxxx。"
}
