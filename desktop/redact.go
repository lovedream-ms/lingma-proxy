package main

import (
	"encoding/json"
	"fmt"
	"lingma-ipc-proxy/internal/httpapi"
	"regexp"
	"strings"
)

func sanitizeLogs(logs []AppLog) []AppLog {
	out := make([]AppLog, 0, len(logs))
	for _, entry := range logs {
		out = append(out, AppLog{
			CreatedAt: entry.CreatedAt,
			Time:      entry.Time,
			Level:     entry.Level,
			Message:   redactPlainText(entry.Message),
		})
	}
	return out
}

func sanitizeRequests(requests []RequestRecord) []RequestRecord {
	out := make([]RequestRecord, 0, len(requests))
	for _, record := range requests {
		record.Trace = httpapi.SanitizeTrace(record.Trace, "full", true, 65536)
		for i := range record.Trace.UpstreamAttempts {
			record.Trace.UpstreamAttempts[i].Output = redactAndLimitPayload(record.Trace.UpstreamAttempts[i].Output)
			record.Trace.UpstreamAttempts[i].Request = redactAndLimitPayload(record.Trace.UpstreamAttempts[i].Request)
		}
		out = append(out, RequestRecord{
			Trace: record.Trace, Diagnosis: record.Diagnosis,
			ID:           record.ID,
			CreatedAt:    record.CreatedAt,
			Time:         record.Time,
			Method:       record.Method,
			Path:         record.Path,
			Model:        record.Model,
			StatusCode:   record.StatusCode,
			Duration:     record.Duration,
			Size:         record.Size,
			HasReqBody:   record.HasReqBody,
			HasRespBody:  record.HasRespBody,
			InputTokens:  record.InputTokens,
			OutputTokens: record.OutputTokens,
			TotalTokens:  record.TotalTokens,
			ReqBody:      redactAndLimitPayload(record.ReqBody),
			RespBody:     redactAndLimitPayload(record.RespBody),
		})
	}
	return out
}

func redactAndLimitPayload(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if payload, ok := trySanitizeJSON(trimmed); ok {
		return limitString(payload, feedbackPayloadCharLimit)
	}
	return limitString(redactPlainText(trimmed), feedbackPayloadCharLimit)
}

func trySanitizeJSON(raw string) (string, bool) {
	var payload any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return "", false
	}
	sanitized := sanitizeValue("", payload)
	data, err := json.MarshalIndent(sanitized, "", "  ")
	if err != nil {
		return "", false
	}
	return string(data), true
}

func sanitizeValue(key string, value any) any {
	if isSensitiveFieldName(key) {
		return "[REDACTED]"
	}
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for childKey, childValue := range typed {
			out[childKey] = sanitizeValue(childKey, childValue)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, child := range typed {
			out[index] = sanitizeValue(key, child)
		}
		return out
	case string:
		return sanitizeStringValue(key, typed)
	default:
		return value
	}
}

func sanitizeStringValue(key, value string) string {
	if isSensitiveFieldName(key) {
		return "[REDACTED]"
	}
	trimmed := strings.TrimSpace(value)
	if strings.HasPrefix(trimmed, "data:image/") {
		return "[REDACTED_IMAGE_DATA_URL]"
	}
	if looksLikeBase64Blob(trimmed) {
		return "[REDACTED_BINARY_DATA]"
	}
	return limitString(redactPlainText(value), feedbackStringFieldLimit)
}

func isSensitiveFieldName(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(key, "-", "_")))
	switch normalized {
	case "authorization", "cookie", "set_cookie", "x_api_key", "api_key", "access_token", "refresh_token", "token", "password", "secret", "machine_id", "machineid", "user_id", "userid":
		return true
	default:
		return strings.HasSuffix(normalized, "_token") || strings.HasSuffix(normalized, "_secret") || strings.HasSuffix(normalized, "_cookie")
	}
}

var (
	bearerPattern    = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?bearer\s+)[^"'\s,}]+`)
	tokenPairPattern = regexp.MustCompile(`(?i)\b(access_token|refresh_token|token|api_key|cookie|set-cookie|password|secret)\b["']?\s*[:=]\s*["']?([^"'\n\r,}]+)`)
	machineIDPattern = regexp.MustCompile(`(?i)\b(machineid|machine_id|userid|user_id)\b["']?\s*[:=]\s*["']?([^"'\n\r,}]+)`)
)

func redactPlainText(value string) string {
	result := value
	result = bearerPattern.ReplaceAllString(result, "${1}[REDACTED]")
	result = tokenPairPattern.ReplaceAllString(result, `$1="[REDACTED]"`)
	result = machineIDPattern.ReplaceAllString(result, `$1="[REDACTED]"`)
	result = strings.ReplaceAll(result, "\u0000", "")
	return result
}

func looksLikeBase64Blob(value string) bool {
	if len(value) < 2048 {
		return false
	}
	for _, r := range value {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '+' || r == '/' || r == '=' || r == '\n' || r == '\r' {
			continue
		}
		return false
	}
	return true
}

func limitString(value string, limit int) string {
	if limit <= 0 {
		return value
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + fmt.Sprintf("\n... [TRUNCATED %d chars]", len(runes)-limit)
}

func maskIdentifier(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= 8 {
		return string(runes[:1]) + "***"
	}
	return string(runes[:4]) + "..." + string(runes[len(runes)-4:])
}
