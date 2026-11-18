package toolemulation

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

func normalizeToolName(raw string, available map[string]string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		return ""
	}
	if exact, ok := available[strings.ToLower(name)]; ok {
		return exact
	}

	key := strings.ToLower(name)
	key = strings.ReplaceAll(key, "-", "_")
	key = strings.ReplaceAll(key, " ", "_")
	key = strings.TrimPrefix(key, "mcp__")
	key = strings.TrimPrefix(key, "mcp_")
	if exact, ok := available[key]; ok {
		return exact
	}

	aliases := map[string][]string{
		"terminal":     {"bash", "shell", "run_command", "execute_command", "exec", "command", "powershell", "cmd"},
		"read_file":    {"read", "readfile", "open_file", "view_file", "cat", "load_file"},
		"search_files": {"grep", "glob", "find", "list", "ls", "search", "search_file", "search_files"},
		"patch":        {"edit", "apply_patch", "write_patch", "modify_file", "patch_file"},
		"write_file":   {"write", "writefile", "create_file", "save_file"},
		"web_search":   {"websearch", "search_web", "internet_search", "google_search"},
		"web_extract":  {"fetch", "web_fetch", "webextract", "open_url", "read_url"},
	}
	for canonical, candidates := range aliases {
		if !containsString(candidates, key) {
			continue
		}
		if name, ok := available[canonical]; ok {
			return name
		}
	}

	preferred := [][]string{
		{"terminal", "bash", "shell"},
		{"read_file"},
		{"search_files"},
		{"patch", "write_file"},
		{"web_search"},
		{"web_extract", "fetch"},
	}
	for _, group := range preferred {
		for _, candidate := range group {
			if !strings.Contains(key, candidate) {
				continue
			}
			if name, ok := available[candidate]; ok {
				return name
			}
		}
	}
	return name
}

func containsString(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// NormalizeToolCalls applies the same contract to native and emulated calls.
// PTC forwarding is limited to functions explicitly declared as tools.NAME.
func NormalizeToolCalls(calls []ToolCall, tools []ToolDef, choice ToolChoice, context string) ([]ToolCall, error) {
	available := availableToolNames(tools)
	for _, tool := range tools {
		context += "\n" + tool.Description
	}
	var out []ToolCall
	seen := map[string]bool{}
	for _, call := range calls {
		if choice.Mode == "none" {
			return nil, fmt.Errorf("tool_choice=none forbids tool calls")
		}
		if raw, ok := call.Arguments["raw_arguments"].(string); ok {
			parsed, valid := parseToolCallJSON(`{"tool":` + strconv.Quote(call.Name) + `,"parameters":` + normalizeJSON(raw) + `}`)
			if !valid {
				return nil, fmt.Errorf("invalid JSON arguments for %s", call.Name)
			}
			call.Arguments = parsed.Arguments
		}
		name := normalizeToolName(call.Name, available)
		if _, ok := available[strings.ToLower(name)]; !ok {
			inner := strings.TrimPrefix(strings.TrimSpace(call.Name), "tools.")
			declared := regexp.MustCompile(`\btools\.([A-Za-z_$][A-Za-z0-9_$]*)\b`).FindAllStringSubmatch(context, -1)
			allowed := false
			for _, match := range declared {
				allowed = allowed || match[1] == inner
			}
			if len(tools) != 1 || !strings.EqualFold(tools[0].Name, "run_code") || !allowed {
				return nil, fmt.Errorf("unknown tool %q; use an advertised tool", call.Name)
			}
			args, _ := json.Marshal(call.Arguments)
			call.Name = tools[0].Name
			call.Arguments = map[string]any{"code": "const result = await tools[" + strconv.Quote(inner) + "](" + string(args) + "); console.log(JSON.stringify(result));"}
		} else {
			call.Name = name
		}
		if choice.Mode == "tool" && !strings.EqualFold(call.Name, choice.Name) {
			return nil, fmt.Errorf("tool_choice requires %s", choice.Name)
		}
		for _, tool := range tools {
			if call.Name == tool.Name {
				call.Arguments = filterArgsBySchema(call.Arguments, tool.InputSchema)
				if err := validateValue(call.Arguments, tool.InputSchema); err != nil {
					return nil, fmt.Errorf("invalid arguments for %s: %w", call.Name, err)
				}
			}
		}
		key := toolCallKey(call)
		if seen[key] {
			continue
		}
		seen[key] = true
		if call.ID == "" {
			call.ID = newCallID()
		}
		out = append(out, call)
	}
	return out, nil
}

func validateValue(value any, schema map[string]any) error {
	if len(schema) == 0 {
		return nil
	}
	valid := true
	switch schema["type"] {
	case "string":
		_, valid = value.(string)
	case "number", "integer":
		n, ok := value.(float64)
		if i, isInt := value.(int); isInt {
			n, ok = float64(i), true
		}
		valid = ok && (schema["type"] != "integer" || n == math.Trunc(n))
	case "boolean":
		_, valid = value.(bool)
	case "array":
		items, ok := value.([]any)
		valid = ok
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for _, item := range items {
				if err := validateValue(item, itemSchema); err != nil {
					return err
				}
			}
		}
	case "object":
		_, valid = value.(map[string]any)
	}
	if !valid {
		return fmt.Errorf("expected %v", schema["type"])
	}
	if args, ok := value.(map[string]any); ok {
		if !hasRequiredArgs(args, schema) {
			return fmt.Errorf("missing required argument")
		}
		props, _ := schema["properties"].(map[string]any)
		for key, value := range args {
			prop, _ := props[key].(map[string]any)
			if err := validateValue(value, prop); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
	}
	if enum, ok := schema["enum"].([]any); ok {
		encoded, _ := json.Marshal(value)
		for _, candidate := range enum {
			other, _ := json.Marshal(candidate)
			if string(encoded) == string(other) {
				return nil
			}
		}
		return fmt.Errorf("value is outside enum")
	}
	return nil
}

func requiredKeys(schema map[string]any) []string {
	items, ok := schema["required"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		name := strings.TrimSpace(stringFromAny(item))
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

func filterArgsBySchema(args map[string]any, schema map[string]any) map[string]any {
	if len(args) == 0 || len(schema) == 0 {
		return args
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok || len(props) == 0 {
		return args
	}

	out := make(map[string]any, len(args))
	for k, v := range args {
		if _, known := props[k]; !known {
			continue
		}
		out[k] = v
	}
	return out
}

func hasRequiredArgs(args map[string]any, schema map[string]any) bool {
	for _, key := range requiredKeys(schema) {
		value, ok := args[key]
		if !ok {
			return false
		}
		if s, ok := value.(string); ok && strings.TrimSpace(s) == "" {
			return false
		}
	}
	return true
}
