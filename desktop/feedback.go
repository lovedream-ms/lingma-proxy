package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"lingma-ipc-proxy/internal/service"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type FeedbackExportOptions struct {
	Raw                  bool   `json:"raw"`
	RangePreset          string `json:"rangePreset"`
	StartAt              string `json:"startAt,omitempty"`
	EndAt                string `json:"endAt,omitempty"`
	IncludeAppLogs       bool   `json:"includeAppLogs"`
	IncludeRequests      bool   `json:"includeRequests"`
	IncludeConfigSummary bool   `json:"includeConfigSummary"`
	IncludeEnvironment   bool   `json:"includeEnvironment"`
	IncludeDetectionInfo bool   `json:"includeDetectionInfo"`
	IssueDescription     string `json:"issueDescription,omitempty"`
	SavePath             string `json:"savePath,omitempty"`
}

type FeedbackExportResult struct {
	ZipPath      string `json:"zipPath"`
	ZipFilename  string `json:"zipFilename"`
	SaveDir      string `json:"saveDir"`
	ShareText    string `json:"shareText"`
	ExportedAt   string `json:"exportedAt"`
	AppLogCount  int    `json:"appLogCount"`
	RequestCount int    `json:"requestCount"`
}

type feedbackZipEntry struct {
	name string
	body []byte
}

func (a *App) ChooseFeedbackExportPath() (string, error) {
	defaultPath, err := defaultFeedbackExportPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(defaultPath), 0755); err != nil {
		return "", err
	}
	return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:                "保存反馈日志包",
		DefaultDirectory:     filepath.Dir(defaultPath),
		DefaultFilename:      filepath.Base(defaultPath),
		CanCreateDirectories: true,
		Filters: []runtime.FileFilter{
			{
				DisplayName: "Zip 压缩包 (*.zip)",
				Pattern:     "*.zip",
			},
		},
	})
}

func (a *App) ExportFeedbackBundle(options FeedbackExportOptions) (FeedbackExportResult, error) {
	result := FeedbackExportResult{}

	savePath := strings.TrimSpace(options.SavePath)
	if savePath == "" {
		var err error
		savePath, err = a.ChooseFeedbackExportPath()
		if err != nil {
			return result, err
		}
	}
	if savePath == "" {
		return result, nil
	}
	if !strings.HasSuffix(strings.ToLower(savePath), ".zip") {
		savePath += ".zip"
	}

	startAt, endAt, err := resolveFeedbackRange(options)
	if err != nil {
		return result, err
	}

	a.mu.RLock()
	logs := cloneLogs(a.logs)
	requests := cloneRequests(a.requests)
	stats := a.stats
	cfg := a.cfg
	status := ProxyStatus{
		Running:   a.running,
		Addr:      a.addr,
		Backend:   string(a.cfg.Backend),
		Models:    len(a.models),
		Model:     a.cfg.Model,
		StartedAt: a.startedAt.Format(time.RFC3339),
	}
	a.mu.RUnlock()

	filteredLogs := filterLogsByRange(logs, startAt, endAt)
	filteredRequests := filterRequestsByRange(requests, startAt, endAt)
	sanitizedLogs, sanitizedRequests := filteredLogs, filteredRequests
	if !options.Raw {
		sanitizedLogs = sanitizeLogs(filteredLogs)
		sanitizedRequests = sanitizeRequests(filteredRequests)
	}
	manifest := buildFeedbackManifest(options, startAt, endAt, sanitizedLogs, sanitizedRequests)

	entries := make([]feedbackZipEntry, 0, 7)
	entries = append(entries, feedbackZipEntry{name: "manifest.json", body: mustJSON(manifest)})
	if options.IncludeAppLogs {
		entries = append(entries, feedbackZipEntry{name: "app-logs.json", body: mustJSON(sanitizedLogs)})
	}
	if options.IncludeRequests {
		entries = append(entries, feedbackZipEntry{name: "request-logs.json", body: mustJSON(sanitizedRequests)})
	}
	if options.IncludeConfigSummary {
		entries = append(entries, feedbackZipEntry{name: "config-summary.json", body: mustJSON(buildConfigSummary(cfg, stats, status))})
	}
	if options.IncludeEnvironment {
		entries = append(entries, feedbackZipEntry{name: "environment.json", body: mustJSON(buildEnvironmentSummary(cfg))})
	}
	if options.IncludeDetectionInfo {
		entries = append(entries, feedbackZipEntry{name: "detection-info.json", body: mustJSON(a.GetDetectionInfo())})
	}
	note := strings.TrimSpace(options.IssueDescription)
	if note != "" {
		entries = append(entries, feedbackZipEntry{name: "user-note.txt", body: []byte(note + "\n")})
	}

	if err := os.MkdirAll(filepath.Dir(savePath), 0755); err != nil {
		return result, err
	}
	if err := writeFeedbackZip(savePath, entries); err != nil {
		return result, err
	}

	exportedAt := time.Now()
	shareText := buildFeedbackShareText(options, cfg, status, startAt, endAt, filepath.Base(savePath))
	result = FeedbackExportResult{
		ZipPath:      savePath,
		ZipFilename:  filepath.Base(savePath),
		SaveDir:      filepath.Dir(savePath),
		ShareText:    shareText,
		ExportedAt:   exportedAt.Format("2006/01/02 15:04:05"),
		AppLogCount:  len(sanitizedLogs),
		RequestCount: len(sanitizedRequests),
	}
	a.emitLog("info", fmt.Sprintf("反馈日志包已导出：%s", savePath))
	return result, nil
}

func defaultFeedbackExportPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	now := time.Now().Format("2006-01-02-15-04-05")
	return filepath.Join(home, "Desktop", feedbackDesktopFolderName, fmt.Sprintf("LingmaProxy-feedback-%s.zip", now)), nil
}

func resolveFeedbackRange(options FeedbackExportOptions) (time.Time, time.Time, error) {
	now := time.Now()
	endAt := now
	preset := strings.TrimSpace(options.RangePreset)
	if preset == "" {
		preset = feedbackDefaultRangePreset
	}
	switch preset {
	case "30m":
		return now.Add(-30 * time.Minute), endAt, nil
	case "2h":
		return now.Add(-2 * time.Hour), endAt, nil
	case "24h":
		return now.Add(-24 * time.Hour), endAt, nil
	case "7d":
		return now.Add(-7 * 24 * time.Hour), endAt, nil
	case "all":
		return time.Time{}, endAt, nil
	case "custom":
		startAt, err := parseFeedbackTime(options.StartAt)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid start time: %w", err)
		}
		customEndAt, err := parseFeedbackTime(options.EndAt)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid end time: %w", err)
		}
		if customEndAt.Before(startAt) {
			return time.Time{}, time.Time{}, errors.New("end time must be after start time")
		}
		return startAt, customEndAt, nil
	default:
		return now.Add(-30 * time.Minute), endAt, nil
	}
}

func parseFeedbackTime(value string) (time.Time, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return time.Time{}, errors.New("time is required")
	}
	layouts := []string{
		time.RFC3339,
		"2006-01-02T15:04",
		"2006-01-02 15:04",
	}
	for _, layout := range layouts {
		if ts, err := time.ParseInLocation(layout, trimmed, time.Local); err == nil {
			return ts, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported time format: %s", trimmed)
}

func filterLogsByRange(logs []AppLog, startAt, endAt time.Time) []AppLog {
	if startAt.IsZero() {
		return logs
	}
	filtered := make([]AppLog, 0, len(logs))
	for _, entry := range logs {
		ts, ok := parseRecordTimestamp(entry.CreatedAt)
		if !ok {
			continue
		}
		if !ts.Before(startAt) && !ts.After(endAt) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func filterRequestsByRange(requests []RequestRecord, startAt, endAt time.Time) []RequestRecord {
	if startAt.IsZero() {
		return requests
	}
	filtered := make([]RequestRecord, 0, len(requests))
	for _, entry := range requests {
		ts, ok := parseRecordTimestamp(entry.CreatedAt)
		if !ok {
			continue
		}
		if !ts.Before(startAt) && !ts.After(endAt) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func buildFeedbackManifest(options FeedbackExportOptions, startAt, endAt time.Time, logs []AppLog, requests []RequestRecord) map[string]any {
	rangeLabel := strings.TrimSpace(options.RangePreset)
	if rangeLabel == "" {
		rangeLabel = feedbackDefaultRangePreset
	}
	manifest := map[string]any{
		"appVersion":       desktopAppVersion,
		"exportedAt":       time.Now().Format(time.RFC3339),
		"rangePreset":      rangeLabel,
		"appLogCount":      len(logs),
		"requestCount":     len(requests),
		"redacted":         !options.Raw,
		"requestBodyLimit": feedbackPayloadCharLimit,
	}
	if options.Raw {
		manifest["requestBodyLimit"] = 0
	}
	if !startAt.IsZero() {
		manifest["startAt"] = startAt.Format(time.RFC3339)
		manifest["endAt"] = endAt.Format(time.RFC3339)
	}
	return manifest
}

func buildConfigSummary(cfg service.Config, stats TokenStats, status ProxyStatus) map[string]any {
	summary := map[string]any{
		"listenUrl":             fmt.Sprintf("http://%s:%d", cfg.Host, cfg.Port),
		"backend":               string(cfg.Backend),
		"transport":             string(cfg.Transport),
		"remoteBaseURL":         strings.TrimSpace(cfg.RemoteBaseURL),
		"remoteProxyURL":        strings.TrimSpace(cfg.RemoteProxyURL),
		"remoteVersion":         strings.TrimSpace(cfg.RemoteVersion),
		"cwd":                   cfg.Cwd,
		"currentFilePath":       cfg.CurrentFilePath,
		"mode":                  cfg.Mode,
		"model":                 cfg.Model,
		"shellType":             cfg.ShellType,
		"sessionMode":           string(cfg.SessionMode),
		"timeoutSeconds":        int(cfg.Timeout.Seconds()),
		"warmupTimeoutSeconds":  int(effectiveWarmupTimeout(cfg).Seconds()),
		"remoteFallbackEnabled": cfg.RemoteFallbackEnabled,
		"remoteFallbackModels":  cleanConfigStrings(cfg.RemoteFallbackModels),
		"autoStartOnBoot":       cfg.AutoStartOnBoot,
		"statusRunning":         status.Running,
		"statusStartedAt":       status.StartedAt,
		"tokenTotalRequests":    stats.TotalRequests,
		"tokenSuccessRequests":  stats.SuccessRequests,
		"tokenInputTokens":      stats.InputTokens,
		"tokenOutputTokens":     stats.OutputTokens,
		"tokenTotalTokens":      stats.TotalTokens,
		"tokenLastModel":        stats.LastModel,
		"tokenLastUpdated":      stats.LastUpdated,
	}
	if strings.TrimSpace(cfg.WebSocketURL) != "" {
		summary["websocketUrl"] = cfg.WebSocketURL
	}
	if strings.TrimSpace(cfg.Pipe) != "" {
		summary["pipe"] = cfg.Pipe
	}
	if strings.TrimSpace(cfg.RemoteAuthFile) != "" {
		summary["remoteAuthFile"] = cfg.RemoteAuthFile
	}
	return summary
}

func buildEnvironmentSummary(cfg service.Config) map[string]any {
	hostname, _ := os.Hostname()
	return map[string]any{
		"appName":         "Lingma Proxy",
		"appVersion":      desktopAppVersion,
		"os":              goruntime.GOOS,
		"arch":            goruntime.GOARCH,
		"backend":         string(cfg.Backend),
		"model":           cfg.Model,
		"timezone":        time.Now().Location().String(),
		"exportLocalTime": time.Now().Format(time.RFC3339),
		"hostnameMasked":  maskIdentifier(hostname),
	}
}

func buildFeedbackShareText(options FeedbackExportOptions, cfg service.Config, status ProxyStatus, startAt, endAt time.Time, filename string) string {
	lines := []string{
		"反馈说明：",
		strings.TrimSpace(options.IssueDescription),
		"",
		"应用版本：",
		fmt.Sprintf("Lingma Proxy %s", desktopAppVersion),
		"",
		"系统环境：",
		fmt.Sprintf("%s / %s", titleOS(goruntime.GOOS), goruntime.GOARCH),
		fmt.Sprintf("backend: %s", status.Backend),
		fmt.Sprintf("model: %s", cfg.Model),
		"",
		"日志范围：",
		feedbackRangeLabel(options.RangePreset, startAt, endAt),
		"",
		"反馈包文件：",
		filename,
		"",
		"说明：",
		fmt.Sprintf("导出方式：%s；不包含登录凭据文件。", map[bool]string{true: "原始日志（完整正文）", false: "脱敏日志"}[options.Raw]),
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func feedbackRangeLabel(preset string, startAt, endAt time.Time) string {
	switch strings.TrimSpace(preset) {
	case "30m":
		return "最近 30 分钟"
	case "2h":
		return "最近 2 小时"
	case "24h":
		return "最近 24 小时"
	case "7d":
		return "最近 7 天"
	case "all":
		return "全部"
	case "custom":
		return fmt.Sprintf("%s - %s", startAt.Format("2006/01/02 15:04"), endAt.Format("2006/01/02 15:04"))
	default:
		return "最近 30 分钟"
	}
}

func titleOS(osName string) string {
	switch osName {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	default:
		return osName
	}
}

func writeFeedbackZip(path string, entries []feedbackZipEntry) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()

	writer := zip.NewWriter(file)
	for _, entry := range entries {
		w, err := writer.Create(entry.name)
		if err != nil {
			_ = writer.Close()
			return err
		}
		if _, err := w.Write(entry.body); err != nil {
			_ = writer.Close()
			return err
		}
	}
	return writer.Close()
}

func mustJSON(value any) []byte {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return []byte("{}")
	}
	return data
}
