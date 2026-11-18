package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lingma-ipc-proxy/internal/remote"
	"lingma-ipc-proxy/internal/service"
)

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func upstreamAPIErrorPayload(err error) map[string]any {
	payload := map[string]any{"type": "api_error", "message": err.Error(), "code": nil, "param": nil}
	var loop *service.ToolLoopError
	if errors.As(err, &loop) {
		payload["type"] = "invalid_request_error"
		payload["code"] = "tool_loop_detected"
		payload["retryable"] = false
		payload["period"] = loop.Period
		payload["repetitions"] = loop.Repeats
		return payload
	}
	var upstream *remote.UpstreamError
	if errors.As(err, &upstream) {
		payload["status"] = upstream.StatusCode
		payload["code"] = upstream.Code
		if upstream.StatusCode == http.StatusTooManyRequests {
			payload["type"] = "rate_limit_error"
		}
		if upstream.QuotaExhausted {
			payload["code"] = "insufficient_quota"
		}
		if upstream.RetryAfter > 0 && !upstream.QuotaExhausted {
			payload["retry_after_seconds"] = int64(math.Ceil(upstream.RetryAfter.Seconds()))
		}
	}
	return payload
}

func writeUpstreamAPIError(w http.ResponseWriter, err error, anthropic bool) {
	status := http.StatusInternalServerError
	var loop *service.ToolLoopError
	if errors.As(err, &loop) {
		status = http.StatusBadRequest
	}
	var upstream *remote.UpstreamError
	if errors.As(err, &upstream) {
		if upstream.StatusCode >= 400 && upstream.StatusCode <= 599 {
			status = upstream.StatusCode
		}
		if upstream.RetryAfter > 0 && !upstream.QuotaExhausted {
			w.Header().Set("Retry-After", strconv.FormatInt(int64(math.Ceil(upstream.RetryAfter.Seconds())), 10))
		}
	}
	payload := map[string]any{"error": upstreamAPIErrorPayload(err)}
	if anthropic {
		payload["type"] = "error"
	}
	writeJSON(w, status, payload)
}

func writeAnthropicError(w http.ResponseWriter, status int, kind string, message string) {
	writeJSON(w, status, map[string]any{
		"type": "error",
		"error": map[string]any{
			"type":    kind,
			"message": message,
		},
	})
}

func writeOpenAIError(w http.ResponseWriter, status int, kind string, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    kind,
			"code":    nil,
			"param":   nil,
		},
	})
}

func writeOpenAIChatCompletion(w http.ResponseWriter, result *service.ChatResult) {
	created := time.Now().Unix()
	message := map[string]any{
		"role":    "assistant",
		"content": result.Text,
	}
	if result.ThoughtText != "" {
		message["reasoning_content"] = result.ThoughtText
	}
	finishReason := "stop"
	if len(result.ToolCalls) > 0 {
		toolCalls := make([]map[string]any, 0, len(result.ToolCalls))
		for _, tc := range result.ToolCalls {
			argsJSON, _ := json.Marshal(tc.Arguments)
			toolCalls = append(toolCalls, map[string]any{
				"id":   tc.ID,
				"type": "function",
				"function": map[string]any{
					"name":      tc.Name,
					"arguments": string(argsJSON),
				},
			})
		}
		message["tool_calls"] = toolCalls
		finishReason = "tool_calls"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano()),
		"object":  "chat.completion",
		"created": created,
		"model":   result.Model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       message,
			"finish_reason": finishReason,
		}},
		"usage": openAIUsagePayload(result),
	})
}

// writeOpenAIUsageChunk emits the OpenAI-compatible trailing usage chunk
// (`choices: []` + `usage`). Per the OpenAI streaming spec it is sent after the
// finish chunk and before `data: [DONE]`; clients need it to display token
// counts, token speed and context-window usage.
func writeOpenAIUsageChunk(w http.ResponseWriter, flusher http.Flusher, chatID string, created int64, model string, result *service.ChatResult) {
	_ = writeOpenAIChunk(w, flusher, map[string]any{
		"id":      chatID,
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []map[string]any{},
		"usage":   openAIUsagePayload(result),
	})
}

// openAIUsagePayload builds the OpenAI usage object shared by the streaming and
// non-streaming chat completions endpoints. Session occupancy is separate from
// per-request input/output counts. Cache-read and reasoning details are only advertised
// when they are actually known, so clients never show a fabricated hit rate.
func openAIUsagePayload(result *service.ChatResult) map[string]any {
	promptTokens := 0
	completionTokens := 0
	cachedTokens := 0
	reasoningTokens := 0
	outputSpeed := 0.0
	if result != nil {
		promptTokens = result.InputTokens
		completionTokens = result.OutputTokens
		cachedTokens = result.CachedTokens
		reasoningTokens = result.ReasoningTokens
		started := result.FirstTokenTime
		if started.IsZero() {
			started = result.StartTime
		}
		if result.StreamedTokenEvents > 1 && !started.IsZero() && result.EndTime.After(started) && result.OutputTokens > 0 {
			outputSpeed = float64(result.OutputTokens) / result.EndTime.Sub(started).Seconds()
		}

	}
	if promptTokens < 0 {
		promptTokens = 0
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	cachedTokens = min(promptTokens, max(0, cachedTokens))
	reasoningTokens = min(completionTokens, max(0, reasoningTokens))
	usage := map[string]any{
		"prompt_tokens":     promptTokens,
		"completion_tokens": completionTokens,
		"total_tokens":      promptTokens + completionTokens,
	}
	// Speed requires measured upstream timing, never SSE replay timing.
	if outputSpeed > 0 {
		usage["output_speed_tokens_per_second"] = outputSpeed
	}
	if cachedTokens > 0 {
		usage["prompt_tokens_details"] = map[string]any{"cached_tokens": cachedTokens}
	}
	if reasoningTokens > 0 {
		usage["completion_tokens_details"] = map[string]any{"reasoning_tokens": reasoningTokens}
	}
	if result != nil && (result.UsedTokens > 0 || result.LimitTokens > 0) {
		contextUsage := map[string]any{"used_tokens": max(0, result.UsedTokens)}
		if result.LimitTokens > 0 {
			contextUsage["limit_tokens"] = result.LimitTokens
		}
		if result.ContextUsageEstimated {
			contextUsage["source"] = "estimated"
		} else {
			contextUsage["source"] = "upstream"
		}
		usage["context_window"] = contextUsage
	}
	if result != nil && (result.InputTokensEstimated || result.OutputTokensEstimated) {
		inputSource, outputSource := "upstream", "upstream"
		if result.InputTokensEstimated {
			inputSource = "estimated"
		}
		if result.OutputTokensEstimated {
			outputSource = "estimated"
		}
		usage["token_count_source"] = map[string]any{"input_tokens": inputSource, "output_tokens": outputSource}
	}
	return usage
}

func openAIResponsesUsagePayload(result *service.ChatResult) map[string]any {
	chat := openAIUsagePayload(result)
	usage := map[string]any{
		"input_tokens":  chat["prompt_tokens"],
		"output_tokens": chat["completion_tokens"],
		"total_tokens":  chat["total_tokens"],
	}
	for source, target := range map[string]string{
		"prompt_tokens_details":          "input_tokens_details",
		"completion_tokens_details":      "output_tokens_details",
		"context_window":                 "context_window",
		"token_count_source":             "token_count_source",
		"output_speed_tokens_per_second": "output_speed_tokens_per_second",
	} {
		if value, ok := chat[source]; ok {
			usage[target] = value
		}
	}
	return usage
}

func writeOpenAIResponse(w http.ResponseWriter, result *service.ChatResult) {
	responseID := fmt.Sprintf("resp_%d", time.Now().UnixNano())
	created := time.Now().Unix()
	writeJSON(w, http.StatusOK, buildOpenAIResponseBody(responseID, created, result.Model, result, "", strings.TrimSpace(result.ThoughtText) != ""))
}

func buildOpenAIResponseMessageItem(messageID string, text string, status string) map[string]any {
	item := map[string]any{
		"id":      messageID,
		"type":    "message",
		"status":  status,
		"role":    "assistant",
		"content": []map[string]any{},
	}
	if strings.TrimSpace(text) != "" {
		item["content"] = []map[string]any{{
			"type": "output_text",
			"text": text,
		}}
	}
	return item
}

func responseTextForResponses(result *service.ChatResult) string {
	if result == nil {
		return ""
	}
	if len(result.ToolCalls) > 0 {
		return ""
	}
	return strings.TrimSpace(result.Text)
}

func buildOpenAIResponseBody(responseID string, created int64, model string, result *service.ChatResult, messageID string, includeReasoning bool) map[string]any {
	output := make([]map[string]any, 0, 1+len(result.ToolCalls))
	if includeReasoning && strings.TrimSpace(result.ThoughtText) != "" {
		output = append(output, buildOpenAIResponseReasoningItem("rs_"+responseID, result.ThoughtText, "completed"))
	}
	text := responseTextForResponses(result)
	if text != "" {
		if strings.TrimSpace(messageID) == "" {
			messageID = fmt.Sprintf("msg_%d", time.Now().UnixNano())
		}
		output = append(output, buildOpenAIResponseMessageItem(messageID, text, "completed"))
	}
	for _, tc := range result.ToolCalls {
		argsJSON, _ := json.Marshal(tc.Arguments)
		output = append(output, map[string]any{
			"type":      "function_call",
			"id":        tc.ID,
			"call_id":   tc.ID,
			"name":      tc.Name,
			"arguments": string(argsJSON),
			"status":    "completed",
		})
	}
	if strings.TrimSpace(model) == "" {
		model = result.Model
	}
	return map[string]any{
		"id":          responseID,
		"object":      "response",
		"created_at":  created,
		"status":      "completed",
		"model":       model,
		"output":      output,
		"output_text": text,
		"usage":       openAIResponsesUsagePayload(result),
	}
}
