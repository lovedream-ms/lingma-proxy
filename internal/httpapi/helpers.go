package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"lingma-ipc-proxy/internal/observe"
	"lingma-ipc-proxy/internal/service"
)

func truthyEnv(name string) bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return value == "1" || value == "true" || value == "yes" || value == "on"
}

func maxTokens(a, b int) int {
	if b > 0 {
		return b
	}
	return a
}

func extractText(content any) string {
	switch typed := content.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(typed)
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			text := extractText(item)
			if text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if text := stringFromAny(typed["text"]); text != "" {
			return text
		}
		if text := stringFromAny(typed["input_text"]); text != "" {
			return text
		}
		if nested := extractText(typed["content"]); nested != "" {
			return nested
		}
		return ""
	default:
		return ""
	}
}

func stringFromAny(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	default:
		return ""
	}
}

func decodeJSON(r *http.Request, out any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	decoder.UseNumber()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func shouldEmitAnthropicThinking(req service.ChatRequest, result *service.ChatResult) bool {
	return (strings.TrimSpace(req.ReasoningEffort) != "" && !strings.EqualFold(strings.TrimSpace(req.ReasoningEffort), "none")) && result != nil && strings.TrimSpace(result.ThoughtText) != ""
}

func shouldEmitResponsesReasoning(req service.ChatRequest, result *service.ChatResult) bool {
	if strings.TrimSpace(req.ReasoningEffort) == "" || strings.EqualFold(strings.TrimSpace(req.ReasoningEffort), "none") {
		return false
	}
	if result == nil {
		return true
	}
	return strings.TrimSpace(result.ThoughtText) != ""
}

func streamingHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, event string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\n", event); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", body); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func writeOpenAIChunk(w http.ResponseWriter, flusher http.Flusher, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", body); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, x-api-key, anthropic-version")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) acquire(ctx context.Context) bool {
	observe.Emit(ctx, "queued", "", 0)
	queueCtx, cancel := context.WithTimeout(ctx, time.Duration(s.svc.RuntimeConfig().QueueTimeoutSeconds)*time.Second)
	defer cancel()
	select {
	case s.sem <- struct{}{}:
		observe.Emit(ctx, "upstream", "", 0)
		return true
	case <-queueCtx.Done():
		observe.Fail(ctx, "queue_timeout", "排队等待超时或请求已取消", "降低并发请求数量，或调整排队上限")
		return false
	}
}

func (s *Server) release() {
	select {
	case <-s.sem:
	default:
	}
}
