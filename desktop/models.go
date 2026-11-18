package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"lingma-ipc-proxy/internal/service"
	"net"
	"net/http"
	"reflect"
	"strings"
	"time"
)

// ModelInfo represents a model returned by /v1/models
type ModelInfo struct {
	Enabled             *bool                         `json:"enabled,omitempty"`
	AdapterCapabilities map[string]service.Capability `json:"adapter_capabilities"`

	ContextWindow    int      `json:"context_window"`
	MaxContextLength int      `json:"max_context_length"`
	ContextOptions   []int    `json:"context_options,omitempty"`
	SupportsVision   *bool    `json:"supports_vision"`
	InputModalities  []string `json:"input_modalities,omitempty"`
	ID               string   `json:"id"`
	Name             string   `json:"name"`
}

// GetModels returns the cached model list
func (a *App) GetModels() []ModelInfo {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.models
}

func (a *App) hasModels() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.models) > 0
}

// RefreshModels probes the running proxy for the latest model list.
func (a *App) RefreshModels() ([]ModelInfo, error) {
	a.mu.RLock()
	running := a.running
	addr := a.addr
	cfg := a.cfg
	a.mu.RUnlock()

	if !running || addr == "" {
		return nil, fmt.Errorf("proxy is not running")
	}

	models, err := a.fetchModels(addr, effectiveWarmupTimeout(cfg))
	if err != nil {
		return nil, err
	}
	return models, nil
}

func (a *App) fetchModelsWithRetry(addr string, timeout time.Duration, attempts int, delay time.Duration) ([]ModelInfo, error) {
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		models, err := a.fetchModels(addr, timeout)
		if err == nil {
			return models, nil
		}
		lastErr = err
		if attempt < attempts-1 && delay > 0 {
			time.Sleep(delay * time.Duration(attempt+1))
		}
	}
	return nil, lastErr
}

func startupModelProbeAttempts(hasCachedModels bool) int {
	if hasCachedModels {
		return 1
	}
	return 2
}

func startupModelProbeTimeout(cfg service.Config, hasCachedModels bool) time.Duration {
	timeout := effectiveWarmupTimeout(cfg)
	if hasCachedModels {
		if timeout > 5*time.Second {
			return 5 * time.Second
		}
		return timeout
	}
	if timeout > 12*time.Second {
		return 12 * time.Second
	}
	return timeout
}

func (a *App) SelectModel(modelID string) (ProxyStatus, error) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return a.GetStatus(), fmt.Errorf("model id is required")
	}

	a.mu.Lock()
	found := len(a.models) == 0
	for _, model := range a.models {
		if model.ID == modelID {
			found = true
			break
		}
	}
	if !found {
		a.mu.Unlock()
		return a.GetStatus(), fmt.Errorf("model %q is not in the detected model list", modelID)
	}
	a.cfg.Model = modelID
	cfg := a.cfg
	server := a.server
	a.mu.Unlock()

	if server != nil {
		server.SetDefaultModel(modelID)
	}
	if err := a.saveConfig(cfg); err != nil {
		a.emitLog("warn", fmt.Sprintf("Model switched but config save failed: %v", err))
	}
	a.emitLog("info", fmt.Sprintf("已切换默认模型：%s", modelID))
	return a.GetStatus(), nil
}

func (a *App) fetchModels(addr string, timeout time.Duration) ([]ModelInfo, error) {
	host, port, splitErr := net.SplitHostPort(addr)
	if splitErr == nil && (host == "" || host == "0.0.0.0" || host == "::") {
		addr = net.JoinHostPort("127.0.0.1", port)
	}
	url := fmt.Sprintf("http://%s/v1/models", addr)
	if timeout <= 0 {
		timeout = proxyWarmupTimeout
	}
	reqCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	a.mu.RLock()
	key := a.cfg.APIKey
	a.mu.RUnlock()
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		runtime.LogWarningf(a.ctx, "fetch models failed: %v", err)
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("模型探测超时（%ds）", int(timeout.Seconds()))
		}
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("模型目录返回 HTTP %d", resp.StatusCode)
	}
	var result struct {
		Data []ModelInfo `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		runtime.LogWarningf(a.ctx, "decode models failed: %v", err)
		return nil, err
	}

	models := result.Data

	a.mu.Lock()
	changed := !sameModelList(a.models, models)
	a.models = models
	if changed {
		a.saveAppStateLocked()
	}
	a.mu.Unlock()

	if changed {
		runtime.EventsEmit(a.ctx, "models:updated", models)
	}
	if changed && len(models) > 0 {
		a.emitLog("info", fmt.Sprintf("Loaded %d models", len(models)))
	}
	return models, nil
}

func sameModelList(left, right []ModelInfo) bool {
	return reflect.DeepEqual(left, right)
}
