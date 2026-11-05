package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lingma-ipc-proxy/internal/remote"
	"lingma-ipc-proxy/internal/toolemulation"
)

func TestRemoteImagesNeverRequireIPC(t *testing.T) {
	for _, mode := range []string{"image-only", "image-and-tool", "image-tool-repair"} {
		t.Run(mode, func(t *testing.T) {
			attempts := 0
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/algo/api/v2/model/list" {
					fmt.Fprint(w, `{"app":[{"key":"vision","display_name":"Vision","enable":true,"is_vl":true}]}`)
					return
				}
				attempts++
				var body struct {
					Images   []string `json:"image_urls"`
					Messages []struct {
						Content any `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if len(body.Images) != 1 || body.Images[0] != "data:image/png;base64,AAAA" {
					t.Error("image payload lost")
				}
				foundImage := false
				for _, message := range body.Messages {
					if parts, ok := message.Content.([]any); ok {
						for _, part := range parts {
							if item, ok := part.(map[string]any); ok && item["type"] == "image_url" {
								foundImage = true
							}
						}
					}
				}
				if !foundImage {
					t.Error("image missing from multimodal messages")
				}
				var chunk any
				if mode == "image-only" || (mode == "image-tool-repair" && attempts == 1) {
					chunk = map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "red square"}}}}
				} else if mode == "image-tool-repair" {
					chunk = map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "```json action\n{\"tool\":\"report_image\",\"parameters\":{\"description\":\"red square\"}}\n```"}}}}
				} else {
					chunk = map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call-image", "type": "function", "function": map[string]any{"name": "report_image", "arguments": `{"description":"red square"}`}}}}}}}
				}
				data, _ := json.Marshal(chunk)
				fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
			}))
			defer upstream.Close()
			auth := filepath.Join(t.TempDir(), "auth.json")
			if err := remote.SaveCredentialFile(remote.Credential{CosyKey: "synthetic-key", EncryptUserInfo: "synthetic-info", UserID: "user", MachineID: "machine"}, auth); err != nil {
				t.Fatal(err)
			}
			zero := 0
			svc := New(Config{Backend: BackendRemote, RemoteBaseURL: upstream.URL, RemoteAuthFile: auth, RemoteRetryCount: &zero, Pipe: `\\.\pipe\missing-image-test`, Timeout: time.Second})
			defer svc.Close()
			req := ChatRequest{Model: "vision", Messages: []ChatMessage{{Role: "user", Text: "Describe the image", Images: []Image{{MediaType: "image/png", Data: "AAAA"}}}}}
			if mode != "image-only" {
				req.Tools = []toolemulation.ToolDef{{Name: "report_image", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"description": map[string]any{"type": "string"}}, "required": []any{"description"}}}}
				req.ToolChoice = toolemulation.ToolChoice{Mode: "tool", Name: "report_image"}
			}
			result, err := svc.Generate(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "image-only" && result.Text != "red square" {
				t.Fatalf("image response: %+v", result)
			}
			if mode != "image-only" && (len(result.ToolCalls) != 1 || result.ToolCalls[0].Name != "report_image") {
				t.Fatalf("image tool response: %+v", result)
			}
			if mode == "image-tool-repair" && attempts != 2 {
				t.Fatalf("repair attempts=%d", attempts)
			}
			if svc.CapabilityProfile()["images"].Status != "native_remote" {
				t.Fatal("remote image capability still requires IPC")
			}
		})
	}
}

func TestVerify429AndQuotaCanUseConfiguredModelFallback(t *testing.T) {
	for _, err := range []*remote.UpstreamError{
		{StatusCode: 429}, {StatusCode: 429, QuotaExhausted: true}, {StatusCode: 503, QuotaExhausted: true},
	} {
		if !isRemoteFallbackError(err) {
			t.Fatalf("rate/quota error incorrectly blocks configured model fallback: %v", err)
		}
	}
	if !isRemoteFallbackError(&remote.UpstreamError{StatusCode: 503}) {
		t.Fatal("unrelated service-unavailable fallback disabled")
	}
}

func TestVerifyContextFallbackDoesNotDoubleCountCacheOrReplaceKnownZero(t *testing.T) {
	svc := New(Config{})
	svc.modelLimits = map[string]int{"example": 200000}
	result := &ChatResult{Model: "example", InputTokens: 1200, OutputTokens: 40, CachedTokens: 1000}
	svc.completeContextUsage(result)
	if result.UsedTokens != 1240 || result.LimitTokens != 200000 || !result.ContextUsageEstimated {
		t.Fatalf("invalid fallback occupancy: %+v", result)
	}
	result = &ChatResult{Model: "example", InputTokens: 1200, OutputTokens: 40, ContextUsageKnown: true}
	svc.completeContextUsage(result)
	if result.UsedTokens != 0 || result.ContextUsageEstimated {
		t.Fatalf("known upstream zero replaced: %+v", result)
	}
}

func TestIsRecoverableIPCError(t *testing.T) {
	cases := []error{
		errors.New("write websocket frame: write tcp 127.0.0.1:64954->127.0.0.1:36510: use of closed network connection"),
		errors.New("broken pipe"),
		errors.New("Lingma IPC notification stream closed"),
	}
	for _, err := range cases {
		if !isRecoverableIPCError(err) {
			t.Fatalf("expected recoverable error: %v", err)
		}
	}
}

func TestIsRecoverableIPCErrorIgnoresModelErrors(t *testing.T) {
	if isRecoverableIPCError(errors.New("timed out while waiting for Lingma IPC to finish responding")) {
		t.Fatal("timeout should not be treated as an immediate reconnect retry")
	}
}

func TestNewKeepsZeroTimeoutUnlimited(t *testing.T) {
	svc := New(Config{Timeout: 0})
	if svc.cfg.Timeout != 0 {
		t.Fatalf("timeout = %v, want 0", svc.cfg.Timeout)
	}
}

func TestContextWithOptionalTimeoutZeroDoesNotSetDeadline(t *testing.T) {
	ctx, cancel := contextWithOptionalTimeout(context.Background(), 0)
	defer cancel()
	if _, ok := ctx.Deadline(); ok {
		t.Fatal("zero timeout should not set a deadline")
	}
}

func TestContextWithOptionalTimeoutPositiveSetsDeadline(t *testing.T) {
	ctx, cancel := contextWithOptionalTimeout(context.Background(), time.Second)
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("positive timeout should set a deadline")
	}
}

func TestRemoteFallbackModelsNormalizeAndDedupe(t *testing.T) {
	svc := New(Config{
		Backend:              BackendRemote,
		RemoteFallbackModels: []string{"Kimi-K2.6", "kmodel", "MiniMax-M2.7"},
	})
	got := svc.remoteFallbackModels()
	want := []string{"kmodel", "mmodel"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("fallback models = %v, want %v", got, want)
	}
}

func TestShouldProbeRemoteModelForListOnlyKnownMissingAliases(t *testing.T) {
	if !shouldProbeRemoteModelForList("Kimi-K2.6") {
		t.Fatal("expected Kimi alias to be probed")
	}
	if !shouldProbeRemoteModelForList("MiniMax-M2.7") {
		t.Fatal("expected MiniMax alias to be probed")
	}
	if shouldProbeRemoteModelForList("dashscope_qwen3_coder") {
		t.Fatal("unexpected probe for normal list model")
	}
}

func TestRemoteModelDisplayNameForVerifiedFallbackAliases(t *testing.T) {
	cases := map[string]string{
		"kmodel":                "Kimi-K2.6",
		"mmodel":                "MiniMax-M2.7",
		"some-enterprise-model": "some-enterprise-model",
	}
	for input, want := range cases {
		if got := remoteModelDisplayName(input); got != want {
			t.Fatalf("remoteModelDisplayName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestDescribeIPCSetupErrorClarifiesClosedLingmaBackend(t *testing.T) {
	err := describeIPCSetupError("session setup", context.DeadlineExceeded)
	if err == nil {
		t.Fatal("expected wrapped error")
	}
	text := err.Error()
	if !strings.Contains(text, "session setup timed out") || !strings.Contains(text, "重新打开 Lingma App、QoderCN App") {
		t.Fatalf("unexpected error text: %s", text)
	}
}

func TestBuildLingmaPromptInjectsToolingWhenEmulationEnabled(t *testing.T) {
	req := ChatRequest{
		Messages: []ChatMessage{{Role: "user", Text: "查看项目结构"}},
		Tools: []toolemulation.ToolDef{{
			Name: "Bash",
			InputSchema: map[string]any{
				"properties": map[string]any{
					"command": map[string]any{"type": "string"},
				},
				"required": []any{"command"},
			},
		}},
		ToolChoice: toolemulation.ToolChoice{Mode: "auto"},
	}

	remotePrompt, err := buildLingmaPrompt(req, SessionModeFresh, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(remotePrompt, "```json action") || strings.Contains(remotePrompt, "DIRECT tool access") {
		t.Fatalf("remote prompt should not include tool emulation:\n%s", remotePrompt)
	}

	ipcPrompt, err := buildLingmaPrompt(req, SessionModeFresh, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ipcPrompt, "```json action") || !strings.Contains(ipcPrompt, "DIRECT tool access") {
		t.Fatalf("ipc prompt should include tool emulation:\n%s", ipcPrompt)
	}
}

func TestShouldEmulateRemoteToolsForToolRequests(t *testing.T) {
	req := ChatRequest{
		Messages: []ChatMessage{{Role: "user", Text: "查看项目结构"}},
		Tools:    []toolemulation.ToolDef{{Name: "Bash"}},
		ToolChoice: toolemulation.ToolChoice{
			Mode: "auto",
		},
	}
	if !shouldEmulateRemoteTools(req) {
		t.Fatal("remote tool requests should enable prompt tool emulation fallback")
	}

	req.ToolChoice = toolemulation.ToolChoice{Mode: "none"}
	if shouldEmulateRemoteTools(req) {
		t.Fatal("tool_choice none should disable remote prompt tool emulation")
	}
}

func TestRemoteMessagesForChatUsesPromptWhenToolEmulationEnabled(t *testing.T) {
	req := ChatRequest{
		System:   "original system",
		Messages: []ChatMessage{{Role: "user", Text: "查看项目结构"}},
		Tools:    []toolemulation.ToolDef{{Name: "Bash"}},
		ToolChoice: toolemulation.ToolChoice{
			Mode: "auto",
		},
	}

	messages := remoteMessagesForChat(req, "User: 查看项目结构\n\nDIRECT tool access\n\nAssistant:", true)
	if len(messages) != 1 {
		t.Fatalf("messages = %#v", messages)
	}
	if messages[0].Role != "user" || !strings.Contains(messages[0].Content, "DIRECT tool access") {
		t.Fatalf("expected emulated prompt message, got %#v", messages)
	}

	plain := remoteMessagesForChat(req, "ignored", false)
	if len(plain) != 2 || plain[0].Role != "system" || !strings.Contains(plain[0].Content, "original system") || !strings.Contains(plain[0].Content, "native function calls") || plain[1].Content != "查看项目结构" {
		t.Fatalf("expected structured messages without emulation, got %#v", plain)
	}
}

func TestBuildLingmaPromptIncludesReasoningHintOnlyWhenRequested(t *testing.T) {
	req := ChatRequest{
		Messages:        []ChatMessage{{Role: "user", Text: "解释这个函数"}},
		ReasoningEffort: "high",
	}
	prompt, err := buildLingmaPrompt(req, SessionModeFresh, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Reasoning mode is enabled") {
		t.Fatalf("prompt should include reasoning hint:\n%s", prompt)
	}

	plainPrompt, err := buildLingmaPrompt(ChatRequest{
		Messages: []ChatMessage{{Role: "user", Text: "解释这个函数"}},
	}, SessionModeFresh, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plainPrompt, "Reasoning mode is enabled") {
		t.Fatalf("plain prompt should not include reasoning hint:\n%s", plainPrompt)
	}
}

func TestShouldRetryRemoteNativeToolForContinuationText(t *testing.T) {
	req := ChatRequest{
		Tools: []toolemulation.ToolDef{{Name: "Bash"}},
		ToolChoice: toolemulation.ToolChoice{
			Mode: "auto",
		},
	}
	if !shouldRetryRemoteNativeTool(req, "让我查看一下项目的整体结构，特别是源代码目录：") {
		t.Fatal("expected continuation text to trigger native tool retry")
	}
	if shouldRetryRemoteNativeTool(req, "这是一个 uni-app 项目，核心目录是 src。") {
		t.Fatal("substantive answer should not trigger retry")
	}
	req.ToolChoice = toolemulation.ToolChoice{Mode: "none"}
	if shouldRetryRemoteNativeTool(req, "让我查看一下：") {
		t.Fatal("tool_choice none should not trigger retry")
	}
}

func TestBuildLingmaPromptKeepsToolResultsForIPC(t *testing.T) {
	req := ChatRequest{
		Messages: []ChatMessage{
			{Role: "user", Text: "查看项目"},
			{Role: "assistant", ToolCalls: []toolemulation.ToolCall{{ID: "call_1", Name: "Bash", Arguments: map[string]any{"command": "pwd"}}}},
			{Role: "tool", ToolCallID: "call_1", Text: "/tmp/project"},
		},
		Tools:      []toolemulation.ToolDef{{Name: "Bash"}},
		ToolChoice: toolemulation.ToolChoice{Mode: "auto"},
	}
	prompt, err := buildLingmaPrompt(req, SessionModeFresh, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Tool result for call_1") || !strings.Contains(prompt, "/tmp/project") {
		t.Fatalf("ipc prompt should include tool result:\n%s", prompt)
	}
	if strings.Contains(prompt, "Assistant used tool") {
		t.Fatalf("ipc prompt should not include textualized assistant tool calls:\n%s", prompt)
	}
}

func TestRemoteImagesFromRequest(t *testing.T) {
	req := ChatRequest{Messages: []ChatMessage{{Role: "user", Text: "see", Images: []Image{{MediaType: "image/png", Data: "AAAA"}}}}}
	images := remoteImagesFromRequest(req)
	if len(images) != 1 {
		t.Fatalf("images = %#v", images)
	}
	if images[0].MediaType != "image/png" || images[0].Data != "AAAA" {
		t.Fatalf("unexpected image = %#v", images[0])
	}
}

func TestRequestHasImages(t *testing.T) {
	if requestHasImages(ChatRequest{Messages: []ChatMessage{{Role: "user", Text: "plain"}}}) {
		t.Fatal("plain request should not have images")
	}
	if !requestHasImages(ChatRequest{Messages: []ChatMessage{{Role: "user", Images: []Image{{URL: "file:///tmp/a.png"}}}}}) {
		t.Fatal("image URL request should have images")
	}
}

func TestRequestForImageContextUsesLatestImageTurnOnly(t *testing.T) {
	req := ChatRequest{
		System: "old system",
		Messages: []ChatMessage{
			{Role: "user", Text: "旧问题"},
			{Role: "assistant", Text: "旧回答"},
			{Role: "user", Text: "[Image #1] 这个图片是什么?", Images: []Image{{MediaType: "image/png", Data: "AAAA"}}},
		},
		Tools: []toolemulation.ToolDef{{
			Name: "Bash",
			InputSchema: map[string]any{
				"required": []any{"command"},
			},
		}},
		ToolChoice: toolemulation.ToolChoice{Mode: "auto"},
	}

	out := requestForImageContext(req)
	if out.System != "" {
		t.Fatalf("system = %q, want empty", out.System)
	}
	if len(out.Tools) != 0 || out.ToolChoice.Mode != "none" {
		t.Fatalf("tools should be disabled: tools=%#v choice=%#v", out.Tools, out.ToolChoice)
	}
	if len(out.Messages) != 1 {
		t.Fatalf("messages = %#v, want one compact image turn", out.Messages)
	}
	message := out.Messages[0]
	if message.Role != "user" || len(message.Images) != 1 || message.Images[0].Data != "AAAA" {
		t.Fatalf("unexpected image message = %#v", message)
	}
	if strings.Contains(message.Text, "旧问题") || !strings.Contains(message.Text, "忽略更早的对话历史") {
		t.Fatalf("unexpected compact prompt = %q", message.Text)
	}
}

func TestRequestForImageContextUsesShortSystemPromptForImageOnlyUser(t *testing.T) {
	req := ChatRequest{
		System:   "这张图片是什么？只用两句话回答。",
		Messages: []ChatMessage{{Role: "user", Images: []Image{{MediaType: "image/jpeg", Data: "AAAA"}}}},
	}

	out := requestForImageContext(req)
	if len(out.Messages) != 1 {
		t.Fatalf("messages = %#v, want one compact image turn", out.Messages)
	}
	message := out.Messages[0]
	if message.Role != "user" || len(message.Images) != 1 {
		t.Fatalf("unexpected image message = %#v", message)
	}
	if !strings.Contains(message.Text, "这张图片是什么") {
		t.Fatalf("compact prompt should include short system prompt, got %q", message.Text)
	}
}

func TestBuildLingmaPromptUsesImageFallbackForImageOnlyUser(t *testing.T) {
	req := ChatRequest{
		System:   "这张图片是什么？只用两句话回答。",
		Messages: []ChatMessage{{Role: "user", Images: []Image{{URL: "file:///tmp/a.jpg"}}}},
	}

	prompt, err := buildLingmaPrompt(req, SessionModeFresh, false)
	if err != nil {
		t.Fatalf("buildLingmaPrompt returned error: %v", err)
	}
	if !strings.Contains(prompt, "这张图片是什么") {
		t.Fatalf("prompt should include image fallback question, got %q", prompt)
	}
}

func TestExtractLastUserImagesFindsPreviousImageTurn(t *testing.T) {
	images := extractLastUserImages([]ChatMessage{
		{Role: "user", Text: "看这张图", Images: []Image{{URL: "file:///tmp/a.png"}}},
		{Role: "assistant", Text: "这是一张图片"},
		{Role: "user", Text: "继续基于上图分析"},
	})
	if len(images) != 1 || images[0].URL != "file:///tmp/a.png" {
		t.Fatalf("images = %#v", images)
	}
}

func TestRequestWithImageContextRemovesImagesAndAppendsContext(t *testing.T) {
	req := ChatRequest{
		Messages: []ChatMessage{
			{Role: "user", Text: "看图", Images: []Image{{URL: "file:///tmp/a.png"}}},
			{Role: "assistant", Text: "好的"},
			{Role: "user", Text: "继续分析"},
		},
	}
	out := requestWithImageContext(req, "海边礁石和海浪")
	for _, message := range out.Messages {
		if len(message.Images) > 0 {
			t.Fatalf("images should be removed: %#v", out.Messages)
		}
	}
	if !strings.Contains(out.Messages[2].Text, "[图片上下文]") || !strings.Contains(out.Messages[2].Text, "海边礁石和海浪") {
		t.Fatalf("latest user message missing image context: %#v", out.Messages[2])
	}
}

func TestBuildLingmaPromptInjectsToolingForImageContextRemoteFallback(t *testing.T) {
	req := ChatRequest{
		Messages: []ChatMessage{
			{Role: "user", Text: "这张图是什么", Images: []Image{{URL: "file:///tmp/a.png"}}},
		},
		Tools: []toolemulation.ToolDef{{
			Name: "exec_command",
			InputSchema: map[string]any{
				"properties": map[string]any{
					"cmd": map[string]any{"type": "string"},
				},
				"required": []any{"cmd"},
			},
		}},
		ToolChoice: toolemulation.ToolChoice{Mode: "auto"},
	}

	withContext := requestWithImageContext(req, "黑色礁石与海浪")
	prompt, err := buildLingmaPrompt(withContext, SessionModeFresh, true)
	if err != nil {
		t.Fatalf("buildLingmaPrompt returned error: %v", err)
	}
	if !strings.Contains(prompt, "[图片上下文]") {
		t.Fatalf("prompt should include image context, got %q", prompt)
	}
	if !strings.Contains(prompt, "DIRECT tool access") || !strings.Contains(prompt, "```json action") {
		t.Fatalf("image-context remote fallback prompt should include tool emulation, got %q", prompt)
	}
}

func TestToolSyntaxDocumentationIsNotAnAction(t *testing.T) {
	for _, text := range []string{
		"Action Block 解析 (` ```json action`)，这是格式说明。",
		"错误检测包含 `{\"tool\"` 和 `{\"name\"`。后续说明必须保留。",
		"JSON 示例：\n```json\n{\"name\":\"Alice\",\"description\":\"tool parameters\"}\n```\n结束。",
		"{\"name\":\"Alice\"}",
		"外层文档：\n````markdown\n```json action\n{\"tool\":\"read\",\"parameters\":{}}\n```\n````\n结束。",
		"> ```json action\n> {\"tool\":\"read\",\"parameters\":{}}\n> ```",
	} {
		t.Run(text, func(t *testing.T) {
			result := &remote.ChatResult{Text: text}
			err := normalizeRemoteToolResult(ChatRequest{Tools: []toolemulation.ToolDef{{Name: "read"}}, ToolChoice: toolemulation.ToolChoice{Mode: "auto"}}, result)
			if err != nil || len(result.ToolCalls) != 0 || result.Text != text {
				t.Fatalf("documentation changed: error=%v calls=%v text=%q", err, result.ToolCalls, result.Text)
			}
		})
	}
}

func TestToolSyntaxStillRejectsInvalidActions(t *testing.T) {
	for _, text := range []string{
		"```json action\n{bad json}\n```",
		"```action\n{\"tool\":\"unknown\",\"parameters\":{}}\n```",
		"```json\n{\"tool\":\"unknown\",\"parameters\":{}}\n```",
		"{\"tool\":\"unknown\",\"parameters\":{}}",
	} {
		result := &remote.ChatResult{Text: text}
		if err := normalizeRemoteToolResult(ChatRequest{Tools: []toolemulation.ToolDef{{Name: "read"}}}, result); err == nil {
			t.Fatalf("invalid action accepted: %s", text)
		}
	}
}

func TestNoneDoesNotEnableReasoningPrompt(t *testing.T) {
	if hint := reasoningSystemHint("none"); hint != "" {
		t.Fatalf("disabled reasoning hint: %q", hint)
	}
}

func TestAliasCatalogueMetadataAndIPC(t *testing.T) {
	svc := New(Config{ModelAliases: map[string]string{"friendly": "internal", "z-fallback": "fallback"}})
	defer svc.Close()
	svc.modelMap = map[string]string{"original": "internal"}
	svc.modelLimits = map[string]int{}
	models, err := svc.mapModelCatalogue([]Model{{ID: "original", InternalID: "internal", SupportsVision: true, ContextWindow: 12345, ThinkingConfig: map[string]any{"enable": true}}})
	if err != nil || len(models) != 1 || models[0].ID != "friendly" || !models[0].SupportsVision || models[0].ThinkingConfig == nil || svc.modelLimits["friendly"] != 12345 {
		t.Fatalf("metadata: %#v %v", models, err)
	}
	if got := svc.resolveInternalModelID("friendly"); got != "internal" {
		t.Fatal(got)
	}
	if got := svc.publicModelName("fallback", "friendly"); got != "z-fallback" {
		t.Fatal(got)
	}
	if _, err := svc.mapModelCatalogue([]Model{{ID: "friendly"}}); err == nil {
		t.Fatal("alias collision accepted")
	}
}
