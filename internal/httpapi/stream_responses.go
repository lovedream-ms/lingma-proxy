package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"lingma-ipc-proxy/internal/service"
)

func (s *Server) handleOpenAIResponsesStream(w http.ResponseWriter, r *http.Request, req service.ChatRequest) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeOpenAIError(w, http.StatusInternalServerError, "api_error", "streaming is not supported by this server")
		return
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = "lingma"
	}
	responseID := fmt.Sprintf("resp_%d", time.Now().UnixNano())
	messageID := fmt.Sprintf("msg_%d", time.Now().UnixNano())
	created := time.Now().Unix()
	messageStarted := false
	streamingHeaders(w)
	emitter := newOpenAIResponseStreamEmitter(w, flusher, responseID)
	if err := emitter.Event("response.created", map[string]any{
		"type": "response.created",
		"response": map[string]any{
			"id":         responseID,
			"object":     "response",
			"created_at": created,
			"status":     "in_progress",
			"model":      model,
		},
	}); err != nil {
		return
	}

	if shouldAggregateToolStream(req) {
		result, err := s.svc.Generate(r.Context(), req)
		if err != nil {
			_ = emitter.Event("error", map[string]any{"type": "error", "error": upstreamAPIErrorPayload(err)})
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}
		writeOpenAIResponseStreamCompleted(emitter, responseID, created, model, result, messageID, false, shouldEmitResponsesReasoning(req, result))
		return
	}

	events, done, err := s.svc.GenerateStream(r.Context(), req)
	if err != nil {
		writeUpstreamAPIError(w, err, false)
		return
	}

	filter := newToolStreamFilter(len(req.Tools) > 0)
	eventsCh := events
	doneCh := done
	var final *service.ChatResult
	var finalErr error
	pendingText := make([]string, 0, 16)
	pendingThought := make([]string, 0, 16)
	reasoningEnabled := (strings.TrimSpace(req.ReasoningEffort) != "" && !strings.EqualFold(strings.TrimSpace(req.ReasoningEffort), "none"))
	reasoningEmitted := false

	for eventsCh != nil || doneCh != nil {
		select {
		case <-r.Context().Done():
			return
		case event, ok := <-eventsCh:
			if !ok {
				eventsCh = nil
				continue
			}
			switch event.Type {
			case service.StreamEventThinking:
				if reasoningEnabled && strings.TrimSpace(event.Delta) != "" {
					pendingThought = append(pendingThought, event.Delta)
				}
			default:
				for _, delta := range filter.Push(event.Delta) {
					if delta == "" {
						continue
					}
					pendingText = append(pendingText, delta)
				}
			}
		case result, ok := <-doneCh:
			if !ok {
				doneCh = nil
				continue
			}
			final = result.Result
			finalErr = result.Err
			doneCh = nil
		}
	}

	if finalErr != nil {
		_ = emitter.Event("error", map[string]any{"type": "error", "error": upstreamAPIErrorPayload(finalErr)})
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
		return
	}
	if final == nil {
		_ = emitter.Event("error", map[string]any{"type": "error", "error": map[string]any{"type": "api_error", "message": "stream finished without a final result"}})
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
		return
	}
	reasoningEnabled = shouldEmitResponsesReasoning(req, final)
	if reasoningEnabled && len(pendingThought) > 0 {
		reasoningText := strings.Join(pendingThought, "")
		if err := writeOpenAIResponseReasoning(emitter, "rs_"+responseID, 0, reasoningText); err != nil {
			return
		}
		reasoningEmitted = true
	}
	if len(final.ToolCalls) == 0 {
		pendingText = append(pendingText, filter.Flush()...)
		for _, delta := range pendingText {
			if delta == "" {
				continue
			}
			outputIndex := 0
			if reasoningEmitted {
				outputIndex = 1
			}
			if !messageStarted {
				if err := writeOpenAIResponseMessageStarted(emitter, messageID, outputIndex); err != nil {
					return
				}
				messageStarted = true
			}
			if err := emitter.Event("response.output_text.delta", map[string]any{
				"type":          "response.output_text.delta",
				"item_id":       messageID,
				"output_index":  outputIndex,
				"content_index": 0,
				"delta":         delta,
			}); err != nil {
				return
			}
		}
	}
	writeOpenAIResponseStreamCompleted(emitter, responseID, created, model, final, messageID, messageStarted, reasoningEmitted)
}

type openAIResponseStreamEmitter struct {
	w          http.ResponseWriter
	flusher    http.Flusher
	responseID string
	sequence   int
}

func newOpenAIResponseStreamEmitter(w http.ResponseWriter, flusher http.Flusher, responseID string) *openAIResponseStreamEmitter {
	return &openAIResponseStreamEmitter{w: w, flusher: flusher, responseID: responseID}
}

func (e *openAIResponseStreamEmitter) Event(name string, payload map[string]any) error {
	if payload == nil {
		payload = map[string]any{}
	}
	if _, ok := payload["sequence_number"]; !ok {
		payload["sequence_number"] = e.sequence
		e.sequence++
	}
	if _, ok := payload["response_id"]; !ok && e.responseID != "" {
		payload["response_id"] = e.responseID
	}
	return writeSSEEvent(e.w, e.flusher, name, payload)
}

func writeOpenAIResponseMessageStarted(emitter *openAIResponseStreamEmitter, messageID string, outputIndex int) error {
	if err := emitter.Event("response.output_item.added", map[string]any{
		"type":         "response.output_item.added",
		"output_index": outputIndex,
		"item":         buildOpenAIResponseMessageItem(messageID, "", "in_progress"),
	}); err != nil {
		return err
	}
	return emitter.Event("response.content_part.added", map[string]any{
		"type":          "response.content_part.added",
		"item_id":       messageID,
		"output_index":  outputIndex,
		"content_index": 0,
		"part": map[string]any{
			"type": "output_text",
			"text": "",
		},
	})
}

func buildOpenAIResponseReasoningItem(itemID string, reasoningText string, status string) map[string]any {
	return map[string]any{
		"id":     itemID,
		"type":   "reasoning",
		"status": status,
		"summary": []map[string]any{{
			"type": "summary_text",
			"text": reasoningText,
		}},
	}
}

func writeOpenAIResponseReasoning(emitter *openAIResponseStreamEmitter, itemID string, outputIndex int, reasoningText string) error {
	if err := emitter.Event("response.output_item.added", map[string]any{
		"type":         "response.output_item.added",
		"output_index": outputIndex,
		"item":         buildOpenAIResponseReasoningItem(itemID, "", "in_progress"),
	}); err != nil {
		return err
	}
	if err := emitter.Event("response.reasoning_summary_part.added", map[string]any{
		"type":          "response.reasoning_summary_part.added",
		"item_id":       itemID,
		"output_index":  outputIndex,
		"summary_index": 0,
		"part": map[string]any{
			"type": "summary_text",
			"text": "",
		},
	}); err != nil {
		return err
	}
	if err := emitter.Event("response.reasoning_summary_text.delta", map[string]any{
		"type":          "response.reasoning_summary_text.delta",
		"item_id":       itemID,
		"output_index":  outputIndex,
		"summary_index": 0,
		"delta":         reasoningText,
	}); err != nil {
		return err
	}
	if err := emitter.Event("response.reasoning_summary_text.done", map[string]any{
		"type":          "response.reasoning_summary_text.done",
		"item_id":       itemID,
		"output_index":  outputIndex,
		"summary_index": 0,
		"text":          reasoningText,
	}); err != nil {
		return err
	}
	if err := emitter.Event("response.reasoning_summary_part.done", map[string]any{
		"type":          "response.reasoning_summary_part.done",
		"item_id":       itemID,
		"output_index":  outputIndex,
		"summary_index": 0,
		"part": map[string]any{
			"type": "summary_text",
			"text": reasoningText,
		},
	}); err != nil {
		return err
	}
	return emitter.Event("response.output_item.done", map[string]any{
		"type":         "response.output_item.done",
		"output_index": outputIndex,
		"item":         buildOpenAIResponseReasoningItem(itemID, reasoningText, "completed"),
	})
}

func writeOpenAIResponseStreamCompleted(emitter *openAIResponseStreamEmitter, responseID string, created int64, model string, result *service.ChatResult, messageID string, messageStarted bool, reasoningEmitted bool) {
	outputIndex := 0
	if reasoningEmitted {
		outputIndex++
	}
	text := responseTextForResponses(result)
	if text != "" {
		if !messageStarted {
			_ = writeOpenAIResponseMessageStarted(emitter, messageID, outputIndex)
		}
		_ = emitter.Event("response.content_part.done", map[string]any{
			"type":          "response.content_part.done",
			"item_id":       messageID,
			"output_index":  outputIndex,
			"content_index": 0,
			"part": map[string]any{
				"type": "output_text",
				"text": text,
			},
		})
		_ = emitter.Event("response.output_text.done", map[string]any{
			"type":          "response.output_text.done",
			"item_id":       messageID,
			"output_index":  outputIndex,
			"content_index": 0,
			"text":          text,
		})
		_ = emitter.Event("response.output_item.done", map[string]any{
			"type":         "response.output_item.done",
			"output_index": outputIndex,
			"item":         buildOpenAIResponseMessageItem(messageID, text, "completed"),
		})
		outputIndex++
	}
	for _, tc := range result.ToolCalls {
		argsJSON, _ := json.Marshal(tc.Arguments)
		argsText := string(argsJSON)
		_ = emitter.Event("response.output_item.added", map[string]any{
			"type":         "response.output_item.added",
			"output_index": outputIndex,
			"item": map[string]any{
				"type":      "function_call",
				"id":        tc.ID,
				"call_id":   tc.ID,
				"name":      tc.Name,
				"arguments": "",
				"status":    "in_progress",
			},
		})
		_ = emitter.Event("response.function_call_arguments.delta", map[string]any{
			"type":         "response.function_call_arguments.delta",
			"item_id":      tc.ID,
			"output_index": outputIndex,
			"delta":        argsText,
		})
		_ = emitter.Event("response.function_call_arguments.done", map[string]any{
			"type":         "response.function_call_arguments.done",
			"item_id":      tc.ID,
			"output_index": outputIndex,
			"name":         tc.Name,
			"arguments":    argsText,
		})
		_ = emitter.Event("response.output_item.done", map[string]any{
			"type":         "response.output_item.done",
			"output_index": outputIndex,
			"item": map[string]any{
				"type":      "function_call",
				"id":        tc.ID,
				"call_id":   tc.ID,
				"name":      tc.Name,
				"arguments": argsText,
				"status":    "completed",
			},
		})
		outputIndex++
	}
	_ = emitter.Event("response.completed", map[string]any{
		"type":     "response.completed",
		"response": buildOpenAIResponseBody(responseID, created, model, result, messageID, reasoningEmitted),
	})
	_, _ = fmt.Fprint(emitter.w, "data: [DONE]\n\n")
	emitter.flusher.Flush()
}
