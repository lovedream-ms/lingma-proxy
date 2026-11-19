package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestApplyRuntimeSettingsRejectsInvalidFile(t *testing.T) {
	svc := New(Config{MaxConcurrentRequests: 4, APIKey: "keep-me"})
	defer svc.Close()
	if err := svc.ApplyRuntimeSettings(RuntimeSettingsFile{LogMode: "verbose"}); err == nil {
		t.Fatal("invalid log mode accepted")
	}
	cfg := svc.RuntimeConfig()
	if cfg.MaxConcurrentRequests != 4 || cfg.APIKey != "keep-me" {
		t.Fatalf("rejected file damaged the running config: %+v", cfg)
	}
}

func TestApplyRuntimeSettingsSwapsHotKeysOnly(t *testing.T) {
	svc := New(Config{MaxConcurrentRequests: 4, Host: "127.0.0.1", Port: 8095, APIKey: "old"})
	defer svc.Close()
	settings := RuntimeSettingsFile{
		MaxConcurrentRequests: 9,
		APIKey:                "new",
		ModelAliases:          map[string]string{"fast": "kmodel"},
	}
	if err := svc.ApplyRuntimeSettings(settings); err != nil {
		t.Fatal(err)
	}
	cfg := svc.RuntimeConfig()
	if cfg.MaxConcurrentRequests != 9 || cfg.APIKey != "new" || cfg.ModelAliases["fast"] != "kmodel" {
		t.Fatalf("hot keys not applied: %+v", cfg)
	}
	// Startup-only settings must survive a reload that does not mention them.
	if cfg.Host != "127.0.0.1" || cfg.Port != 8095 {
		t.Fatalf("reload changed a restart-only setting: %+v", cfg)
	}
	if got := svc.MaxConcurrentRequests(); got != 9 {
		t.Fatalf("MaxConcurrentRequests() = %d, want 9", got)
	}
	var applied []Config
	svc.OnSettingsApplied = func(next Config) { applied = append(applied, next) }
	if err := svc.ApplyRuntimeSettings(RuntimeSettingsFile{MaxConcurrentRequests: 2}); err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0].MaxConcurrentRequests != 2 {
		t.Fatalf("OnSettingsApplied callback lost: %+v", applied)
	}
}

func writeWatchedConfig(t *testing.T, path string, payload map[string]any) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	// Atomic replace, exactly like the desktop writer, so the watcher never reads
	// a half-written file.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func TestWatchConfigFileAppliesEditsAndFlagsRestartKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lingma-proxy.json")
	writeWatchedConfig(t, path, map[string]any{"max_concurrent_requests": 6, "api_key": "watched", "host": "0.0.0.0"})
	// Host/Port are startup-only: the file mentions host, so the watcher must log it
	// as restart-required instead of applying it.
	svc := New(Config{MaxConcurrentRequests: 4, APIKey: "old", Host: "127.0.0.1", Port: 8095})
	defer svc.Close()

	var lines []string
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var linesMu sync.Mutex
	record := func(format string, args ...any) {
		linesMu.Lock()
		defer linesMu.Unlock()
		lines = append(lines, strings.TrimSpace(fmt.Sprintf(format, args...)))
	}
	go svc.WatchConfigFile(ctx, path, 5*time.Millisecond, record)

	deadline := time.After(2 * time.Second)
	for svc.MaxConcurrentRequests() != 6 {
		select {
		case <-deadline:
			t.Fatalf("watched config never applied: %v", lines)
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := svc.RuntimeConfig().APIKey; got != "watched" {
		t.Fatalf("api_key = %q, want watched", got)
	}
	if got := svc.RuntimeConfig().Host; got != "127.0.0.1" {
		t.Fatalf("watcher applied a restart-only key: %q", got)
	}

	// A second edit must be picked up as well.
	writeWatchedConfig(t, path, map[string]any{"max_concurrent_requests": 3})
	deadline = time.After(2 * time.Second)
	for svc.MaxConcurrentRequests() != 3 {
		select {
		case <-deadline:
			t.Fatal("second edit ignored")
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	linesMu.Lock()
	joined := strings.Join(lines, "\n")
	linesMu.Unlock()
	if !strings.Contains(joined, "config reloaded") {
		t.Fatalf("no reload log: %q", joined)
	}
	if !strings.Contains(joined, "host") {
		t.Fatalf("restart-only key not reported: %q", joined)
	}
}

func TestWatchConfigFileIgnoresBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lingma-proxy.json")
	writeWatchedConfig(t, path, map[string]any{"max_concurrent_requests": 5})
	svc := New(Config{MaxConcurrentRequests: 4})
	defer svc.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.WatchConfigFile(ctx, path, 5*time.Millisecond, nil)
	deadline := time.After(2 * time.Second)
	for svc.MaxConcurrentRequests() != 5 {
		select {
		case <-deadline:
			t.Fatal("valid file never applied")
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	if got := svc.MaxConcurrentRequests(); got != 5 {
		t.Fatalf("broken file damaged the running config: %d", got)
	}
}
