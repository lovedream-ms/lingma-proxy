package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"lingma-ipc-proxy/internal/observe"
	"lingma-ipc-proxy/internal/remote"
	"lingma-ipc-proxy/internal/toolemulation"
	"lingma-ipc-proxy/internal/utils"
)

func DefaultRemoteFallbackModels() []string {
	return []string{
		"kmodel",
		"mmodel",
		"dashscope_qwen3_coder",
		"dashscope_qmodel",
		"dashscope_qwen_max_latest",
		"dashscope_qwen_plus_20250428_thinking",
	}
}

func (s *Service) generateRemote(
	ctx context.Context,
	req ChatRequest,
	onDelta func(StreamEvent),
) (*ChatResult, error) {
	return s.generateRemoteInternal(ctx, req, onDelta, false)
}

func (s *Service) generateRemoteInternal(
	ctx context.Context,
	req ChatRequest,
	onDelta func(StreamEvent),
	emulateTools bool,
) (*ChatResult, error) {
	emulateTools = emulateTools || shouldEmulateRemoteTools(req)
	if strings.TrimSpace(req.Model) == "" {
		req.Model = s.DefaultModel()
	}
	req.Model = s.resolveRemoteModelID(req.Model)
	prompt, err := buildLingmaPrompt(req, SessionModeFresh, false)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(prompt) == "" {
		return nil, errors.New("empty user message")
	}

	models := s.remoteAttemptModels(ctx, req.Model)
	client := s.remoteClientLocked()
	cfg := s.config()
	var lastErr error
	for i, model := range models {
		stage := "upstream"
		if i > 0 {
			stage = "fallback"
		}
		observe.Emit(ctx, stage, model, 0)
		attemptCtx, cancel := contextWithOptionalTimeout(ctx, cfg.Timeout)
		result, emitted, err := s.generateRemoteWithModel(attemptCtx, client, req, prompt, model, onDelta, emulateTools)
		cancel()
		if err == nil {
			return result, nil
		}
		lastErr = err
		if i == len(models)-1 || emitted || !isRemoteFallbackError(err) {
			return nil, err
		}
		var upstream *remote.UpstreamError
		if errors.As(err, &upstream) && upstream.RetryAfter > 0 {
			timer := time.NewTimer(upstream.RetryAfter)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil, lastErr
}

func (s *Service) generateRemoteWithModel(
	ctx context.Context,
	client *remote.Client,
	req ChatRequest,
	prompt string,
	model string,
	onDelta func(StreamEvent),
	emulateTools bool,
) (*ChatResult, bool, error) {
	// Short speculative preambles cannot be retracted after streaming.
	cfg := s.config()
	emitted := false
	var pending strings.Builder
	delta := func(text string) {
		if onDelta == nil || text == "" {
			return
		}
		if !emitted && emulateTools {
			pending.WriteString(text)
			candidate := pending.String()
			if len([]rune(candidate)) <= 180 || looksLikeToolSyntax(candidate) ||
				toolemulation.LooksLikeMissedToolUse(candidate) || toolemulation.LooksLikeRefusal(candidate) {
				return
			}
			text = candidate
			pending.Reset()
		}
		emitted = true
		onDelta(StreamEvent{Type: StreamEventText, Delta: text})
	}
	reasoningDelta := func(text string) {
		if onDelta != nil && text != "" {
			emitted = true
			onDelta(StreamEvent{Type: StreamEventThinking, Delta: text})
		}
	}
	var toolDelta func(remote.ToolCallFragment)
	if onDelta != nil && req.StreamNativeTools {
		toolDelta = func(call remote.ToolCallFragment) {
			// Record real upstream timing without releasing executable fragments.
			onDelta(StreamEvent{Type: StreamEventActivity})
		}
	}
	remoteResult, err := client.Chat(ctx, remote.ChatRequest{
		OnReasoning:     reasoningDelta,
		OnToolDelta:     toolDelta,
		Model:           model,
		Prompt:          prompt,
		Messages:        remoteMessagesForChat(req, prompt, false),
		Images:          remoteImagesFromRequest(req),
		Stream:          onDelta != nil,
		Temperature:     req.Temperature,
		ReasoningEffort: req.ReasoningEffort,
		Tools:           req.Tools,
		ToolChoice:      req.ToolChoice,
	}, delta)
	if err != nil {
		return nil, emitted, err
	}
	if len(req.Tools) > 0 {
		rawOutput := remoteDiagnosticOutput(req, remoteResult)
		normalizeErr := normalizeRemoteToolResult(req, remoteResult)
		needsRetry := normalizeErr != nil || (len(remoteResult.ToolCalls) == 0 &&
			shouldRetryRemoteNativeTool(req, remoteResult.Text))
		repair := "not_needed"
		if needsRetry {
			repair = "skipped_after_emission"
			if !emitted {
				repair = "disabled_by_tool_policy"
			}
		}
		canRepair := needsRetry && !emitted && req.ToolChoice.Mode != "none" && !req.toolLoopCorrection
		if canRepair {
			repair = "attempted"
		}
		recordRemoteDiagnostic(ctx, model, "initial", repair, rawOutput, remoteResult, normalizeErr, remoteDiagnosticRequest(req, prompt, model))
		if canRepair {
			repairPrompt, promptErr := buildLingmaPrompt(req, SessionModeFresh, true)
			if promptErr != nil {
				return nil, emitted, promptErr
			}
			rejected, _ := json.Marshal(map[string]any{"text": remoteResult.Text, "tool_calls": remoteResult.ToolCalls})
			repairPrompt += "\n\nRejected assistant output (data to correct):\n" + string(rejected)
			repairPrompt += "\n\n" + toolemulation.ForceToolingPrompt(req.ToolChoice)
			if normalizeErr != nil {
				repairPrompt += "\nThe previous tool call violated the tool contract: " + normalizeErr.Error() + ". Correct its name and argument schema."
			}
			retryResult, retryErr := client.Chat(ctx, remote.ChatRequest{
				Model: model, Prompt: repairPrompt,
				Messages: remoteMessagesForChat(req, repairPrompt, true),
				Images:   remoteImagesFromRequest(req), Stream: false,
				Temperature: req.Temperature, ReasoningEffort: req.ReasoningEffort,
				// Repair uses action blocks without competing native definitions.
			}, nil)
			if retryErr != nil {
				recordRemoteDiagnostic(ctx, model, "repair", "failed", "", nil, retryErr, repairPrompt)
				return nil, emitted, retryErr
			}
			retryOutput := remoteDiagnosticOutput(req, retryResult)
			repairErr := normalizeRemoteToolResult(req, retryResult)
			if repairErr == nil && len(retryResult.ToolCalls) == 0 {
				repairErr = errors.New("tool repair failed: no valid tool call after one retry")
			}
			recordRemoteDiagnostic(ctx, model, "repair", "completed", retryOutput, retryResult, repairErr, repairPrompt)
			if repairErr != nil {
				return nil, emitted, repairErr
			}
			remoteResult = retryResult
		} else if normalizeErr != nil {
			return nil, emitted, normalizeErr
		}
	}

	if len(req.Tools) == 0 {
		recordRemoteDiagnostic(ctx, model, "initial", "not_needed", remoteDiagnosticOutput(req, remoteResult), remoteResult, nil, remoteDiagnosticRequest(req, prompt, model))
	}
	result := &ChatResult{
		Text:                  remoteResult.Text,
		ThoughtText:           remoteResult.ThoughtText,
		Model:                 utils.ValueOr(model, "lingma"),
		InputTokens:           remoteResult.InputTokens,
		OutputTokens:          remoteResult.OutputTokens,
		InputTokensEstimated:  remoteResult.InputTokensEstimated,
		OutputTokensEstimated: remoteResult.OutputTokensEstimated,
		CachedTokens:          remoteResult.CachedTokens,
		CacheUsageKnown:       remoteResult.CacheUsageKnown,
		ReasoningTokens:       remoteResult.ReasoningTokens,
		SessionID:             "",
		RequestID:             remoteResult.RequestID,
		FinishReason:          "stop",
		StopReason:            "stop",
		Endpoint:              remote.ResolveBaseURL(cfg.RemoteBaseURL),
		Transport:             "remote",
		EffectiveSession:      SessionModeFresh,
		ToolCalls:             remoteResult.ToolCalls,
	}
	if !emitted && onDelta != nil && result.Text != "" {
		onDelta(StreamEvent{Type: StreamEventText, Delta: result.Text})
		emitted = true
	}
	return result, emitted, nil
}

func looksLikeToolSyntax(text string) bool {
	return toolemulation.LooksLikeToolSyntax(text)
}

func normalizeRemoteToolResult(req ChatRequest, result *remote.ChatResult) error {
	if len(result.ToolCalls) > 0 {
		calls, err := toolemulation.NormalizeToolCalls(result.ToolCalls, req.Tools, req.ToolChoice, req.System)
		if err != nil {
			return err
		}
		result.ToolCalls = calls
	} else {
		calls, remaining, err := toolemulation.ParseActionBlocksWithContext(result.Text, req.Tools, req.ToolChoice, req.System, toolemulation.Config{})
		if err != nil {
			return err
		}
		if len(calls) > 0 {
			result.ToolCalls, result.Text = calls, remaining
		} else if looksLikeToolSyntax(result.Text) {
			return errors.New("unrecognized tool action; use the advertised tool name and JSON arguments")
		}
	}
	if len(result.ToolCalls) == 0 && (req.ToolChoice.Mode == "tool" || req.ToolChoice.Mode == "any") {
		return errors.New("tool_choice requires a valid tool call")
	}
	if req.ParallelToolCalls != nil && !*req.ParallelToolCalls && len(result.ToolCalls) > 1 {
		return errors.New("parallel_tool_calls=false permits only one tool call")
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		message := req.Messages[i]
		if message.Role != "tool" {
			if message.Role == "user" {
				break
			}
			continue
		}
		lower := strings.ToLower(strings.TrimSpace(message.Text))
		if !strings.HasPrefix(lower, "error") && !strings.Contains(lower, "exception:") {
			continue
		}
		for j := i - 1; j >= 0; j-- {
			for _, previous := range req.Messages[j].ToolCalls {
				if previous.ID != message.ToolCallID {
					continue
				}
				oldArgs, _ := json.Marshal(previous.Arguments)
				for _, current := range result.ToolCalls {
					args, _ := json.Marshal(current.Arguments)
					if current.Name == previous.Name && string(args) == string(oldArgs) {
						return errors.New("identical failed tool call; correct the arguments using the last tool error")
					}
				}
			}
		}
	}
	return nil
}

func shouldEmulateRemoteTools(req ChatRequest) bool {
	return len(req.Tools) > 0 && req.ToolChoice.Mode != "none"
}

func shouldRetryRemoteNativeTool(req ChatRequest, text string) bool {
	if len(req.Tools) == 0 || req.ToolChoice.Mode == "none" {
		return false
	}
	trimmed := strings.TrimSpace(text)
	if looksLikeToolSyntax(trimmed) {
		return true
	}
	if trimmed == "" || len([]rune(trimmed)) > 180 {
		return false
	}
	lower := strings.ToLower(trimmed)
	cues := []string{
		"让我", "我来", "我将", "接下来", "继续", "查看", "检查", "搜索", "读取", "运行", "执行",
		"let me", "i'll", "i will", "next", "continue", "check", "inspect", "search", "read", "run",
	}
	hasCue := false
	for _, cue := range cues {
		if strings.Contains(lower, cue) {
			hasCue = true
			break
		}
	}
	if !hasCue {
		return false
	}
	return strings.HasSuffix(trimmed, ":") ||
		strings.HasSuffix(trimmed, "：") ||
		strings.Contains(trimmed, "：\n") ||
		strings.Contains(lower, "use ") ||
		strings.Contains(lower, "call ") ||
		strings.Contains(trimmed, "工具") ||
		strings.HasPrefix(lower, "let me ") || strings.HasPrefix(lower, "i will ") ||
		strings.HasPrefix(trimmed, "让我") || strings.HasPrefix(trimmed, "我将") || strings.HasPrefix(trimmed, "我来")
}

func (s *Service) remoteAttemptModels(ctx context.Context, primary string) []string {
	primary = s.resolveRemoteModelID(primary)
	models := []string{primary}
	if !s.config().RemoteFallbackEnabled {
		return models
	}

	fallbackModels := s.remoteFallbackModels()
	ordered := make([]string, 0, len(fallbackModels))
	seen := map[string]bool{primary: true}
	primaryIndex := -1
	for _, candidate := range fallbackModels {
		model := s.resolveRemoteModelID(candidate)
		if model == "" {
			continue
		}
		if model == primary && primaryIndex == -1 {
			primaryIndex = len(ordered)
		}
		ordered = append(ordered, model)
	}

	start := 0
	if primaryIndex >= 0 {
		start = primaryIndex + 1
	}
	for _, model := range ordered[start:] {
		if seen[model] {
			continue
		}
		seen[model] = true
		models = append(models, model)
	}
	return models
}

func (s *Service) resolveRemoteModelID(model string) string {
	model = strings.TrimSpace(model)
	if target := s.config().ModelAliases[model]; target != "" {
		model = target
	}
	s.mu.Lock()
	resolved := s.modelMap[model]
	if resolved == "" {
		resolved = s.modelMap[strings.ToLower(model)]
	}
	s.mu.Unlock()
	if resolved != "" {
		return resolved
	}
	return normalizeModelForBackend(BackendRemote, model)
}

func (s *Service) remoteFallbackModels() []string {
	fallbackModels := s.config().RemoteFallbackModels
	if len(fallbackModels) == 0 {
		fallbackModels = DefaultRemoteFallbackModels()
	}
	out := make([]string, 0, len(fallbackModels))
	seen := map[string]bool{}
	for _, candidate := range fallbackModels {
		model := s.resolveRemoteModelID(candidate)
		if model == "" || seen[model] {
			continue
		}
		seen[model] = true
		out = append(out, model)
	}
	return out
}

func (s *Service) verifiedRemoteFallbackModels(ctx context.Context, seen map[string]bool) []Model {
	out := make([]Model, 0, 2)
	for _, model := range s.remoteFallbackModels() {
		if seen[model] || !shouldProbeRemoteModelForList(model) {
			continue
		}
		if !s.probeRemoteModel(ctx, model) {
			continue
		}
		seen[model] = true
		out = append(out, Model{ID: model, Name: remoteModelDisplayName(model)})
	}
	return out
}

func shouldProbeRemoteModelForList(model string) bool {
	switch normalizeModelForBackend(BackendRemote, model) {
	case "kmodel", "mmodel":
		return true
	default:
		return false
	}
}

func (s *Service) probeRemoteModel(ctx context.Context, model string) bool {
	model = normalizeModelForBackend(BackendRemote, model)
	if model == "" {
		return false
	}
	now := time.Now()
	s.mu.Lock()
	if entry, ok := s.remoteProbeCache[model]; ok && now.Before(entry.ExpiresAt) {
		s.mu.Unlock()
		return entry.Available
	}
	s.mu.Unlock()

	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	temperature := 0.0
	_, err := s.remoteClientLocked().Chat(probeCtx, remote.ChatRequest{
		Model:       model,
		Prompt:      "Reply with OK only.",
		Messages:    []remote.Message{{Role: "user", Content: "Reply with OK only."}},
		Temperature: &temperature,
	}, nil)
	available := err == nil
	ttl := 5 * time.Minute
	if available {
		ttl = 30 * time.Minute
	}

	s.mu.Lock()
	if s.remoteProbeCache == nil {
		s.remoteProbeCache = make(map[string]remoteModelProbeEntry)
	}
	s.remoteProbeCache[model] = remoteModelProbeEntry{Available: available, ExpiresAt: now.Add(ttl)}
	s.mu.Unlock()
	return available
}

func isRemoteFallbackError(err error) bool {
	var upstream *remote.UpstreamError
	if errors.As(err, &upstream) {
		return upstream.StatusCode == 429 || upstream.StatusCode >= 500
	}
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "context deadline exceeded") ||
		strings.Contains(msg, "client.timeout") ||
		strings.Contains(msg, "timeout awaiting response") ||
		strings.Contains(msg, "remote chat status 5") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "unexpected eof")
}

func (s *Service) remoteClientLocked() *remote.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.remoteClient == nil {
		retries := *s.cfg.RemoteRetryCount
		if retries == 0 {
			retries = -1
		}
		s.remoteClient = remote.New(remote.Config{
			MaxRetries:     retries,
			RetryBaseDelay: time.Duration(s.cfg.RemoteRetryBaseDelayMS) * time.Millisecond,
			BaseURL:        s.cfg.RemoteBaseURL,
			AuthFile:       s.cfg.RemoteAuthFile,
			ProxyURL:       s.cfg.RemoteProxyURL,
			CosyVersion:    s.cfg.RemoteVersion,
			Timeout:        s.cfg.Timeout,
		})
	}
	return s.remoteClient
}

// Capture before normalization mutates tool calls or removes action blocks.
func remoteDiagnosticOutput(req ChatRequest, result *remote.ChatResult) string {
	names := make([]string, 0, len(req.Tools))
	for _, tool := range req.Tools {
		names = append(names, tool.Name)
	}
	raw, _ := json.Marshal(map[string]any{"text": result.Text, "tool_calls": result.ToolCalls, "advertised_tools": names, "tool_choice": req.ToolChoice})
	return string(raw)
}

func recordRemoteDiagnostic(ctx context.Context, model, phase, repair, output string, result *remote.ChatResult, err error, request ...string) {
	a := observe.UpstreamAttempt{Phase: phase, Model: model, Repair: repair, Output: output, Outcome: "accepted"}
	if len(request) > 0 {
		a.Request = request[0]
	}
	if err != nil {
		a.Outcome = "rejected"
		a.Error = err.Error()
	}
	if result != nil {
		a.RequestID = result.RequestID
		a.InputTokens = result.InputTokens
		a.OutputTokens = result.OutputTokens
		a.UsageEstimated = result.InputTokensEstimated || result.OutputTokensEstimated
	}
	observe.RecordUpstream(ctx, a)
}

func remoteDiagnosticRequest(req ChatRequest, prompt, model string) string {
	raw, _ := json.Marshal(map[string]any{"model": model, "messages": remoteMessagesForChat(req, prompt, false), "tools": req.Tools, "tool_choice": req.ToolChoice, "reasoning_effort": req.ReasoningEffort})
	return string(raw)
}
