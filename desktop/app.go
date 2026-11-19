package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"lingma-ipc-proxy/desktop/autostart"
	"lingma-ipc-proxy/internal/httpapi"
	"lingma-ipc-proxy/internal/metrics"
	"lingma-ipc-proxy/internal/remote"
	"lingma-ipc-proxy/internal/service"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	feedbackPayloadCharLimit   = 16000
	feedbackStringFieldLimit   = 4096
	feedbackDefaultRangePreset = "30m"
	feedbackDesktopFolderName  = "Lingma Proxy Feedback"
	serverBundleFolderName     = "Lingma Proxy Server Bundles"
	proxyWarmupTimeout         = 30 * time.Second
	appStateFlushInterval      = 3 * time.Second
	appStatePersistRequestMax  = 300
	appStatePersistLogMax      = 1000
	appStatePersistBodyLimit   = 12000
	listSummaryMessageLimit    = 240
)

//go:embed wails.json
var wailsConfigJSON []byte

var desktopAppVersion = resolveDesktopAppVersion()

type wailsConfig struct {
	Info struct {
		ProductVersion string `json:"productVersion"`
	} `json:"info"`
}

func resolveDesktopAppVersion() string {
	var cfg wailsConfig
	if err := json.Unmarshal(wailsConfigJSON, &cfg); err == nil {
		if version := strings.TrimSpace(cfg.Info.ProductVersion); version != "" {
			return version
		}
	}
	return "dev"
}

// ProxyStatus represents the current proxy status
type ProxyStatus struct {
	Running   bool   `json:"running"`
	Addr      string `json:"addr"`
	Backend   string `json:"backend"`
	Models    int    `json:"models"`
	Model     string `json:"model,omitempty"`
	StartedAt string `json:"startedAt,omitempty"`
}

// App struct
type App struct {
	clientMu sync.Mutex

	ctx       context.Context
	cfg       service.Config
	mu        sync.RWMutex
	running   bool
	addr      string
	startedAt time.Time
	models    []ModelInfo
	server    *httpapi.Server
	requests  []RequestRecord
	logs      []AppLog
	stats     TokenStats
	// persistedMetrics holds the last /metrics snapshot read from the app-state
	// file until a live server can refresh it.
	persistedMetrics metrics.State
	quitting         bool
	stateFlushTimer  *time.Timer
	stateFlushAt     time.Time
	autostarter      autostart.Autostarter
	// configWatchCancel stops the hot-reload watcher started with the proxy.
	configWatchCancel context.CancelFunc
}

// NewApp creates a new App application struct
func NewApp() *App {
	a := &App{}
	if executable, err := os.Executable(); err == nil {
		a.autostarter = autostart.New("LingmaProxy", executable)
	}
	return a
}

// startup is called when the app starts
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.cfg = defaultConfig()
	if err := a.applyAutoStart(a.cfg.AutoStartOnBoot); err != nil {
		runtime.LogWarningf(a.ctx, "failed to configure login startup: %v", err)
	}
	if err := a.loadAppState(); err != nil {
		runtime.LogWarningf(a.ctx, "failed to load app state: %v", err)
	}

	// Auto-save default config on first run so users can find/edit it later
	if err := a.saveConfig(a.cfg); err != nil {
		runtime.LogWarningf(a.ctx, "failed to save default config: %v", err)
	}

	// Auto-start proxy so the app is usable immediately
	go func() {
		if err := a.StartProxy(); err != nil {
			a.emitLog("error", fmt.Sprintf("Auto-start failed: %v. %s", err, transportFallbackHint()))
		} else {
			a.emitLog("info", "Proxy auto-started")
		}
	}()
}

// onDomReady is called when the frontend DOM is ready
func (a *App) onDomReady(ctx context.Context) {
	a.ctx = ctx
}

// onSecondInstanceLaunch is called when user clicks the dock icon while app is already running.
// We show the window so the user can interact with it again.
func (a *App) onSecondInstanceLaunch(secondInstanceData options.SecondInstanceData) {
	a.ShowWindow()
}

// Closing the window leaves the proxy running; explicit Quit stops the app.
func (a *App) beforeClose(ctx context.Context) bool {
	a.mu.Lock()
	quitting := a.quitting
	a.mu.Unlock()
	if quitting {
		return false
	}
	a.HideWindow()
	return true
}

// ShowWindow shows the main window
func (a *App) ShowWindow() {
	runtime.Show(a.ctx)
	runtime.WindowShow(a.ctx)
	runtime.WindowUnminimise(a.ctx)
}

// HideWindow hides the main window
func (a *App) HideWindow() {
	hideDesktopWindow(a.ctx)
}

// MinimizeWindow minimises the main window.
func (a *App) MinimizeWindow() {
	runtime.WindowMinimise(a.ctx)
}

func (a *App) beginQuit() {
	go a.forceQuit()
}

// QuitApp fully quits the application
// ForceQuitApp stops the proxy and exits the desktop process immediately.
func (a *App) ForceQuitApp() {
	a.beginQuit()
}

func (a *App) GetAppVersion() string {
	return desktopAppVersion
}

// RequestQuitShortcut requires two shortcut presses to avoid accidental exits.
func (a *App) RequestQuitShortcut() {
	a.ShowWindow()
	runtime.EventsEmit(a.ctx, "app:confirm-force-quit")
}

func (a *App) forceQuit() {
	a.mu.Lock()
	if a.quitting {
		a.mu.Unlock()
		return
	}
	a.quitting = true
	a.flushAppStateLocked()
	a.mu.Unlock()

	a.emitLog("info", "正在停止代理并退出应用")

	done := make(chan struct{})
	go func() {
		if err := a.StopProxy(); err != nil {
			runtime.LogWarningf(a.ctx, "stop proxy before exit failed: %v", err)
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(1200 * time.Millisecond):
		runtime.LogWarning(a.ctx, "force quit continuing before proxy shutdown completed")
	}
	stopDesktopTray()
	os.Exit(0)
}

// GetStatus returns the current proxy status
func (a *App) GetStatus() ProxyStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	startedAt := ""
	if !a.startedAt.IsZero() {
		startedAt = a.startedAt.Format(time.RFC3339)
	}
	return ProxyStatus{
		Running:   a.running,
		Addr:      a.addr,
		Backend:   string(a.cfg.Backend),
		Models:    len(a.models),
		Model:     a.cfg.Model,
		StartedAt: startedAt,
	}
}

// StartProxy starts the lingma-ipc-proxy HTTP server
func (a *App) StartProxy() error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return fmt.Errorf("proxy already running")
	}

	addr := fmt.Sprintf("%s:%d", a.cfg.Host, a.cfg.Port)
	cfg := a.cfg
	a.mu.Unlock()
	if err := remote.ValidateProxyURL(cfg.RemoteProxyURL); err != nil {
		return err
	}
	if err := cfg.ValidateRuntimeSettings(); err != nil {
		return err
	}

	svc := service.New(cfg)
	if path, err := configSavePath(); err == nil {
		watchCtx, cancel := context.WithCancel(context.Background())
		a.mu.Lock()
		a.configWatchCancel = cancel
		a.mu.Unlock()
		go svc.WatchConfigFile(watchCtx, path, 2*time.Second, func(format string, args ...any) {
			a.emitLog("info", fmt.Sprintf(format, args...))
		})
	}
	server := httpapi.NewServer(addr, svc)
	a.mu.RLock()
	restored := a.persistedMetrics
	a.mu.RUnlock()
	server.RestoreMetrics(restored)
	if err := server.ValidateListener(); err != nil {
		return err
	}
	server.AppLogs = a.debugAppLogs
	server.OnRecord = func(item httpapi.DebugRequestRecord) {
		method, path, statusCode, duration, reqBody, respBody := item.Method, item.Path, item.StatusCode, time.Duration(item.DurationMS)*time.Millisecond, item.Request, item.Response
		inputTokens, outputTokens := item.InputTokens, item.OutputTokens
		model := item.Trace.ActualModel
		if model == "" {
			model = item.Trace.RequestedModel
		}
		record := RequestRecord{
			Trace: item.Trace, Diagnosis: item.Diagnosis,
			ID:           uuid.NewString(),
			CreatedAt:    time.Now().Format(time.RFC3339),
			Time:         time.Now().Format("15:04:05"),
			Method:       method,
			Path:         path,
			Model:        model,
			StatusCode:   statusCode,
			Duration:     duration.Round(time.Millisecond).String(),
			Size:         formatPayloadSize(len(reqBody) + len(respBody)),
			HasReqBody:   strings.TrimSpace(reqBody) != "",
			HasRespBody:  strings.TrimSpace(respBody) != "",
			InputTokens:  inputTokens,
			OutputTokens: outputTokens,
			TotalTokens:  inputTokens + outputTokens,
			ReqBody:      reqBody,
			RespBody:     respBody,
		}
		a.mu.Lock()
		a.requests = append(a.requests, record)
		a.pruneHistoryLocked()
		if len(a.requests) > 2000 {
			a.requests = a.requests[len(a.requests)-2000:]
		}
		a.accumulateTokenStatsLocked(record)
		a.saveAppStateLocked()
		a.mu.Unlock()
		runtime.EventsEmit(a.ctx, "requests:updated")
		runtime.EventsEmit(a.ctx, "usage:updated", a.GetTokenStats())
	}

	// Check if the port is available before claiming we're running
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("port %s is already in use: %w", addr, err)
	}
	ln.Close()

	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			runtime.LogErrorf(a.ctx, "server error: %v", err)
			a.emitLog("error", fmt.Sprintf("Server error: %v", err))
			a.mu.Lock()
			a.running = false
			a.addr = ""
			a.startedAt = time.Time{}
			a.mu.Unlock()
		}
	}()

	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return fmt.Errorf("proxy already running")
	}
	a.server = server
	a.addr = addr
	a.running = true
	a.startedAt = time.Now()
	a.mu.Unlock()

	msg := fmt.Sprintf("Proxy started on http://%s", addr)
	runtime.LogInfof(a.ctx, msg)
	a.emitLog("info", msg)

	// Fetching /v1/models warms up the selected backend and refreshes the model
	// cache. Keep startup probing shorter than manual probing so a slow runtime
	// does not make the desktop launch feel stuck.
	go func() {
		hasCachedModels := a.hasModels()
		models, err := a.fetchModelsWithRetry(addr, startupModelProbeTimeout(cfg, hasCachedModels), startupModelProbeAttempts(hasCachedModels), 750*time.Millisecond)
		if err != nil {
			runtime.LogWarningf(a.ctx, "startup model refresh failed: %v", err)
			if !hasCachedModels {
				a.emitLog("warn", fmt.Sprintf("模型自动探测失败：%v", err))
			}
			return
		}
		runtime.LogInfof(a.ctx, "%s warmup completed", backendLabel(cfg.Backend))
		a.emitLog("info", fmt.Sprintf("%s warmup completed", backendLabel(cfg.Backend)))
		_ = models
	}()

	return nil
}

// StopProxy stops the proxy server
func (a *App) StopProxy() error {
	a.mu.Lock()
	if !a.running || a.server == nil {
		a.mu.Unlock()
		return nil
	}

	server := a.server
	stopWatch := a.configWatchCancel
	a.configWatchCancel = nil
	a.server = nil
	a.running = false
	a.addr = ""
	a.startedAt = time.Time{}
	a.models = nil
	a.mu.Unlock()

	// The config watcher owns the service this server was built on, so stop it
	// together with the proxy instead of leaving it polling a dead service.
	if stopWatch != nil {
		stopWatch()
	}

	runtime.EventsEmit(a.ctx, "status:updated", a.GetStatus())

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		a.emitLog("warn", fmt.Sprintf("Proxy stop forced after graceful shutdown timeout: %v", err))
		return err
	}

	runtime.LogInfo(a.ctx, "proxy stopped")
	a.emitLog("info", "Proxy stopped")
	return nil
}
