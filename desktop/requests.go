package main

import (
	"encoding/json"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"lingma-ipc-proxy/internal/httpapi"
	"lingma-ipc-proxy/internal/observe"
	"lingma-ipc-proxy/internal/service"
	"strings"
)

// App struct
// RequestRecord stores a single HTTP request summary
type RequestRecord struct {
	Trace     observe.Snapshot   `json:"trace"`
	Diagnosis service.Diagnostic `json:"diagnosis"`

	ID           string `json:"id,omitempty"`
	CreatedAt    string `json:"createdAt,omitempty"`
	Time         string `json:"time"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	Model        string `json:"model,omitempty"`
	StatusCode   int    `json:"statusCode"`
	Duration     string `json:"duration"`
	Size         string `json:"size,omitempty"`
	HasReqBody   bool   `json:"hasReqBody,omitempty"`
	HasRespBody  bool   `json:"hasRespBody,omitempty"`
	InputTokens  int    `json:"inputTokens,omitempty"`
	OutputTokens int    `json:"outputTokens,omitempty"`
	TotalTokens  int    `json:"totalTokens,omitempty"`
	ReqBody      string `json:"reqBody,omitempty"`
	RespBody     string `json:"respBody,omitempty"`
}

// GetRequestSummaries returns recent request records without large request/response bodies.
func (a *App) GetRequestSummaries() []RequestRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneHistoryLocked()
	out := make([]RequestRecord, len(a.requests))
	for i, record := range a.requests {
		cloned := record
		cloned.ReqBody = ""
		cloned.RespBody = ""
		cloned.Trace = httpapi.SanitizeTrace(cloned.Trace, "metadata", false, 2048)
		out[i] = cloned
	}
	// reverse so newest first
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (a *App) GetRequestDetail(idOrCreatedAt string) (RequestRecord, error) {
	target := strings.TrimSpace(idOrCreatedAt)
	if target == "" {
		return RequestRecord{}, fmt.Errorf("request id is required")
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for i := len(a.requests) - 1; i >= 0; i-- {
		if a.requests[i].ID == target || a.requests[i].CreatedAt == target {
			return a.requests[i], nil
		}
	}
	return RequestRecord{}, fmt.Errorf("request not found")
}

// ClearRequests clears the request history
func (a *App) ClearRequests() {
	a.mu.Lock()
	a.requests = nil
	a.saveAppStateLocked()
	a.mu.Unlock()
	runtime.EventsEmit(a.ctx, "requests:updated")
	a.emitLog("info", "Request history cleared")
}

func extractRequestModel(reqBody string) string {
	if strings.TrimSpace(reqBody) == "" {
		return ""
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(reqBody), &payload); err != nil {
		return ""
	}
	if model, ok := payload["model"].(string); ok {
		return strings.TrimSpace(model)
	}
	return ""
}

func formatPayloadSize(bytes int) string {
	if bytes <= 0 {
		return "-"
	}
	const kb = 1024
	const mb = 1024 * kb
	if bytes >= mb {
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(mb))
	}
	if bytes >= kb {
		return fmt.Sprintf("%.1f KB", float64(bytes)/float64(kb))
	}
	return fmt.Sprintf("%d B", bytes)
}

func cloneRequests(src []RequestRecord) []RequestRecord {
	out := make([]RequestRecord, len(src))
	copy(out, src)
	return out
}
