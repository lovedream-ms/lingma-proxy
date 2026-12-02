package remote

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"lingma-ipc-proxy/internal/toolemulation"
)

type outerSSE struct {
	Headers    json.RawMessage `json:"headers"`
	Body       string          `json:"body"`
	StatusCode int             `json:"statusCodeValue"`
}

type innerSSE struct {
	Error   json.RawMessage `json:"error"`
	Choices []struct {
		Delta struct {
			Content          string                `json:"content"`
			ReasoningContent string                `json:"reasoning_content"`
			ToolCalls        []remoteToolCallDelta `json:"tool_calls"`
		} `json:"delta"`
		Usage *remoteUsage `json:"usage"`
	} `json:"choices"`
	Usage *remoteUsage `json:"usage"`
}

// remoteUsage mirrors the OpenAI usage object. Upstreams differ in where they
// hang cached and reasoning counts, so every documented spelling is decoded.
type remoteUsage struct {
	promptPresent       bool
	completionPresent   bool
	cachedPresent       bool
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	CachedTokens        int `json:"cached_tokens"`
	PromptTokensDetails *struct {
		CachedTokens *int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

// UnmarshalJSON keeps explicit zero counts and accepts Responses-style aliases.
func (u *remoteUsage) UnmarshalJSON(data []byte) error {
	type wireUsage remoteUsage
	var decoded wireUsage
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*u = remoteUsage(decoded)
	read := func(primary, alias string, dst *int) (bool, error) {
		for _, key := range []string{primary, alias} {
			if raw, ok := fields[key]; ok && string(raw) != "null" {
				if err := json.Unmarshal(raw, dst); err != nil {
					return false, err
				}
				return *dst >= 0, nil
			}
		}
		return false, nil
	}
	var err error
	if u.promptPresent, err = read("prompt_tokens", "input_tokens", &u.PromptTokens); err != nil {
		return err
	}
	if u.completionPresent, err = read("completion_tokens", "output_tokens", &u.CompletionTokens); err != nil {
		return err
	}
	if raw, ok := fields["cached_tokens"]; ok && string(raw) != "null" {
		u.cachedPresent = u.CachedTokens >= 0
	}
	if u.PromptTokensDetails == nil {
		if raw, ok := fields["input_tokens_details"]; ok {
			if err := json.Unmarshal(raw, &u.PromptTokensDetails); err != nil {
				return err
			}
		}
	}
	if u.CompletionTokensDetails == nil {
		if raw, ok := fields["output_tokens_details"]; ok {
			if err := json.Unmarshal(raw, &u.CompletionTokensDetails); err != nil {
				return err
			}
		}
	}
	return nil
}

// Usage frames contain cumulative snapshots, not per-chunk increments. Preserve
// fields omitted by a later partial frame without adding repeated totals.
func mergeRemoteUsage(previous, next *remoteUsage) *remoteUsage {
	if next == nil {
		return previous
	}
	if previous == nil {
		return next
	}
	merged := *previous
	if next.promptPresent || next.PromptTokens > 0 {
		merged.PromptTokens, merged.promptPresent = next.PromptTokens, true
	}
	if next.completionPresent || next.CompletionTokens > 0 {
		merged.CompletionTokens, merged.completionPresent = next.CompletionTokens, true
	}
	if next.TotalTokens > 0 {
		merged.TotalTokens = next.TotalTokens
	}
	if next.PromptTokensDetails != nil && next.PromptTokensDetails.CachedTokens != nil {
		merged.PromptTokensDetails = next.PromptTokensDetails
	}
	if next.CompletionTokensDetails != nil {
		merged.CompletionTokensDetails = next.CompletionTokensDetails
	}
	if next.cachedPresent || next.CachedTokens > 0 {
		merged.CachedTokens = next.CachedTokens
		merged.cachedPresent = true
		if next.PromptTokensDetails == nil || next.PromptTokensDetails.CachedTokens == nil {
			merged.PromptTokensDetails = nil
		}
	}
	return &merged
}

// cacheReadTokens returns the reported prompt-cache hit tokens, preferring the
// nested prompt_tokens_details spelling (Kimi also documents a top-level one).
func (u *remoteUsage) cacheReadTokens() int {
	if u == nil {
		return 0
	}
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens != nil {
		return max(0, *u.PromptTokensDetails.CachedTokens)
	}
	if u.CachedTokens > 0 {
		return u.CachedTokens
	}
	return 0
}

func (u *remoteUsage) cacheReported() bool {
	if u == nil {
		return false
	}
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens != nil {
		return *u.PromptTokensDetails.CachedTokens >= 0
	}
	return u.cachedPresent
}

// reasoningTokens returns the reasoning tokens the upstream reports separately
// from the visible completion tokens.
func (u *remoteUsage) reasoningTokens() int {
	if u == nil || u.CompletionTokensDetails == nil {
		return 0
	}
	return u.CompletionTokensDetails.ReasoningTokens
}

type sseEvent struct {
	Content   string
	Reasoning string
	ToolCalls []remoteToolCallFragment
	Usage     *remoteUsage
	Done      bool
}

type remoteToolCallFragment = ToolCallFragment

type ToolCallFragment struct {
	Index             int
	ID                string
	Type              string
	Name              string
	ArgumentsFragment string
}

type remoteToolCallDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function,omitempty"`
}

func scanSSE(reader io.Reader, onEvent func(sseEvent) error) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			return onEvent(sseEvent{Done: true})
		}
		event, ok, err := parseSSEPayload(payload)
		if err != nil {
			var upstream *UpstreamError
			if errors.As(err, &upstream) {
				return upstream
			}
			return fmt.Errorf("failed to parse SSE event: %w", err)
		}
		if !ok {
			continue
		}
		if err := onEvent(event); err != nil {
			return fmt.Errorf("failed to process SSE event: %w", err)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scanner error during SSE processing: %w", err)
	}

	return nil
}

func parseSSEPayload(payload string) (sseEvent, bool, error) {
	var outer outerSSE
	if err := json.Unmarshal([]byte(payload), &outer); err != nil {
		return sseEvent{}, false, err
	}
	if outer.StatusCode >= 400 {
		return sseEvent{}, false, newUpstreamError(outer.StatusCode, outer.Body, sseResponseHeaders(outer.Headers))
	}
	if outer.Body == "[DONE]" {
		return sseEvent{Done: true}, true, nil
	}
	innerPayload := outer.Body
	if innerPayload == "" {
		// Newer gateways may stream standard OpenAI frames without the COSY envelope.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(payload), &fields); err != nil {
			return sseEvent{}, false, err
		}
		if _, choices := fields["choices"]; !choices {
			if _, usage := fields["usage"]; !usage {
				if _, upstreamError := fields["error"]; !upstreamError {
					return sseEvent{}, false, nil
				}
			}
		}
		innerPayload = payload
	}
	var inner innerSSE
	if err := json.Unmarshal([]byte(innerPayload), &inner); err != nil {
		return sseEvent{}, false, err
	}
	if len(inner.Error) > 0 && string(inner.Error) != "null" {
		return sseEvent{}, false, newUpstreamError(http.StatusBadGateway, string(inner.Error), nil)
	}
	var builder strings.Builder
	var reasoningBuilder strings.Builder
	var toolCalls []remoteToolCallFragment
	usage := inner.Usage
	for _, choice := range inner.Choices {
		builder.WriteString(choice.Delta.Content)
		reasoningBuilder.WriteString(choice.Delta.ReasoningContent)
		if choice.Usage != nil {
			usage = mergeRemoteUsage(choice.Usage, usage)
		}
		for _, tc := range choice.Delta.ToolCalls {
			toolCalls = append(toolCalls, remoteToolCallFragment{
				Index:             tc.Index,
				ID:                strings.TrimSpace(tc.ID),
				Type:              strings.TrimSpace(tc.Type),
				Name:              strings.TrimSpace(tc.Function.Name),
				ArgumentsFragment: tc.Function.Arguments,
			})
		}
	}
	return sseEvent{Content: builder.String(), Reasoning: reasoningBuilder.String(), ToolCalls: toolCalls, Usage: usage}, true, nil
}

type remoteToolCallBuffer struct {
	order  []int
	states map[int]*remoteToolCallState
}

type remoteToolCallState struct {
	id        string
	callType  string
	name      string
	arguments strings.Builder
}

func newRemoteToolCallBuffer() *remoteToolCallBuffer {
	return &remoteToolCallBuffer{states: map[int]*remoteToolCallState{}}
}

func (b *remoteToolCallBuffer) Add(fragments []remoteToolCallFragment) {
	if b == nil {
		return
	}
	for _, fragment := range fragments {
		state := b.states[fragment.Index]
		if state == nil {
			state = &remoteToolCallState{}
			b.states[fragment.Index] = state
			b.order = append(b.order, fragment.Index)
		}
		if fragment.ID != "" {
			state.id = fragment.ID
		}
		if fragment.Type != "" {
			state.callType = fragment.Type
		}
		if fragment.Name != "" {
			state.name = fragment.Name
		}
		if fragment.ArgumentsFragment != "" {
			state.arguments.WriteString(fragment.ArgumentsFragment)
		}
	}
}

func (b *remoteToolCallBuffer) Calls() []toolemulation.ToolCall {
	if b == nil || len(b.order) == 0 {
		return nil
	}
	out := make([]toolemulation.ToolCall, 0, len(b.order))
	for _, index := range b.order {
		state := b.states[index]
		if state == nil || strings.TrimSpace(state.name) == "" {
			continue
		}
		args := strings.TrimSpace(state.arguments.String())
		call := toolemulation.ToolCall{
			ID:        strings.TrimSpace(state.id),
			Name:      strings.TrimSpace(state.name),
			Arguments: map[string]any{},
		}
		if args != "" {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(args), &parsed); err == nil {
				call.Arguments = parsed
			} else {
				call.Arguments = map[string]any{"raw_arguments": args}
			}
		}
		if call.ID == "" {
			call.ID = fmt.Sprintf("toolu_%d_%d", time.Now().UnixNano(), index)
		}
		out = append(out, call)
	}
	return out
}
