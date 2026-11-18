package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"lingma-ipc-proxy/internal/observe"
	"lingma-ipc-proxy/internal/service"
)

type recordingResponseWriter struct {
	http.ResponseWriter
	statusCode int
	limit      int
	unlimited  bool
	usage      observe.UsageCapture
	body       []byte
	wrote      bool
}

func (rw *recordingResponseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.wrote = true
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *recordingResponseWriter) Write(b []byte) (int, error) {
	if !rw.wrote {
		rw.WriteHeader(http.StatusOK)
	}
	rw.usage.Write(b)
	limit := rw.limit
	if limit <= 0 {
		limit = 65536
	}
	if rw.unlimited {
		rw.body = append(rw.body, b...)
	} else {
		remaining := max(0, limit-len(rw.body))
		rw.body = append(rw.body, b[:min(len(b), remaining)]...)
	}
	return rw.ResponseWriter.Write(b)
}

func (rw *recordingResponseWriter) Flush() {
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (s *Server) withRecorder(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isDebugInspectionPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()
		ctx, trace := observe.New(r.Context(), uuid.NewString(), r.URL.Path)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", trace.Snapshot().ID)
		s.activeMu.Lock()
		s.active[trace.Snapshot().ID] = trace
		s.activeMu.Unlock()
		defer func() { s.activeMu.Lock(); delete(s.active, trace.Snapshot().ID); s.activeMu.Unlock() }()

		// Read request body for recording, then restore for downstream handler
		var reqBody string
		if r.Body != nil && r.Body != http.NoBody {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(s.svc.RuntimeConfig().MaxRequestBytes)))
			if err != nil {
				writeOpenAIError(w, 413, "request_too_large", "请求体超过限制或读取失败")
				return
			}
			var model struct{ Model string }
			_ = json.Unmarshal(body, &model)
			observe.Requested(r.Context(), model.Model)
			r.Body = io.NopCloser(bytes.NewReader(body))
			cfg := s.svc.RuntimeConfig()
			reqBody = RecordLogBody(string(body), cfg.LogMode, cfg.LogBodyMaxBytes)
		}

		rw := &recordingResponseWriter{ResponseWriter: w, statusCode: 200, limit: s.svc.RuntimeConfig().LogBodyMaxBytes, unlimited: s.svc.RuntimeConfig().LogMode == "raw"}
		observe.ConfigureCapture(r.Context(), func(body string) string {
			cfg := s.svc.RuntimeConfig()
			if cfg.LogMode == "metadata" {
				return ""
			}
			return RecordLogBody(body, cfg.LogMode, cfg.LogBodyMaxBytes)
		})
		next.ServeHTTP(rw, r)
		duration := time.Since(start)

		cfg := s.svc.RuntimeConfig()
		respBody := RecordLogBody(string(rw.body), cfg.LogMode, cfg.LogBodyMaxBytes)

		observe.Emit(r.Context(), "completed", "", 0)
		diagnosis := service.Diagnostic{Code: "ok", Status: "ok", Message: "请求完成"}
		if rw.statusCode >= 400 {
			diagnosis = service.DiagnoseError(fmt.Errorf("request failed"))
			diagnosis.Message = "请求失败，请查看响应详情"
		}
		if failure := trace.Snapshot(); failure.ErrorCode != "" {
			diagnosis = service.Diagnostic{Code: failure.ErrorCode, Status: "error", Message: failure.ErrorMessage, Action: failure.Action}
		}
		if cfg.LogMode == "metadata" || cfg.LogMode == "errors" && diagnosis.Status != "error" {
			reqBody = ""
			respBody = ""
		}
		if usage := trace.Snapshot(); usage.UsageKnown {
			rw.usage.Input = usage.InputTokens
			rw.usage.Output = usage.OutputTokens
		}
		record := DebugRequestRecord{InputTokens: rw.usage.Input, OutputTokens: rw.usage.Output, Time: time.Now().Format(time.RFC3339), Method: r.Method, Path: r.URL.Path, StatusCode: rw.statusCode, DurationMS: duration.Milliseconds(), Request: reqBody, Response: respBody, Trace: SanitizeTrace(trace.Snapshot(), cfg.LogMode, diagnosis.Status == "error", cfg.LogBodyMaxBytes), Diagnosis: diagnosis}
		s.recMu.Lock()
		s.records = append(s.records, record)
		s.pruneRecordsLocked()
		s.recMu.Unlock()
		s.observeMetrics(record, duration)
		if s.OnRecord != nil {
			s.OnRecord(record)
		}
		s.recMu.Lock()
		s.logs = append(s.logs, debugLogRecord{Time: record.Time, Level: debugLogLevel(record.StatusCode), Message: fmt.Sprintf("%s %s -> %d (%dms)", record.Method, record.Path, record.StatusCode, record.DurationMS)})
		if len(s.logs) > 200 {
			s.logs = s.logs[len(s.logs)-200:]
		}
		s.recMu.Unlock()
		if s.OnRequest != nil {
			go s.OnRequest(r.Method, r.URL.Path, rw.statusCode, duration, reqBody, respBody)
		}
	})
}

func isDebugInspectionPath(path string) bool {
	switch path {
	case "/debug/activity", "/debug/diagnostics", "/debug/requests", "/debug/logs", "/api/requests", "/api/logs", "/debug/access-logs", "/api/access-logs", "/debug/app-logs", "/api/app-logs", "/metrics":
		return true
	default:
		return false
	}
}

func (s *Server) recordRequest(method, path string, statusCode int, duration time.Duration, reqBody, respBody string) {
	s.recMu.Lock()
	defer s.recMu.Unlock()

	s.records = append(s.records, debugRequestRecord{
		Time:       time.Now().Format(time.RFC3339),
		Method:     method,
		Path:       path,
		StatusCode: statusCode,
		DurationMS: duration.Milliseconds(),
		Request:    reqBody,
		Response:   respBody,
	})
	if len(s.records) > 200 {
		s.records = s.records[len(s.records)-200:]
	}
	s.logs = append(s.logs, debugLogRecord{
		Time:    time.Now().Format(time.RFC3339),
		Level:   debugLogLevel(statusCode),
		Message: fmt.Sprintf("%s %s -> %d (%dms)", method, path, statusCode, duration.Milliseconds()),
	})
	if len(s.logs) > 200 {
		s.logs = s.logs[len(s.logs)-200:]
	}
}

func (s *Server) debugRecords(limit int) []debugRequestRecord {
	s.recMu.Lock()
	defer s.recMu.Unlock()
	s.pruneRecordsLocked()

	if limit > len(s.records) {
		limit = len(s.records)
	}
	out := make([]debugRequestRecord, 0, limit)
	for i := len(s.records) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.records[i])
	}
	return out
}

func (s *Server) debugLogs(limit int) []debugLogRecord {
	s.recMu.RLock()
	defer s.recMu.RUnlock()

	if limit > len(s.logs) {
		limit = len(s.logs)
	}
	out := make([]debugLogRecord, 0, limit)
	for i := len(s.logs) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.logs[i])
	}
	return out
}

func debugLogLevel(statusCode int) string {
	switch {
	case statusCode >= 500:
		return "error"
	case statusCode >= 400:
		return "warn"
	default:
		return "info"
	}
}

func sanitizeRecordedBody(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return truncateRecordedString(string(body))
	}
	return truncateRecordedString(string(mustMarshalJSON(redactRecordedValue(value))))
}

func redactRecordedValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			lower := strings.ToLower(k)
			if lower == "api_key" || lower == "apikey" || lower == "admin_key" || lower == "authorization" || lower == "password" || lower == "access_token" || lower == "refresh_token" || lower == "cookie" {
				out[k] = "[REDACTED]"
				continue
			}
			if lower == "data" || lower == "url" {
				if s := stringFromAny(v); looksLikeImagePayload(s) {
					out[k] = imageRedaction(s)
					continue
				}
			}
			out[k] = redactRecordedValue(v)
		}
		return out
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			out = append(out, redactRecordedValue(item))
		}
		return out
	case string:
		var nested any
		if json.Unmarshal([]byte(typed), &nested) == nil {
			switch nested.(type) {
			case map[string]any, []any:
				return string(mustMarshalJSON(redactRecordedValue(nested)))
			}
		}
		if looksLikeImagePayload(typed) {
			return imageRedaction(typed)
		}
		return limitRecorded(typed, 1024*1024)
	default:
		return typed
	}
}

func looksLikeImagePayload(value string) bool {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "data:image/") {
		return true
	}
	if len(value) > 4096 && isLikelyBase64(value) {
		return true
	}
	return false
}

func imageRedaction(value string) string {
	return fmt.Sprintf("[image payload redacted, %d chars]", len(value))
}

func isLikelyBase64(value string) bool {
	for _, r := range value {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '/' || r == '=' || r == '\n' || r == '\r' {
			continue
		}
		return false
	}
	return true
}

func mustMarshalJSON(value any) []byte {
	body, err := json.Marshal(value)
	if err != nil {
		return []byte("{}")
	}
	return body
}

func truncateRecordedString(value string) string {
	return limitRecorded(value, 1024*1024)
}
