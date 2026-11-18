package main

import (
	"fmt"
	"github.com/google/uuid"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"lingma-ipc-proxy/internal/httpapi"
	"strings"
	"time"
)

type AppLog struct {
	ID        string `json:"id,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	Time      string `json:"time"`
	Source    string `json:"source,omitempty"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

func (a *App) emitLog(level string, message string) {
	a.emitLogWithSource("app", level, message)
}

func (a *App) emitLogWithSource(source string, level string, message string) {
	source = strings.TrimSpace(source)
	if source == "" {
		source = "app"
	}
	now := time.Now()
	entry := AppLog{
		ID:        uuid.NewString(),
		CreatedAt: now.Format(time.RFC3339Nano),
		Time:      now.Format("15:04:05"),
		Source:    source,
		Level:     level,
		Message:   message,
	}
	a.mu.Lock()
	a.logs = append(a.logs, entry)
	if len(a.logs) > 2000 {
		a.logs = a.logs[len(a.logs)-2000:]
	}
	a.saveAppStateLocked()
	a.mu.Unlock()
	runtime.EventsEmit(a.ctx, "log", entry)
}

// GetLogSummaries returns recent logs with truncated messages for lightweight list rendering.
func (a *App) GetLogSummaries() []AppLog {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneHistoryLocked()
	out := make([]AppLog, len(a.logs))
	for i, entry := range a.logs {
		cloned := entry
		cloned.Message = trimListMessage(entry.Message)
		out[i] = cloned
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (a *App) GetLogDetail(idOrCreatedAt string) (AppLog, error) {
	target := strings.TrimSpace(idOrCreatedAt)
	if target == "" {
		return AppLog{}, fmt.Errorf("log id or createdAt is required")
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for i := len(a.logs) - 1; i >= 0; i-- {
		if a.logs[i].ID == target || a.logs[i].CreatedAt == target {
			return a.logs[i], nil
		}
	}
	return AppLog{}, fmt.Errorf("log not found")
}

func (a *App) debugAppLogs(limit int, source string) []httpapi.DebugAppLogRecord {
	if limit < 1 {
		limit = 1
	}
	if limit > 5000 {
		limit = 5000
	}
	source = strings.TrimSpace(strings.ToLower(source))
	a.mu.Lock()
	a.flushAppStateLocked()
	logs := make([]AppLog, len(a.logs))
	copy(logs, a.logs)
	a.mu.Unlock()

	capHint := len(logs)
	if capHint > limit {
		capHint = limit
	}
	out := make([]httpapi.DebugAppLogRecord, 0, capHint)
	for i := len(logs) - 1; i >= 0 && len(out) < limit; i-- {
		entry := logs[i]
		if source != "" && strings.ToLower(strings.TrimSpace(entry.Source)) != source {
			continue
		}
		out = append(out, httpapi.DebugAppLogRecord{
			CreatedAt: entry.CreatedAt,
			Time:      entry.Time,
			Source:    entry.Source,
			Level:     entry.Level,
			Message:   redactPlainText(entry.Message),
		})
	}
	return out
}

func (a *App) ClearLogs() {
	a.mu.Lock()
	a.logs = nil
	a.saveAppStateLocked()
	a.mu.Unlock()
	runtime.EventsEmit(a.ctx, "logs:updated", a.GetLogSummaries())
}

func trimListMessage(text string) string {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) <= listSummaryMessageLimit {
		return trimmed
	}
	return trimmed[:listSummaryMessageLimit] + "..."
}

func summarizeLogEntry(entry AppLog) AppLog {
	cloned := entry
	cloned.Message = trimListMessage(entry.Message)
	return cloned
}

func cloneLogs(src []AppLog) []AppLog {
	out := make([]AppLog, len(src))
	copy(out, src)
	return out
}
