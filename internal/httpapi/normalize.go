package httpapi

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"lingma-ipc-proxy/internal/remote"
	"lingma-ipc-proxy/internal/service"
	"lingma-ipc-proxy/internal/toolemulation"
)

func normalizeAnthropicRequest(req anthropicRequest) (service.ChatRequest, error) {
	effort := extractAnthropicReasoningEffort(req.Thinking)
	if effort != "none" {
		if value := strings.TrimSpace(stringFromAny(req.OutputConfig["effort"])); value != "" {
			effort = value
		}
	}
	effort = strings.ToLower(strings.TrimSpace(effort))
	if err := remote.ValidateReasoningEffort(effort); err != nil {
		return service.ChatRequest{}, err
	}
	messages := make([]service.ChatMessage, 0, len(req.Messages))
	for _, message := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(message.Role))
		switch role {
		case "user":
			text, toolResults := extractAnthropicUserContent(message.Content)
			images := extractAnthropicImages(message.Content)
			if text != "" || len(images) > 0 {
				messages = append(messages, service.ChatMessage{Role: role, Text: text, Images: images})
			}
			for _, tr := range toolResults {
				if strings.TrimSpace(tr.Content) != "" {
					messages = append(messages, service.ChatMessage{Role: "tool", Text: tr.Content, ToolCallID: tr.ToolUseID})
				}
			}
		case "assistant":
			text, calls := extractAnthropicAssistantContent(message.Content)
			if text != "" || len(calls) > 0 {
				messages = append(messages, service.ChatMessage{Role: role, Text: text, ToolCalls: calls})
			}
		}
	}
	if len(messages) == 0 {
		return service.ChatRequest{}, fmt.Errorf("no user or assistant messages found")
	}

	toolChoice := toolemulation.ToolChoice{Mode: "auto"}
	if req.ToolChoice != nil {
		toolChoice = toolemulation.ExtractAnthropicToolChoice(req.ToolChoice)
	}

	return service.ChatRequest{
		Model:           strings.TrimSpace(req.Model),
		System:          strings.TrimSpace(extractText(req.System)),
		Messages:        messages,
		Tools:           toolemulation.ExtractAnthropicTools(req.Tools),
		ToolChoice:      toolChoice,
		Temperature:     req.Temperature,
		TopP:            req.TopP,
		TopK:            req.TopK,
		Stop:            req.StopSequences,
		MaxTokens:       req.MaxTokens,
		ReasoningEffort: effort,
	}, nil
}

func normalizeOpenAIRequest(req openAIChatRequest) (service.ChatRequest, error) {
	req.ReasoningEffort = strings.ToLower(strings.TrimSpace(req.ReasoningEffort))
	if err := remote.ValidateReasoningEffort(req.ReasoningEffort); err != nil {
		return service.ChatRequest{}, err
	}
	messages := make([]service.ChatMessage, 0, len(req.Messages))
	systemParts := make([]string, 0, 2)
	for _, message := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(message.Role))
		switch role {
		case "system", "developer":
			text := strings.TrimSpace(extractText(message.Content))
			if text != "" {
				systemParts = append(systemParts, text)
			}
		case "user":
			text := strings.TrimSpace(extractText(message.Content))
			images := extractOpenAIImages(message.Content)
			if text != "" || len(images) > 0 {
				messages = append(messages, service.ChatMessage{Role: role, Text: text, Images: images})
			}
		case "assistant":
			text := strings.TrimSpace(extractText(message.Content))
			calls := extractOpenAIToolCalls(message.ToolCalls)
			if text != "" || len(calls) > 0 {
				messages = append(messages, service.ChatMessage{Role: role, Text: text, ToolCalls: calls})
			}
		case "tool":
			output := strings.TrimSpace(extractText(message.Content))
			if message.ToolCallID == "" {
				continue
			}
			messages = append(messages, service.ChatMessage{Role: "tool", Text: output, ToolCallID: message.ToolCallID})
		}
	}
	if len(messages) == 0 {
		return service.ChatRequest{}, fmt.Errorf("no user or assistant messages found")
	}
	return service.ChatRequest{
		Model:             strings.TrimSpace(req.Model),
		System:            strings.Join(systemParts, "\n\n"),
		Messages:          messages,
		Tools:             toolemulation.ExtractTools(req.Tools),
		ToolChoice:        toolemulation.ExtractToolChoice(req.ToolChoice),
		ParallelToolCalls: req.ParallelToolCalls,
		Temperature:       req.Temperature,
		TopP:              req.TopP,
		Stop:              extractStop(req.Stop),
		PresencePenalty:   req.PresencePenalty,
		FrequencyPenalty:  req.FrequencyPenalty,
		MaxTokens:         maxTokens(req.MaxTokens, req.MaxCompletionTokens),
		Seed:              req.Seed,
		User:              req.User,
		ReasoningEffort:   req.ReasoningEffort,
		ResponseFormat:    extractResponseFormat(req.ResponseFormat),
		IncludeUsage:      req.StreamOptions != nil && req.StreamOptions.IncludeUsage,
	}, nil
}

func extractStop(stop any) []string {
	if stop == nil {
		return nil
	}
	switch typed := stop.(type) {
	case string:
		if typed != "" {
			return []string{typed}
		}
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s := stringFromAny(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return typed
	}
	return nil
}

func extractResponseFormat(rf any) string {
	if rf == nil {
		return ""
	}
	m, ok := rf.(map[string]any)
	if !ok {
		return ""
	}
	if format, ok := m["format"].(map[string]any); ok {
		return stringFromAny(format["type"])
	}
	return stringFromAny(m["type"])
}

func responsesRequestToChatRequest(req openAIResponsesRequest) (openAIChatRequest, error) {
	messages, err := responsesInputToMessages(req.Input)
	if err != nil {
		return openAIChatRequest{}, err
	}
	if instructions := strings.TrimSpace(req.Instructions); instructions != "" {
		messages = append([]rawMessage{{Role: "system", Content: instructions}}, messages...)
	}
	return openAIChatRequest{
		Model:               strings.TrimSpace(req.Model),
		Messages:            messages,
		Stream:              req.Stream,
		MaxTokens:           req.MaxTokens,
		MaxCompletionTokens: req.MaxOutputTokens,
		Tools:               req.Tools,
		ToolChoice:          req.ToolChoice,
		ParallelToolCalls:   req.ParallelToolCalls,
		Temperature:         req.Temperature,
		TopP:                req.TopP,
		Stop:                req.Stop,
		User:                req.User,
		ReasoningEffort:     extractReasoningEffort(req.Reasoning),
		ResponseFormat:      req.Text,
	}, nil
}

func responsesInputToMessages(input any) ([]rawMessage, error) {
	switch typed := input.(type) {
	case nil:
		return nil, fmt.Errorf("input is required")
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil, fmt.Errorf("input is required")
		}
		return []rawMessage{{Role: "user", Content: typed}}, nil
	case []any:
		messages := make([]rawMessage, 0, len(typed))
		for _, item := range typed {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch stringFromAny(m["type"]) {
			case "function_call":
				if toolCall := responsesFunctionCallToRawMessage(m); toolCall != nil {
					messages = append(messages, *toolCall)
				}
				continue
			case "function_call_output":
				if toolResult := responsesFunctionCallOutputToRawMessage(m); toolResult != nil {
					messages = append(messages, *toolResult)
				}
				continue
			}
			role := stringFromAny(m["role"])
			if role == "" {
				role = "user"
			}
			content := normalizeResponsesContent(m["content"])
			if text := strings.TrimSpace(extractText(content)); text == "" && len(extractOpenAIImages(content)) == 0 {
				continue
			}
			messages = append(messages, rawMessage{Role: role, Content: content})
		}
		if len(messages) == 0 {
			return nil, fmt.Errorf("no usable input messages found")
		}
		return messages, nil
	case map[string]any:
		switch stringFromAny(typed["type"]) {
		case "function_call":
			if toolCall := responsesFunctionCallToRawMessage(typed); toolCall != nil {
				return []rawMessage{*toolCall}, nil
			}
		case "function_call_output":
			if toolResult := responsesFunctionCallOutputToRawMessage(typed); toolResult != nil {
				return []rawMessage{*toolResult}, nil
			}
		}
		role := stringFromAny(typed["role"])
		if role == "" {
			role = "user"
		}
		if content := normalizeResponsesContent(typed); strings.TrimSpace(extractText(content)) != "" || len(extractOpenAIImages(content)) > 0 {
			return []rawMessage{{Role: role, Content: content}}, nil
		}
	}
	return nil, fmt.Errorf("unsupported input format")
}

func responsesFunctionCallToRawMessage(item map[string]any) *rawMessage {
	name := strings.TrimSpace(stringFromAny(item["name"]))
	if name == "" {
		return nil
	}
	callID := strings.TrimSpace(stringFromAny(item["call_id"]))
	if callID == "" {
		callID = strings.TrimSpace(stringFromAny(item["id"]))
	}
	if callID == "" {
		return nil
	}
	arguments := strings.TrimSpace(stringFromAny(item["arguments"]))
	return &rawMessage{
		Role: "assistant",
		ToolCalls: []any{
			map[string]any{
				"id":   callID,
				"type": "function",
				"function": map[string]any{
					"name":      name,
					"arguments": arguments,
				},
			},
		},
	}
}

func responsesFunctionCallOutputToRawMessage(item map[string]any) *rawMessage {
	callID := strings.TrimSpace(stringFromAny(item["call_id"]))
	output := strings.TrimSpace(stringFromAny(item["output"]))
	if callID == "" || output == "" {
		return nil
	}
	return &rawMessage{
		Role:       "tool",
		Content:    output,
		ToolCallID: callID,
	}
}

func normalizeResponsesContent(content any) any {
	switch typed := content.(type) {
	case nil:
		return nil
	case string:
		return typed
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch stringFromAny(m["type"]) {
			case "input_text", "output_text", "text":
				text := stringFromAny(m["text"])
				if text == "" {
					text = stringFromAny(m["input_text"])
				}
				out = append(out, map[string]any{"type": "text", "text": text})
			case "input_image", "image_url":
				url := stringFromAny(m["image_url"])
				if nested, ok := m["image_url"].(map[string]any); ok {
					url = stringFromAny(nested["url"])
				}
				if url != "" {
					out = append(out, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}})
				}
			}
		}
		if len(out) == 0 {
			return content
		}
		return out
	case map[string]any:
		if role := stringFromAny(typed["role"]); role != "" {
			return normalizeResponsesContent(typed["content"])
		}
		if text := stringFromAny(typed["text"]); text != "" {
			return text
		}
	}
	return content
}

func extractReasoningEffort(reasoning any) string {
	m, ok := reasoning.(map[string]any)
	if !ok {
		return ""
	}
	return stringFromAny(m["effort"])
}

func extractAnthropicReasoningEffort(thinking any) string {
	m, ok := thinking.(map[string]any)
	if !ok || len(m) == 0 {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(stringFromAny(m["type"])), "disabled") {
		return "none"
	}
	if effort := strings.TrimSpace(stringFromAny(m["effort"])); effort != "" {
		return effort
	}
	mode := strings.ToLower(strings.TrimSpace(stringFromAny(m["type"])))
	switch mode {
	case "", "enabled", "adaptive":
		// treat adaptive as an enabled reasoning request with default effort
	default:
		return ""
	}
	budget := parseReasoningBudget(m["budget_tokens"])
	switch {
	case budget >= 4096:
		return "high"
	case budget > 0 && budget < 1024:
		return "low"
	default:
		return "medium"
	}
}

func parseReasoningBudget(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		if n, err := typed.Int64(); err == nil {
			return int(n)
		}
	case string:
		if typed == "" {
			return 0
		}
		if n, err := strconv.Atoi(typed); err == nil {
			return n
		}
	}
	return 0
}
