package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type BaseURLHint struct {
	URL    string
	Source string
}

type baseURLCacheFile struct {
	URL       string `json:"url"`
	UpdatedAt string `json:"updated_at"`
}

func ResolveBaseURL(explicit string) string {
	return ResolveBaseURLWithSource(explicit).URL
}

func ResolveBaseURLWithSource(explicit string) BaseURLHint {
	if strings.TrimSpace(explicit) != "" {
		return BaseURLHint{URL: strings.TrimRight(strings.TrimSpace(explicit), "/"), Source: "explicit config"}
	}
	if value := strings.TrimSpace(os.Getenv("LINGMA_REMOTE_BASE_URL")); value != "" {
		return BaseURLHint{URL: strings.TrimRight(value, "/"), Source: "LINGMA_REMOTE_BASE_URL"}
	}
	candidates := ResolveBaseURLCandidates()
	if len(candidates) > 0 {
		return candidates[0]
	}
	return BaseURLHint{URL: DefaultBaseURL, Source: "default"}
}

func ResolveBaseURLCandidates() []BaseURLHint {
	hints := make([]BaseURLHint, 0)
	for _, path := range candidateConfigFiles() {
		if value := readBaseURLHint(path); value != "" {
			hints = append(hints, BaseURLHint{URL: strings.TrimRight(value, "/"), Source: path})
		}
	}
	hints = sortBaseURLHints(uniqueBaseURLHints(hints))
	if cached := cachedBaseURLHint(); cached.URL != "" {
		hints = uniqueBaseURLHints(append([]BaseURLHint{cached}, hints...))
	}
	for _, hint := range hints {
		if hint.URL == DefaultBaseURL {
			return hints
		}
	}
	return append(hints, BaseURLHint{URL: DefaultBaseURL, Source: "default"})
}

func cachedBaseURLHint() BaseURLHint {
	path, err := baseURLCachePath()
	if err != nil {
		return BaseURLHint{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return BaseURLHint{}
	}
	var cache baseURLCacheFile
	if err := json.Unmarshal(data, &cache); err != nil {
		return BaseURLHint{}
	}
	url := normalizeRemoteBaseURLHint(cache.URL)
	if url == "" {
		return BaseURLHint{}
	}
	return BaseURLHint{URL: url, Source: "last successful remote domain"}
}

func cacheSuccessfulBaseURL(raw string) {
	url := normalizeRemoteBaseURLHint(raw)
	if url == "" {
		return
	}
	path, err := baseURLCachePath()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return
	}
	data, err := json.MarshalIndent(baseURLCacheFile{URL: url, UpdatedAt: time.Now().Format(time.RFC3339)}, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0644)
}

func baseURLCachePath() (string, error) {
	if dir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(dir) != "" {
		return filepath.Join(dir, "lingma-ipc-proxy", "remote-base-url.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "lingma-ipc-proxy", "remote-base-url.json"), nil
}
