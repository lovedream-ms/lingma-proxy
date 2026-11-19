package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"os"
	"path/filepath"
	goruntime "runtime"

	"lingma-ipc-proxy/internal/metrics"
	"strings"
	"time"
)

type appStateFile struct {
	Requests []RequestRecord `json:"requests"`
	Logs     []AppLog        `json:"logs"`
	Stats    TokenStats      `json:"stats"`
	Models   []ModelInfo     `json:"models,omitempty"`
	// Metrics carries the /metrics counters and the hourly ring so the
	// dashboard card keeps its totals across restarts.
	Metrics metrics.State `json:"metrics,omitempty"`
}

func (a *App) loadAppState() error {
	path, err := appStatePath()
	if err != nil {
		return err
	}
	info, statErr := os.Stat(path)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var state appStateFile
	if err := json.Unmarshal(data, &state); err != nil {
		return err
	}
	migrated := false
	if statErr == nil {
		if backfillRequestCreatedAt(state.Requests, info.ModTime()) {
			migrated = true
		}
		if backfillRequestIDs(state.Requests) {
			migrated = true
		}
		if backfillLogCreatedAt(state.Logs, info.ModTime()) {
			migrated = true
		}
		if backfillLogIDs(state.Logs) {
			migrated = true
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = state.Requests
	a.logs = state.Logs
	a.stats = state.Stats
	a.models = state.Models
	a.persistedMetrics = state.Metrics
	if a.stats.ByModel == nil {
		a.stats.ByModel = map[string]int{}
	}
	a.reconcileTokenStatsLocked()
	a.pruneHistoryLocked()
	if migrated {
		a.flushAppStateLocked()
	}
	return nil
}

func (a *App) saveAppStateLocked() {
	a.stateFlushAt = time.Now().Add(appStateFlushInterval)
	if a.stateFlushTimer != nil {
		a.stateFlushTimer.Reset(appStateFlushInterval)
		return
	}
	a.stateFlushTimer = time.AfterFunc(appStateFlushInterval, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if time.Now().Before(a.stateFlushAt) {
			return
		}
		a.flushAppStateLocked()
	})
}

func (a *App) flushAppStateLocked() {
	if a.stateFlushTimer != nil {
		a.stateFlushTimer.Stop()
		a.stateFlushTimer = nil
	}
	a.stateFlushAt = time.Time{}
	path, err := appStatePath()
	if err != nil {
		runtime.LogWarningf(a.ctx, "resolve app state path failed: %v", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		runtime.LogWarningf(a.ctx, "create app state dir failed: %v", err)
		return
	}
	a.pruneHistoryLocked()
	state := appStateFile{
		Requests: trimPersistedRequests(a.requests),
		Logs:     trimPersistedLogs(a.logs),
		Stats:    a.stats,
		Models:   a.models,
	}
	if server := a.server; server != nil {
		state.Metrics = server.ExportMetrics()
	} else {
		state.Metrics = a.persistedMetrics
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		runtime.LogWarningf(a.ctx, "marshal app state failed: %v", err)
		return
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		runtime.LogWarningf(a.ctx, "write app state failed: %v", err)
	}
}

func trimPersistedRequests(records []RequestRecord) []RequestRecord {
	if len(records) == 0 {
		return nil
	}
	start := 0
	if len(records) > appStatePersistRequestMax {
		start = len(records) - appStatePersistRequestMax
	}
	out := make([]RequestRecord, 0, len(records)-start)
	for _, record := range records[start:] {
		out = append(out, record)
	}
	return out
}

func trimPersistedLogs(records []AppLog) []AppLog {
	if len(records) == 0 {
		return nil
	}
	start := 0
	if len(records) > appStatePersistLogMax {
		start = len(records) - appStatePersistLogMax
	}
	out := make([]AppLog, len(records)-start)
	copy(out, records[start:])
	return out
}

func trimStatePayload(text string) string {
	if len(text) <= appStatePersistBodyLimit {
		return text
	}
	return text[:appStatePersistBodyLimit] + "\n... [truncated for desktop state cache]"
}

// Explicit config profiles keep their single-instance lock and UI cache separate.
func desktopInstanceID() string {
	path := strings.TrimSpace(os.Getenv("LINGMA_PROXY_CONFIG"))
	if path == "" {
		return "lingma-proxy-desktop"
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	if goruntime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return fmt.Sprintf("lingma-proxy-desktop-%x", sha256.Sum256([]byte(filepath.Clean(path))))
}

func appStatePath() (string, error) {
	if path := strings.TrimSpace(os.Getenv("LINGMA_PROXY_CONFIG")); path != "" {
		absolute, err := filepath.Abs(path)
		return absolute + ".state.json", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "lingma-ipc-proxy", "app-state.json"), nil
}

func parseRecordTimestamp(value string) (time.Time, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return time.Time{}, false
	}
	ts, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

func backfillRequestCreatedAt(records []RequestRecord, anchor time.Time) bool {
	return backfillCreatedAt(anchor, len(records), func(i int) string {
		return records[i].CreatedAt
	}, func(i int) string {
		return records[i].Time
	}, func(i int, value string) {
		records[i].CreatedAt = value
	})
}

func backfillRequestIDs(records []RequestRecord) bool {
	if len(records) == 0 {
		return false
	}
	mutated := false
	for i := range records {
		if strings.TrimSpace(records[i].ID) != "" {
			continue
		}
		records[i].ID = uuid.NewString()
		mutated = true
	}
	return mutated
}

func backfillLogCreatedAt(records []AppLog, anchor time.Time) bool {
	return backfillCreatedAt(anchor, len(records), func(i int) string {
		return records[i].CreatedAt
	}, func(i int) string {
		return records[i].Time
	}, func(i int, value string) {
		records[i].CreatedAt = value
	})
}

func backfillLogIDs(records []AppLog) bool {
	if len(records) == 0 {
		return false
	}
	mutated := false
	for i := range records {
		if strings.TrimSpace(records[i].ID) != "" {
			continue
		}
		records[i].ID = uuid.NewString()
		mutated = true
	}
	return mutated
}

func backfillCreatedAt(anchor time.Time, length int, getCreatedAt func(int) string, getTime func(int) string, setCreatedAt func(int, string)) bool {
	if length == 0 {
		return false
	}
	currentDay := time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, time.Local)
	var newerTOD time.Duration
	haveNewerTOD := false
	mutated := false

	for i := length - 1; i >= 0; i-- {
		if ts, ok := parseRecordTimestamp(getCreatedAt(i)); ok {
			currentDay = time.Date(ts.Year(), ts.Month(), ts.Day(), 0, 0, 0, 0, time.Local)
			newerTOD = time.Duration(ts.Hour())*time.Hour + time.Duration(ts.Minute())*time.Minute + time.Duration(ts.Second())*time.Second
			haveNewerTOD = true
			continue
		}
		tod, ok := parseClockTime(getTime(i))
		if !ok {
			continue
		}
		if haveNewerTOD && tod > newerTOD {
			currentDay = currentDay.AddDate(0, 0, -1)
		}
		createdAt := currentDay.Add(tod).Format(time.RFC3339)
		setCreatedAt(i, createdAt)
		mutated = true
		newerTOD = tod
		haveNewerTOD = true
	}

	return mutated
}

func parseClockTime(value string) (time.Duration, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, false
	}
	parsed, err := time.ParseInLocation("15:04:05", trimmed, time.Local)
	if err != nil {
		return 0, false
	}
	return time.Duration(parsed.Hour())*time.Hour + time.Duration(parsed.Minute())*time.Minute + time.Duration(parsed.Second())*time.Second, true
}
