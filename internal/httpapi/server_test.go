package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lingma-ipc-proxy/internal/remote"
	"lingma-ipc-proxy/internal/service"
	"lingma-ipc-proxy/internal/toolemulation"
)

func TestVerifyDiscoveryUsesUpstreamModelMetadata(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("discovery attempted a non-GET request: %s", r.Method)
			http.Error(w, "discovery must not send chat probes", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"chat":[{"key":"kmodel","display_name":"Kimi-K2.6","context_window":32768,"supports_vision":false,"enable":true},{"key":"future-vision","display_name":"Future Vision","maxInputTokens":180000,"contextConfig":{"200K":{"isDefault":true,"tokenCount":200000},"400K":{"tokenCount":400000}},"supports_vision":true,"enable":true},{"key":"future-text","display_name":"Future Text","enable":true}]}`))
	}))
	t.Cleanup(upstream.Close)
	auth := filepath.Join(t.TempDir(), "auth.json")
	if err := remote.SaveCredentialFile(remote.Credential{CosyKey: "test", EncryptUserInfo: "test", UserID: "test", MachineID: "test"}, auth); err != nil {
		t.Fatal(err)
	}
	svc := service.New(service.Config{Backend: service.BackendRemote, RemoteBaseURL: upstream.URL, RemoteAuthFile: auth, Model: "kmodel"})
	t.Cleanup(func() { _ = svc.Close() })
	server := NewServer("", svc)
	for _, endpoint := range []struct{ path, list, id string }{
		{"/models", "data", "id"},
		{"/v1/models", "data", "id"},
		{"/api/v1/models", "models", "id"},
		{"/api/tags", "models", "name"},
	} {
		t.Run(endpoint.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			server.http.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, endpoint.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var payload struct {
				Data   []map[string]any `json:"data"`
				Models []map[string]any `json:"models"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			models := payload.Data
			if endpoint.list == "models" {
				models = payload.Models
			}
			if len(models) != 3 {
				t.Fatalf("expected exactly upstream's 3 models, got %d", len(models))
			}
			for _, model := range models {
				id := model[endpoint.id].(string)
				vision := id == "Future Vision"
				if model["supports_vision"] != vision || model["supports_text"] != true {
					t.Fatalf("%s capability fields = %#v", id, model)
				}
				modalities, ok := model["input_modalities"].([]any)
				if !ok || len(modalities) == 0 || modalities[0] != "text" || (len(modalities) == 2) != vision {
					t.Fatalf("%s modalities = %#v", id, model["input_modalities"])
				}
				wantContext := map[string]float64{"Kimi-K2.6": 32768, "Future Vision": 200000, "Future Text": 0}[id]
				contextKey := "context_window"
				if endpoint.path == "/api/v1/models" {
					contextKey = "max_context_length"
					if vision {
						wantContext = 400000
					}
				}
				if model[contextKey] != wantContext {
					t.Fatalf("%s context = %#v, want %v", id, model[contextKey], wantContext)
				}
				if endpoint.path == "/v1/models" || endpoint.path == "/models" {
					maximum := wantContext
					if vision {
						maximum = 400000
					}
					if model["max_context_length"] != maximum || model["contextWindow"] != maximum {
						t.Fatalf("maximum context lost: %#v", model)
					}
					caps, _ := model["capabilities"].(map[string]any)
					if caps["vision"] != vision {
						t.Fatalf("capability lost: %#v", model)
					}
				}
				if vision && model["max_input_tokens"] != float64(180000) {
					t.Fatalf("%s input budget = %#v, want 180000 independently of 200000 context", id, model["max_input_tokens"])
				}
				if !vision {
					if _, ok := model["max_input_tokens"]; ok {
						t.Fatalf("%s advertises an unknown input budget", id)
					}
				}
			}
		})
	}
	for _, path := range []string{"/props", "/v1/props"} {
		rec := httptest.NewRecorder()
		server.http.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var props struct {
			Settings struct {
				Context int `json:"n_ctx"`
			} `json:"default_generation_settings"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &props) != nil || props.Settings.Context != 32768 {
			t.Fatalf("%s lost upstream context: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestVerifyNewModelDisplayNameRoutesAfterWarmup(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"app":[{"key":"future-route","displayName":"Future Model","isVl":false}]}`))
			return
		}
		var payload struct {
			Model struct {
				Key string `json:"key"`
			} `json:"model_config"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model.Key != "future-route" {
			t.Errorf("display name not resolved to current routing ID: %q", payload.Model.Key)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":1}}\n\ndata: [DONE]\n\n"))
	}))
	defer upstream.Close()
	auth := filepath.Join(t.TempDir(), "credentials.json")
	if err := remote.SaveCredentialFile(remote.Credential{CosyKey: "synthetic", EncryptUserInfo: "synthetic", UserID: "synthetic", MachineID: "synthetic"}, auth); err != nil {
		t.Fatal(err)
	}
	svc := service.New(service.Config{Backend: service.BackendRemote, RemoteBaseURL: upstream.URL, RemoteAuthFile: auth})
	defer svc.Close()
	if err := svc.Warmup(context.Background()); err != nil {
		t.Fatal(err)
	}
	server := NewServer("", svc)
	rec := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"Future Model","messages":[{"role":"user","content":"hello"}]}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"content":"OK"`) {
		t.Fatalf("new display-name request failed: %d", rec.Code)
	}
}

func TestNormalizeOpenAIRequestCollectsSystemMessages(t *testing.T) {
	req := openAIChatRequest{
		Model: "test-model",
		Messages: []rawMessage{
			{Role: "system", Content: "You are concise."},
			{Role: "user", Content: "Hello"},
			{Role: "assistant", Content: "Hi"},
			{Role: "system", Content: "Answer in Chinese."},
			{Role: "tool", Content: "ignored"},
			{Role: "user", Content: []any{
				map[string]any{"type": "text", "text": "Follow up"},
			}},
		},
	}

	normalized, err := normalizeOpenAIRequest(req)
	if err != nil {
		t.Fatalf("normalizeOpenAIRequest() error = %v", err)
	}
	if normalized.Model != "test-model" {
		t.Fatalf("model = %q", normalized.Model)
	}
	if normalized.System != "You are concise.\n\nAnswer in Chinese." {
		t.Fatalf("system = %q", normalized.System)
	}
	if len(normalized.Messages) != 3 {
		t.Fatalf("message count = %d", len(normalized.Messages))
	}
	if normalized.Messages[0].Role != "user" || normalized.Messages[0].Text != "Hello" {
		t.Fatalf("first message = %+v", normalized.Messages[0])
	}
	if normalized.Messages[1].Role != "assistant" || normalized.Messages[1].Text != "Hi" {
		t.Fatalf("second message = %+v", normalized.Messages[1])
	}
	if normalized.Messages[2].Role != "user" || normalized.Messages[2].Text != "Follow up" {
		t.Fatalf("third message = %+v", normalized.Messages[2])
	}
}

func TestCapabilitiesAdvertiseAgentCompatibility(t *testing.T) {
	server := NewServer("", service.New(service.Config{
		Model:   "Qwen3-Coder",
		Timeout: time.Second,
	}))

	req := httptest.NewRequest(http.MethodGet, "/capabilities", nil)
	rec := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	features, ok := body["features"].(map[string]any)
	if !ok {
		t.Fatalf("missing features: %#v", body)
	}
	for _, key := range []string{"tools", "tool_alias_mapping", "images", "local_image_paths", "image_auto_resize"} {
		if features[key] != true {
			t.Fatalf("feature %s = %#v", key, features[key])
		}
	}
	protocols, ok := body["protocols"].([]any)
	if !ok {
		t.Fatalf("missing protocols: %#v", body)
	}
	foundResponses := false
	for _, item := range protocols {
		if item == "openai.responses" {
			foundResponses = true
			break
		}
	}
	if !foundResponses {
		t.Fatalf("protocols = %#v", protocols)
	}
}

func TestDebugAppLogsUsesProviderAndSkipsRecorder(t *testing.T) {
	server := NewServer("", service.New(service.Config{
		Model:   "Qwen3-Coder",
		Timeout: time.Second,
	}))
	server.AppLogs = func(limit int, source string) []DebugAppLogRecord {
		if limit != 7 {
			t.Fatalf("limit = %d", limit)
		}
		if source != "app" {
			t.Fatalf("source = %q", source)
		}
		return []DebugAppLogRecord{{
			Time:    "12:00:00",
			Source:  "app",
			Level:   "info",
			Message: "hello",
		}}
	}

	req := httptest.NewRequest(http.MethodGet, "/debug/app-logs?limit=7&source=app", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["kind"] != "desktop_app_logs" {
		t.Fatalf("kind = %#v", body["kind"])
	}
	if body["count"].(float64) != 1 {
		t.Fatalf("count = %#v", body["count"])
	}
	if len(server.debugRecords(10)) != 0 {
		t.Fatalf("debug app log inspection should not be recorded as a request")
	}
}

func TestResponsesRequestToChatRequest(t *testing.T) {
	req := openAIResponsesRequest{
		Model:        "resp-model",
		Instructions: "You are concise.",
		Input: []any{map[string]any{
			"role":    "user",
			"content": []any{map[string]any{"type": "input_text", "text": "hello"}},
		}},
		MaxOutputTokens: 64,
		Reasoning:       map[string]any{"effort": "medium"},
		Text:            map[string]any{"format": map[string]any{"type": "json_object"}},
	}

	chatReq, err := responsesRequestToChatRequest(req)
	if err != nil {
		t.Fatalf("responsesRequestToChatRequest() error = %v", err)
	}
	if chatReq.Model != "resp-model" {
		t.Fatalf("model = %q", chatReq.Model)
	}
	if chatReq.MaxCompletionTokens != 64 {
		t.Fatalf("max completion tokens = %d", chatReq.MaxCompletionTokens)
	}
	if chatReq.ReasoningEffort != "medium" {
		t.Fatalf("reasoning effort = %q", chatReq.ReasoningEffort)
	}
	if len(chatReq.Messages) != 2 {
		t.Fatalf("message count = %d", len(chatReq.Messages))
	}
	if chatReq.Messages[0].Role != "system" || extractText(chatReq.Messages[0].Content) != "You are concise." {
		t.Fatalf("first message = %+v", chatReq.Messages[0])
	}
	if chatReq.Messages[1].Role != "user" || extractText(chatReq.Messages[1].Content) != "hello" {
		t.Fatalf("second message = %+v", chatReq.Messages[1])
	}
	if extractResponseFormat(chatReq.ResponseFormat) != "json_object" {
		t.Fatalf("response format = %#v", chatReq.ResponseFormat)
	}
}

func TestResponsesRequestStringInput(t *testing.T) {
	chatReq, err := responsesRequestToChatRequest(openAIResponsesRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("responsesRequestToChatRequest() error = %v", err)
	}
	if len(chatReq.Messages) != 1 {
		t.Fatalf("message count = %d", len(chatReq.Messages))
	}
	if chatReq.Messages[0].Role != "user" || extractText(chatReq.Messages[0].Content) != "hello" {
		t.Fatalf("message = %+v", chatReq.Messages[0])
	}
}

func TestResponsesRequestSingleObjectPreservesRole(t *testing.T) {
	chatReq, err := responsesRequestToChatRequest(openAIResponsesRequest{Input: map[string]any{
		"role":    "assistant",
		"content": []any{map[string]any{"type": "output_text", "text": "hello"}},
	}})
	if err != nil {
		t.Fatalf("responsesRequestToChatRequest() error = %v", err)
	}
	if len(chatReq.Messages) != 1 {
		t.Fatalf("message count = %d", len(chatReq.Messages))
	}
	if chatReq.Messages[0].Role != "assistant" || extractText(chatReq.Messages[0].Content) != "hello" {
		t.Fatalf("message = %+v", chatReq.Messages[0])
	}
}

func TestNormalizeAnthropicRequestMapsThinkingToReasoningEffort(t *testing.T) {
	req := anthropicRequest{
		Model:     "Qwen3.6-Plus",
		MaxTokens: 256,
		Thinking: map[string]any{
			"type":          "enabled",
			"budget_tokens": 2048,
		},
		Messages: []rawMessage{
			{Role: "user", Content: "请先思考再回答"},
		},
	}

	normalized, err := normalizeAnthropicRequest(req)
	if err != nil {
		t.Fatalf("normalizeAnthropicRequest() error = %v", err)
	}
	if normalized.ReasoningEffort != "medium" {
		t.Fatalf("reasoning effort = %q", normalized.ReasoningEffort)
	}
}

func TestNormalizeAnthropicRequestAdaptiveThinkingEnablesReasoning(t *testing.T) {
	req := anthropicRequest{
		Model:     "Qwen3-Thinking",
		MaxTokens: 256,
		Thinking: map[string]any{
			"type": "adaptive",
		},
		Messages: []rawMessage{
			{Role: "user", Content: "请先思考再回答"},
		},
	}

	normalized, err := normalizeAnthropicRequest(req)
	if err != nil {
		t.Fatalf("normalizeAnthropicRequest() error = %v", err)
	}
	if normalized.ReasoningEffort != "medium" {
		t.Fatalf("reasoning effort = %q", normalized.ReasoningEffort)
	}
}

func TestOpenAIResponsesMethodNotAllowed(t *testing.T) {
	server := NewServer("", service.New(service.Config{
		Model:   "Qwen3-Coder",
		Timeout: time.Second,
	}))

	req := httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	rec := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestWriteOpenAIResponseStreamCompletedToolOnlyEmitsFunctionCallLifecycle(t *testing.T) {
	rec := httptest.NewRecorder()
	emitter := newOpenAIResponseStreamEmitter(rec, rec, "resp_1")
	result := &service.ChatResult{
		Model: "kmodel",
		ToolCalls: []toolemulation.ToolCall{{
			ID:        "call_1",
			Name:      "read_file",
			Arguments: map[string]any{"file_path": "go.mod"},
		}},
	}

	writeOpenAIResponseStreamCompleted(emitter, "resp_1", 123, "kmodel", result, "msg_1", false, false)

	body := rec.Body.String()
	if strings.Contains(body, "\"type\":\"message\"") {
		t.Fatalf("unexpected empty message lifecycle in tool-only response: %s", body)
	}
	if !strings.Contains(body, "\"type\":\"response.output_item.added\"") {
		t.Fatalf("missing function call added event: %s", body)
	}
	if !strings.Contains(body, "\"type\":\"response.function_call_arguments.delta\"") {
		t.Fatalf("missing function call delta event: %s", body)
	}
	if !strings.Contains(body, "\"type\":\"response.function_call_arguments.done\"") {
		t.Fatalf("missing function call done event: %s", body)
	}
	if !strings.Contains(body, "\"type\":\"response.output_item.done\"") {
		t.Fatalf("missing function call done event: %s", body)
	}
	if !strings.Contains(body, "\"call_id\":\"call_1\"") {
		t.Fatalf("missing function call payload: %s", body)
	}
	for _, want := range []string{
		"\"sequence_number\":0",
		"\"response_id\":\"resp_1\"",
		"\"output_index\":0",
		"\"item_id\":\"call_1\"",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %s in body: %s", want, body)
		}
	}
}

func TestBuildOpenAIResponseBodyIncludesReasoningItem(t *testing.T) {
	result := &service.ChatResult{
		Model:       "kmodel",
		Text:        "final answer",
		ThoughtText: "reasoning summary",
	}
	body := buildOpenAIResponseBody("resp_1", 123, "kmodel", result, "msg_1", true)
	output, ok := body["output"].([]map[string]any)
	if !ok {
		t.Fatalf("output type = %T", body["output"])
	}
	if len(output) < 2 {
		t.Fatalf("output len = %d", len(output))
	}
	if output[0]["type"] != "reasoning" {
		t.Fatalf("first output item = %#v", output[0])
	}
	summary, ok := output[0]["summary"].([]map[string]any)
	if !ok || len(summary) != 1 || summary[0]["text"] != "reasoning summary" {
		t.Fatalf("reasoning summary = %#v", output[0]["summary"])
	}
}

func TestWriteOpenAIResponseReasoningEmitsLifecycle(t *testing.T) {
	rec := httptest.NewRecorder()
	emitter := newOpenAIResponseStreamEmitter(rec, rec, "resp_1")
	if err := writeOpenAIResponseReasoning(emitter, "rs_resp_1", 0, "reasoning summary"); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"\"type\":\"response.output_item.added\"",
		"\"type\":\"response.reasoning_summary_part.added\"",
		"\"type\":\"response.reasoning_summary_text.delta\"",
		"\"type\":\"response.reasoning_summary_text.done\"",
		"\"type\":\"response.reasoning_summary_part.done\"",
		"\"type\":\"response.output_item.done\"",
		"\"type\":\"reasoning\"",
		"reasoning summary",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %s in body: %s", want, body)
		}
	}
}

func TestShouldEmitThinkingHelpers(t *testing.T) {
	req := service.ChatRequest{ReasoningEffort: "medium"}
	result := &service.ChatResult{ThoughtText: "thought"}
	if !shouldEmitAnthropicThinking(req, result) {
		t.Fatal("expected anthropic thinking to emit")
	}
	if !shouldEmitResponsesReasoning(req, result) {
		t.Fatal("expected responses reasoning to emit")
	}
	if shouldEmitAnthropicThinking(service.ChatRequest{}, result) {
		t.Fatal("unexpected anthropic thinking without reasoning effort")
	}
	if shouldEmitResponsesReasoning(req, &service.ChatResult{}) {
		t.Fatal("unexpected responses reasoning without thought text")
	}
}

func TestNormalizeOpenAIRequestRejectsMissingUserAndAssistantMessages(t *testing.T) {
	req := openAIChatRequest{
		Model: "test-model",
		Messages: []rawMessage{
			{Role: "system", Content: "Only system"},
			{Role: "tool", Content: "ignored"},
		},
	}

	_, err := normalizeOpenAIRequest(req)
	if err == nil {
		t.Fatal("expected error for request without user or assistant messages")
	}
}

func TestNormalizeAnthropicRequestExtractsStructuredText(t *testing.T) {
	req := anthropicRequest{
		Model:  "test-model",
		System: []any{map[string]any{"type": "text", "text": "System prompt"}},
		Messages: []rawMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "text", "text": "Hello"},
				},
			},
			{
				Role: "assistant",
				Content: []any{
					map[string]any{"type": "text", "text": "Hi"},
				},
			},
			{
				Role: "metadata",
				Content: []any{
					map[string]any{"type": "text", "text": "ignored"},
				},
			},
		},
	}

	normalized, err := normalizeAnthropicRequest(req)
	if err != nil {
		t.Fatalf("normalizeAnthropicRequest() error = %v", err)
	}
	if normalized.Model != "test-model" {
		t.Fatalf("model = %q", normalized.Model)
	}
	if normalized.System != "System prompt" {
		t.Fatalf("system = %q", normalized.System)
	}
	if len(normalized.Messages) != 2 {
		t.Fatalf("message count = %d", len(normalized.Messages))
	}
	if normalized.Messages[0].Role != "user" || normalized.Messages[0].Text != "Hello" {
		t.Fatalf("first message = %+v", normalized.Messages[0])
	}
	if normalized.Messages[1].Role != "assistant" || normalized.Messages[1].Text != "Hi" {
		t.Fatalf("second message = %+v", normalized.Messages[1])
	}
}

func TestNormalizeAnthropicRequestRejectsEmptyMessages(t *testing.T) {
	req := anthropicRequest{
		Model: "test-model",
		Messages: []rawMessage{
			{Role: "user", Content: ""},
			{Role: "assistant", Content: nil},
		},
	}

	_, err := normalizeAnthropicRequest(req)
	if err == nil {
		t.Fatal("expected error for request without usable messages")
	}
}

func TestAnthropicHostedWebSearchCall(t *testing.T) {
	req := anthropicRequest{
		Model: "Kimi-K2.6",
		Tools: []any{
			map[string]any{
				"name": "web_search",
				"type": "web_search_20250305",
			},
		},
		ToolChoice: map[string]any{
			"type": "tool",
			"name": "web_search",
		},
		Messages: []rawMessage{{
			Role: "user",
			Content: []any{
				map[string]any{
					"type": "text",
					"text": "Perform a web search for the query: Hermes agent web UI documentation",
				},
			},
		}},
	}

	call, ok := anthropicHostedWebSearchCall(req)
	if !ok {
		t.Fatal("expected hosted web_search tool call")
	}
	if call.Name != "web_search" {
		t.Fatalf("tool name = %q", call.Name)
	}
	if call.Arguments["query"] != "Hermes agent web UI documentation" {
		t.Fatalf("query = %#v", call.Arguments["query"])
	}
	if !strings.HasPrefix(call.ID, "toolu_") {
		t.Fatalf("id = %q", call.ID)
	}
}

func TestAnthropicHostedWebSearchCallIgnoresRegularClientWebSearch(t *testing.T) {
	req := anthropicRequest{
		Tools: []any{
			map[string]any{
				"name": "web_search",
				"input_schema": map[string]any{
					"type": "object",
				},
			},
		},
		Messages: []rawMessage{{
			Role:    "user",
			Content: "Perform a web search for the query: Lingma",
		}},
	}

	if _, ok := anthropicHostedWebSearchCall(req); ok {
		t.Fatal("regular client web_search should stay in prompt tool emulation")
	}
}

func TestAnthropicHostedWebSearchCallIgnoresToolResultFollowup(t *testing.T) {
	req := anthropicRequest{
		Tools: []any{
			map[string]any{
				"name": "web_search",
				"type": "web_search_20250305",
			},
		},
		ToolChoice: map[string]any{
			"type": "tool",
			"name": "web_search",
		},
		Messages: []rawMessage{{
			Role: "user",
			Content: []any{
				map[string]any{
					"type":        "tool_result",
					"tool_use_id": "toolu_123",
					"content":     "result",
				},
			},
		}},
	}

	if _, ok := anthropicHostedWebSearchCall(req); ok {
		t.Fatal("hosted web_search should not short-circuit after a tool_result")
	}
}

func TestAnthropicCountTokensEndpoint(t *testing.T) {
	server := NewServer("", service.New(service.Config{
		Model:   "Qwen3-Coder",
		Timeout: time.Second,
	}))

	req := httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", strings.NewReader(`{
		"model":"kmodel",
		"max_tokens":128,
		"system":"You are concise.",
		"messages":[{"role":"user","content":"hello"}],
		"tools":[{"name":"read_file","input_schema":{"type":"object","properties":{"file_path":{"type":"string"}},"required":["file_path"]}}]
	}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["input_tokens"].(float64) <= 0 {
		t.Fatalf("input_tokens = %#v", body["input_tokens"])
	}
}

func TestDiscoveryCompatibilityEndpoints(t *testing.T) {
	server := NewServer("", service.New(service.Config{
		Model:   "Qwen3-Coder",
		Timeout: time.Second,
	}))

	cases := []string{
		"/version",
		"/props",
		"/v1/props",
	}
	for _, path := range cases {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		server.http.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body = %s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestToolStreamFilterStreamsNormalTextWithTools(t *testing.T) {
	filter := newToolStreamFilter(true)
	var chunks []string
	chunks = append(chunks, filter.Push(strings.Repeat("你", 120))...)
	chunks = append(chunks, filter.Push("后续内容")...)
	chunks = append(chunks, filter.Flush()...)
	out := strings.Join(chunks, "")
	if !strings.Contains(out, "后续内容") {
		t.Fatalf("streamed text = %q", out)
	}
}

func TestShouldAggregateToolStreamRequiresOptIn(t *testing.T) {
	t.Setenv("LINGMA_AGGREGATE_TOOL_STREAM", "")
	req := service.ChatRequest{Tools: []toolemulation.ToolDef{{Name: "Bash"}}}
	if shouldAggregateToolStream(req) {
		t.Fatal("tool streams should remain incremental by default")
	}

	t.Setenv("LINGMA_AGGREGATE_TOOL_STREAM", "1")
	if !shouldAggregateToolStream(req) {
		t.Fatal("explicit aggregate env should enable aggregate tool streams")
	}
}

func TestToolStreamFilterBuffersActionBlock(t *testing.T) {
	filter := newToolStreamFilter(true)
	var chunks []string
	chunks = append(chunks, filter.Push("```json ")...)
	chunks = append(chunks, filter.Push("action\n{\"tool\":\"Bash\",\"parameters\":{\"command\":\"pwd\"}}\n```")...)
	chunks = append(chunks, filter.Flush()...)
	if len(chunks) != 0 {
		t.Fatalf("unexpected leaked action chunks: %#v", chunks)
	}
}

func TestParseImageURLReadsLocalFileURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.jpg")
	data := []byte{0xff, 0xd8, 0xff, 0xd9}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}

	img := parseImageURL("file://" + path)
	if img == nil {
		t.Fatal("expected image")
	}
	if img.MediaType != "image/jpeg" {
		t.Fatalf("media type = %q", img.MediaType)
	}
	if img.Data != base64.StdEncoding.EncodeToString(data) {
		t.Fatalf("data = %q", img.Data)
	}
}

func TestParseImageURLReadsAbsoluteLocalPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.png")
	data := []byte{0x89, 0x50, 0x4e, 0x47}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}

	img := parseImageURL(path)
	if img == nil {
		t.Fatal("expected image")
	}
	if img.MediaType != "image/png" {
		t.Fatalf("media type = %q", img.MediaType)
	}
	if img.Data != base64.StdEncoding.EncodeToString(data) {
		t.Fatalf("data = %q", img.Data)
	}
}

func TestSanitizeRecordedBodyRedactsImagePayloads(t *testing.T) {
	raw := []byte(`{"messages":[{"content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + strings.Repeat("a", 8192) + `"}}]}]}`)
	got := sanitizeRecordedBody(raw)
	if strings.Contains(got, "data:image/png;base64") {
		t.Fatalf("image payload was not redacted: %s", got)
	}
	if !strings.Contains(got, "[image payload redacted") {
		t.Fatalf("missing redaction marker: %s", got)
	}
}

func TestToolStreamFilterPreservesDocumentationAtEverySplit(t *testing.T) {
	for _, text := range []string{
		strings.Repeat("项目功能总结。", 40) + "Action Block 解析 (` ```json action`)\n后续说明。",
		"字段 `{\"tool\"` 和 `{\"name\"` 都只是文本。",
		"文档：\n```json\n{\"name\":\"Alice\"}\n```\n完整结尾。",
		"文档：\n````markdown\n```json action\n{\"tool\":\"read\",\"parameters\":{}}\n```\n````\n完整结尾。",
		"> ```json action\n> 引用\n> ```\n完整结尾。",
		"{\"name\":\"Alice\"}",
	} {
		runes := []rune(text)
		for split := 0; split <= len(runes); split++ {
			filter := newToolStreamFilter(true)
			chunks := filter.Push(string(runes[:split]))
			chunks = append(chunks, filter.Push(string(runes[split:]))...)
			chunks = append(chunks, filter.Flush()...)
			if got := strings.Join(chunks, ""); got != text {
				t.Fatalf("split=%d lost text: got %q want %q", split, got, text)
			}
		}
		filter := newToolStreamFilter(true)
		var chunks []string
		for _, r := range runes {
			chunks = append(chunks, filter.Push(string(r))...)
		}
		chunks = append(chunks, filter.Flush()...)
		if got := strings.Join(chunks, ""); got != text {
			t.Fatalf("single rune chunks lost text: %q", got)
		}
	}
}

func TestToolStreamFilterStillWithholdsRealActionsAtEverySplit(t *testing.T) {
	for _, action := range []string{
		"```json action\n{\"tool\":\"read\",\"parameters\":{}}\n```",
		"```action\n{\"tool\":\"read\",\"parameters\":{}}\n```",
		"```json\n{\"tool\":\"read\",\"parameters\":{}}\n```",
		"{ \"function\": {\"name\":\"read\",\"arguments\":{}}}",
	} {
		for split := 0; split <= len(action); split++ {
			filter := newToolStreamFilter(true)
			out := append(filter.Push(action[:split]), filter.Push(action[split:])...)
			out = append(out, filter.Flush()...)
			if len(out) != 0 {
				t.Fatalf("action leaked at split=%d: %v", split, out)
			}
		}
	}
}

func TestNoneDoesNotEmitReasoning(t *testing.T) {
	req := service.ChatRequest{ReasoningEffort: "none"}
	result := &service.ChatResult{ThoughtText: "unexpected upstream thought"}
	if shouldEmitAnthropicThinking(req, result) || shouldEmitResponsesReasoning(req, result) || shouldEmitResponsesReasoning(req, nil) {
		t.Fatal("disabled reasoning emitted")
	}
}

func TestModelAliasesDiscoveryAndRequests(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Write([]byte(`{"chat":[{"key":"upstream-id","display_name":"Upstream","context_window":32768,"supports_vision":true,"enable":true},{"key":"untouched","display_name":"Other","enable":true}]}`))
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		// The remote transport stores the actual route in model_config.
		encoded, _ := json.Marshal(body)
		if !strings.Contains(string(encoded), "upstream-id") || strings.Contains(string(encoded), "public-name") {
			t.Errorf("incorrect upstream route: %s", encoded)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer upstream.Close()
	auth := filepath.Join(t.TempDir(), "auth.json")
	if err := remote.SaveCredentialFile(remote.Credential{CosyKey: "test", EncryptUserInfo: "test", UserID: "test", MachineID: "test"}, auth); err != nil {
		t.Fatal(err)
	}
	zero := 0
	svc := service.New(service.Config{Backend: service.BackendRemote, RemoteBaseURL: upstream.URL, RemoteAuthFile: auth, Model: "public-name", ModelAliases: map[string]string{"public-name": "upstream-id", "second-name": "upstream-id", "missing": "absent"}, RemoteRetryCount: &zero})
	defer svc.Close()
	server := NewServer("", svc)
	for _, path := range []string{"/models", "/v1/models", "/api/v1/models", "/api/tags"} {
		rec := httptest.NewRecorder()
		server.http.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "public-name") || !strings.Contains(rec.Body.String(), "second-name") || strings.Contains(rec.Body.String(), "upstream-id") || strings.Contains(rec.Body.String(), `"missing"`) {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, stream := range []bool{false, true} {
		for _, model := range []string{"public-name", "upstream-id", ""} {
			body, _ := json.Marshal(map[string]any{"model": model, "stream": stream, "messages": []any{map[string]any{"role": "user", "content": "synthetic test"}}})
			rec := httptest.NewRecorder()
			server.http.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body))))
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"model":"public-name"`) {
				t.Fatalf("stream=%v model=%s: %d %s", stream, model, rec.Code, rec.Body.String())
			}
			if !stream && strings.Contains(rec.Body.String(), "upstream-id") {
				t.Fatalf("raw model leaked: %s", rec.Body.String())
			}
		}
	}
}

func TestDefaultDisplayNameBeforeDiscovery(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Write([]byte(`{"chat":[{"key":"future-id","display_name":"Future Display","enable":true}]}`))
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		encoded, _ := json.Marshal(body)
		if !strings.Contains(string(encoded), "future-id") || strings.Contains(string(encoded), "Future Display") {
			t.Errorf("unexpected route: %s", encoded)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer upstream.Close()
	auth := filepath.Join(t.TempDir(), "auth.json")
	if err := remote.SaveCredentialFile(remote.Credential{CosyKey: "test", EncryptUserInfo: "test", UserID: "test", MachineID: "test"}, auth); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"} {
		for _, stream := range []bool{false, true} {
			svc := service.New(service.Config{Backend: service.BackendRemote, RemoteBaseURL: upstream.URL, RemoteAuthFile: auth, Model: "future-id"})
			server := NewServer("", svc)
			body, _ := json.Marshal(map[string]any{"model": "Future Display", "stream": stream, "max_tokens": 16, "input": "synthetic test", "messages": []any{map[string]any{"role": "user", "content": "synthetic test"}}})
			rec := httptest.NewRecorder()
			server.http.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body))))
			svc.Close()
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"model":"Future Display"`) || strings.Contains(rec.Body.String(), "future-id") {
				t.Fatalf("%s stream=%v: %d %s", path, stream, rec.Code, rec.Body.String())
			}
		}
	}
}
