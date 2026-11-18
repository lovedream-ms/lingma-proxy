package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"lingma-ipc-proxy/internal/modelmeta"
)

func (s *Service) ListModels(ctx context.Context) ([]Model, error) {
	if s.backend() == BackendRemote {
		models, err := s.remoteClientLocked().ListModels(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to list remote models: %w", err)
		}
		out := make([]Model, 0, len(models))
		seen := map[string]bool{}
		for _, model := range models {
			id := strings.TrimSpace(model.Key)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			name := strings.TrimSpace(model.DisplayName)
			if name == "" {
				name = id
			}
			// Copy context window and vision support info from remote model
			out = append(out, Model{
				Enabled:             model.Enabled,
				ThinkingConfig:      model.ThinkingConfig,
				ID:                  id,
				Name:                name,
				ContextWindow:       model.ContextWindow,
				MaxContextLength:    model.MaxContextLength,
				ContextOptions:      model.ContextOptions,
				MaxInputTokens:      model.MaxInputTokens,
				SupportsVision:      model.SupportsVision,
				SupportsVisionKnown: model.SupportsVisionKnown,
			})
		}
		// Discovery must not generate billable chat requests to probe missing aliases.
		s.mu.Lock()
		s.modelMap = make(map[string]string, len(out)*2)
		s.modelLimits = make(map[string]int, len(out)*2)
		for _, model := range out {
			s.modelMap[model.ID] = model.ID
			s.modelLimits[model.ID] = model.ContextWindow
			s.modelLimits[strings.ToLower(model.Name)] = model.ContextWindow
			s.modelMap[strings.ToLower(model.Name)] = model.ID
		}
		s.mu.Unlock()
		return s.mapModelCatalogue(out)
	}

	ipcClient, err := s.ensureConnected(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to IPC: %w", err)
	}

	var raw any
	if err := ipcClient.Request(ctx, "config/queryModels", map[string]any{}, &raw); err != nil {
		return nil, fmt.Errorf("failed to query models via IPC: %w", err)
	}

	models := extractModels(raw)
	if len(models) == 0 {
		return nil, fmt.Errorf("IPC model catalogue contains no enabled models - this might indicate an issue with the underlying Lingma service")
	}

	s.mu.Lock()
	s.modelMap = make(map[string]string, len(models))
	s.modelLimits = make(map[string]int, len(models)*2)
	for _, m := range models {
		s.modelLimits[m.ID] = m.ContextWindow
		s.modelLimits[m.InternalID] = m.ContextWindow
		if m.InternalID != "" {
			s.modelMap[m.ID] = m.InternalID
		}
	}
	s.mu.Unlock()

	return s.mapModelCatalogue(models)
}

// mapModelCatalogue preserves capability metadata while replacing public names.
func (s *Service) mapModelCatalogue(models []Model) ([]Model, error) {
	aliases := s.RuntimeConfig().ModelAliases
	nameCounts := map[string]int{}
	rawIDs := map[string]bool{}
	for _, model := range models {
		rawIDs[model.ID] = true
		nameCounts[strings.TrimSpace(model.Name)]++
	}
	publicNames := map[string]string{}
	publicIDs := map[string]bool{}
	for _, model := range models {
		if _, exists := aliases[model.ID]; exists {
			return nil, fmt.Errorf("model alias %q conflicts with an upstream model ID", model.ID)
		}
	}
	out := make([]Model, 0, len(models))
	for _, model := range models {
		names := []string{}
		for alias, target := range aliases {
			if target == model.ID || (model.InternalID != "" && target == model.InternalID) {
				names = append(names, alias)
			}
		}
		sort.Strings(names)
		if len(names) == 0 {
			name := strings.TrimSpace(model.Name)
			if name == "" || nameCounts[name] > 1 || (rawIDs[name] && name != model.ID) {
				name = model.ID
			}
			names = append(names, name)
		}
		for _, alias := range names {
			if publicIDs[alias] {
				return nil, fmt.Errorf("duplicate public model name %q", alias)
			}
			publicIDs[alias] = true
			if publicNames[model.ID] == "" {
				publicNames[model.ID] = alias
			}
			if model.InternalID != "" && publicNames[model.InternalID] == "" {
				publicNames[model.InternalID] = alias
			}
			mapped := model
			mapped.ID, mapped.Name = alias, alias
			out = append(out, mapped)
			s.mu.Lock()
			s.modelLimits[alias] = model.ContextWindow
			target := model.ID
			if model.InternalID != "" {
				target = model.InternalID
			}
			s.modelMap[alias] = target
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	s.publicModelNames = publicNames
	s.mu.Unlock()
	return out, nil
}

// PreparePublicModel loads metadata on first use, including requests before discovery.
func (s *Service) PreparePublicModel(ctx context.Context, model string) string {
	s.mu.Lock()
	loaded := s.publicModelNames != nil
	s.mu.Unlock()
	if !loaded {
		_, _ = s.ListModels(ctx)
	}
	return s.PublicModelName(model)
}

// PublicModelName resolves a route to its client-facing name.
func (s *Service) PublicModelName(model string) string { return s.publicModelName(model, model) }

// publicModelName reports the actual fallback and preserves a requested alias.
func (s *Service) publicModelName(actual, requested string) string {
	aliases := s.RuntimeConfig().ModelAliases
	if target := aliases[requested]; target != "" && (actual == requested || actual == target) {
		return requested
	}
	names := []string{}
	for alias, target := range aliases {
		if target == actual {
			names = append(names, alias)
		}
	}
	sort.Strings(names)
	if len(names) > 0 {
		return names[0]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if target := s.modelMap[requested]; target != "" && target == actual && requested != actual {
		return requested
	}
	if name := s.publicModelNames[actual]; name != "" {
		return name
	}
	return actual
}

func extractModels(raw any) []Model {
	parsed := modelmeta.Parse(raw)
	names := make(map[string]int, len(parsed))
	for _, m := range parsed {
		names[m.Name]++
	}
	models := make([]Model, 0, len(parsed))
	for _, m := range parsed {
		id := m.Name
		if names[id] > 1 {
			id = m.ID
		}
		models = append(models, Model{ThinkingConfig: m.ThinkingConfig, ID: id, Name: m.Name, Scene: m.Scene, InternalID: m.ID, ContextWindow: m.ContextWindow, MaxContextLength: m.MaxContextLength, ContextOptions: m.ContextOptions, MaxInputTokens: m.MaxInputTokens, SupportsVision: m.SupportsVision, SupportsVisionKnown: m.SupportsVisionKnown})
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return models
}

// ModelContextWindow returns a compatibility hint for recognized aliases.
func ModelContextWindow(ids ...string) int   { return modelmeta.ContextWindow(ids...) }
func modelContextWindow(ids ...string) int   { return ModelContextWindow(ids...) }
func modelSupportsVision(ids ...string) bool { return modelmeta.Vision(ids...) }
func likelyModelID(id string) bool {
	lowered := strings.ToLower(id)
	return strings.Contains(lowered, "qwen") || strings.Contains(lowered, "model") || strings.Contains(lowered, "auto") || strings.Contains(lowered, "coder")
}

func (s *Service) resolveInternalModelID(officialName string) string {
	if target := s.RuntimeConfig().ModelAliases[officialName]; target != "" {
		officialName = target
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if internalID, ok := s.modelMap[officialName]; ok && internalID != "" {
		return internalID
	}
	return officialName
}

func isSceneKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "assistant", "chat", "developer", "inline", "quest":
		return true
	default:
		return false
	}
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := m[key]; ok {
			switch typed := value.(type) {
			case string:
				if strings.TrimSpace(typed) != "" {
					return strings.TrimSpace(typed)
				}
			case json.Number:
				return typed.String()
			}
		}
	}
	return ""
}

func normalizeModelForBackend(backend BackendMode, model string) string {
	model = strings.TrimSpace(model)
	if backend != BackendRemote {
		return model
	}
	switch strings.ToLower(model) {
	case "":
		return ""
	case "kimi-k2.6":
		return "kmodel"
	case "minimax-m2.7":
		return "mmodel"
	case "qwen3-coder":
		return "dashscope_qwen3_coder"
	case "qwen3-max":
		return "dashscope_qwen_max_latest"
	case "qwen3-thinking":
		return "dashscope_qwen_plus_20250428_thinking"
	case "qwen3.6-plus":
		return "dashscope_qmodel"
	case "auto":
		return "org_auto"
	default:
		return model
	}
}

func remoteModelDisplayName(model string) string {
	switch normalizeModelForBackend(BackendRemote, model) {
	case "kmodel":
		return "Kimi-K2.6"
	case "mmodel":
		return "MiniMax-M2.7"
	default:
		return model
	}
}
