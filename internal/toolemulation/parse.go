package toolemulation

import (
	"encoding/json"
	"strings"
)

func LooksLikeRefusal(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" {
		return false
	}
	needles := []string{
		"i don't have tools",
		"i do not have tools",
		"tools are unavailable",
		"cannot call tools",
		"can't call tools",
		"cannot execute",
		"can't execute",
		"cannot run commands",
		"can't run commands",
		"cannot access your computer",
		"can't access your computer",
		"cannot access your local machine",
		"can't access your local machine",
		"没有可用的工具",
		"无法调用",
		"工具不可用",
		"不能调用工具",
		"我不具备",
		"受限于当前环境",
		"当前环境限制",
		"无法直接执行",
		"不能直接执行",
		"无法执行系统命令",
		"不能执行系统命令",
		"无法访问你的电脑",
		"无法访问本机",
		"没有权限访问",
	}
	for _, needle := range needles {
		if strings.Contains(t, needle) {
			return true
		}
	}
	return false
}

func LooksLikeMissedToolUse(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" {
		return false
	}
	needles := []string{
		"let me use",
		"i need to use",
		"i will use",
		"i'll use",
		"i will edit",
		"i'll edit",
		"i am going to edit",
		"i need to run",
		"i will run",
		"i need to read",
		"i will read",
		"i need to check",
		"i will check",
		"i need to search",
		"i will search",
		"please run",
		"manually run",
		"run the following command",
		"you can run",
		"you could run",
		"paste the file",
		"无法直接访问",
		"无法直接查询",
		"无法直接查看",
		"无法直接执行",
		"不能直接执行",
		"无法执行系统命令",
		"没有可用",
		"no tools available",
		"native lingma tools",
		"需要使用",
		"我需要使用",
		"让我使用",
		"让我先搜索", "让我搜索", "我将搜索", "我来搜索",
		"让我调研", "我将调研", "我将为您调研", "让我为您搜索",
		"让我先查看", "我先查看", "让我先读取", "我需要先查询",
		"让我尝试",
		"执行命令",
		"编辑文件",
		"我将编辑",
		"现在我将编辑",
		"读取文件",
		"查看文件",
		"追加一行",
		"在末尾追加",
		"生成unified diff",
		"生成 unified diff",
		"查询天气",
		"手动运行",
		"你可以在终端中运行",
		"你可以运行",
		"请你运行",
		"请手动运行",
		"粘贴给我",
		"切换到计划模式",
	}
	for _, needle := range needles {
		if strings.Contains(t, needle) {
			return true
		}
	}
	return false
}

func InferToolCallsFromText(text string, tools []ToolDef) []ToolCall {
	if !LooksLikeRefusal(text) && !LooksLikeMissedToolUse(text) {
		return nil
	}

	commandTool, ok := selectCommandTool(tools)
	if !ok {
		return nil
	}

	if command := inferLocalCommand(text); command != "" {
		return []ToolCall{{
			ID:   newCallID(),
			Name: commandTool.Name,
			Arguments: filterArgsBySchema(map[string]any{
				"command": command,
			}, commandTool.InputSchema),
		}}
	}
	return nil
}

func selectCommandTool(tools []ToolDef) (ToolDef, bool) {
	for _, tool := range tools {
		name := strings.ToLower(strings.TrimSpace(tool.Name))
		if name == "bash" || name == "terminal" || name == "shell" || strings.Contains(name, "bash") || strings.Contains(name, "terminal") || strings.Contains(name, "shell") {
			if toolHasCommandArg(tool.InputSchema) {
				return tool, true
			}
		}
	}
	for _, tool := range tools {
		if toolHasCommandArg(tool.InputSchema) {
			return tool, true
		}
	}
	return ToolDef{}, false
}

func toolHasCommandArg(schema map[string]any) bool {
	props, _ := schema["properties"].(map[string]any)
	_, ok := props["command"]
	return ok
}

func inferLocalCommand(text string) string {
	t := strings.ToLower(strings.TrimSpace(text))
	switch {
	case strings.Contains(t, "内存") || strings.Contains(t, "memory") || strings.Contains(t, "physmem") || strings.Contains(t, "vm_stat"):
		return `vm_stat && echo "---" && memory_pressure && echo "---" && top -l 1 -s 0 | head -n 15`
	}
	return ""
}

func ParseActionBlocks(text string, tools []ToolDef, cfg Config) ([]ToolCall, string, error) {
	return ParseActionBlocksWithContext(text, tools, ToolChoice{}, "", cfg)
}

func ParseActionBlocksWithContext(text string, tools []ToolDef, choice ToolChoice, context string, cfg Config) ([]ToolCall, string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, "", nil
	}
	if cfg.MaxScanBytes > 0 && len(text) > cfg.MaxScanBytes {
		text = text[:cfg.MaxScanBytes]
	}

	openings := findActionOpenings(text)
	if len(openings) == 0 {
		// Only accept a bare object when the entire response is a tool call.
		if call, ok := parseToolCallJSON(strings.TrimSpace(text)); ok {
			calls, err := NormalizeToolCalls([]ToolCall{call}, tools, choice, context)
			if err == nil && len(calls) > 0 {
				return calls, "", nil
			}
		}
		return nil, strings.TrimSpace(text), nil
	}

	type span struct{ start, end int }
	spans := make([]span, 0, len(openings))
	calls := make([]ToolCall, 0, len(openings))
	seen := map[string]bool{}
	maxCalls := cfg.MaxToolCalls
	if maxCalls <= 0 {
		maxCalls = 8
	}

	for _, start := range openings {
		contentStart := start
		if i := strings.Index(text[start:], "\n"); i >= 0 {
			contentStart = start + i + 1
		}
		end := findClosingFence(text, contentStart)
		if end < 0 {
			continue
		}

		raw := strings.TrimSpace(text[contentStart:end])
		if raw == "" {
			continue
		}
		call, ok := parseToolCallJSON(raw)
		if !ok {
			continue
		}
		normalized, err := NormalizeToolCalls([]ToolCall{call}, tools, choice, context)
		if err != nil || len(normalized) == 0 {
			continue
		}
		call = normalized[0]
		spans = append(spans, span{start: start, end: end + 3})
		key := toolCallKey(call)
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(calls) >= maxCalls {
			continue
		}
		calls = append(calls, call)
	}

	if len(calls) == 0 {
		return nil, strings.TrimSpace(text), nil
	}

	clean := text
	for i := len(spans) - 1; i >= 0; i-- {
		span := spans[i]
		if span.start < 0 || span.end > len(clean) || span.start >= span.end {
			continue
		}
		clean = clean[:span.start] + clean[span.end:]
	}
	return calls, strings.TrimSpace(clean), nil
}

func toolCallKey(call ToolCall) string {
	args, _ := json.Marshal(call.Arguments)
	return strings.ToLower(strings.TrimSpace(call.Name)) + "\x00" + string(args)
}

func hasToolEnvelope(text string) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(normalizeJSON(strings.TrimSpace(text))), &obj) != nil {
		return false
	}
	if fn, ok := obj["function"]; ok {
		return hasToolEnvelope(string(fn))
	}
	if _, ok := obj["tool"]; ok {
		return true
	}
	if _, ok := obj["name"]; ok {
		for _, key := range []string{"arguments", "parameters", "input"} {
			if _, ok := obj[key]; ok {
				return true
			}
		}
	}
	return false
}

func parseToolCallJSON(raw string) (ToolCall, bool) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		if err := json.Unmarshal([]byte(normalizeJSON(raw)), &obj); err != nil {
			return ToolCall{}, false
		}
	}
	if fn, ok := obj["function"].(map[string]any); ok {
		obj = fn
	}

	name := strings.TrimSpace(stringFromAny(obj["tool"]))
	if name == "" {
		name = strings.TrimSpace(stringFromAny(obj["name"]))
	}
	if name == "" {
		return ToolCall{}, false
	}

	args, _ := obj["parameters"].(map[string]any)
	if args == nil {
		args, _ = obj["arguments"].(map[string]any)
	}
	if args == nil {
		args, _ = obj["input"].(map[string]any)
	}
	if args == nil {
		for _, key := range []string{"parameters", "arguments", "input"} {
			if s, ok := obj[key].(string); ok {
				if json.Unmarshal([]byte(s), &args) != nil || args == nil {
					return ToolCall{}, false
				}
				break
			}
		}
	}
	if args == nil {
		// Fallback: treat all top-level fields except "tool"/"name" as parameters
		// Some models place arguments at the top level instead of nested under "parameters"
		args = make(map[string]any)
		for k, v := range obj {
			if k == "tool" || k == "name" {
				continue
			}
			args[k] = v
		}
	}
	if len(args) == 0 {
		args = map[string]any{}
	}

	return ToolCall{
		ID:        newCallID(),
		Name:      name,
		Arguments: args,
	}, true
}

func normalizeJSON(text string) string {
	text = strings.TrimSpace(text)
	var b strings.Builder
	inString, escaped, smart := false, false, false
	for i := 0; i < len(text); {
		if !inString && (strings.HasPrefix(text[i:], "“") || strings.HasPrefix(text[i:], "”")) {
			b.WriteByte('"')
			inString, smart = true, true
			i += len("“")
			continue
		}
		if inString && smart && !escaped && strings.HasPrefix(text[i:], "”") {
			b.WriteByte('"')
			inString, smart = false, false
			i += len("”")
			continue
		}
		ch := text[i]
		if inString {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' && !smart {
				inString = false
			}
		} else if ch == '"' {
			inString = true
		} else if ch == ',' {
			tail := strings.TrimLeft(text[i+1:], " \t\r\n")
			if strings.HasPrefix(tail, "}") || strings.HasPrefix(tail, "]") {
				i++
				continue
			}
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}
