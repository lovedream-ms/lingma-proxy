package metrics

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestRegistrySnapshotRestore covers the desktop persistence path: a snapshot
// must survive JSON round-tripping and re-seed a fresh registry without
// moving any counter backwards.
func TestRegistrySnapshotRestore(t *testing.T) {
	registry := NewRegistry()
	registry.Add(RequestsTotal, map[string]string{"protocol": "anthropic", "method": "POST", "status": "200"}, 3)
	registry.Add(TokensTotal, map[string]string{"model": "qwen", "direction": "input", "estimated": "false"}, 120)
	registry.Observe(RequestDuration, map[string]string{"protocol": "anthropic"}, 0.4)
	registry.Observe(RequestDuration, map[string]string{"protocol": "anthropic"}, 7)
	registry.AddHour(500000, "anthropic", 2, 2, 0, 100, 20)
	registry.Set(SemaphoreCapacity, nil, 4)

	encoded, err := json.Marshal(registry.Snapshot())
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	var restored State
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}

	fresh := NewRegistry()
	fresh.Restore(restored)
	if got := fresh.Value(RequestsTotal, map[string]string{"protocol": "anthropic", "method": "POST", "status": "200"}); got != 3 {
		t.Fatalf("restored counter = %v, want 3", got)
	}
	if got := fresh.Value(TokensTotal, map[string]string{"model": "qwen", "direction": "input", "estimated": "false"}); got != 120 {
		t.Fatalf("restored tokens = %v, want 120", got)
	}
	if got := fresh.Quantile(RequestDuration, 0.5); got <= 0 {
		t.Fatalf("restored histogram quantile = %v, want > 0", got)
	}
	hours := fresh.Hours()
	if len(hours) != 1 || hours[0].Input != 100 || hours[0].Requests != 2 {
		t.Fatalf("restored hours = %+v, want one bucket with 2 requests / 100 input", hours)
	}
	// Gauges describe live state, so they must not be persisted.
	if strings.Contains(string(encoded), "lingma_proxy_semaphore_capacity") {
		t.Fatalf("snapshot leaked a gauge into %s", encoded)
	}
}

// TestRegistryRestoreIsMonotonic proves a stale snapshot cannot undo traffic
// that the current process already recorded.
func TestRegistryRestoreIsMonotonic(t *testing.T) {
	old := NewRegistry()
	old.Add(RequestsTotal, map[string]string{"protocol": "other", "method": "GET", "status": "200"}, 5)

	current := NewRegistry()
	current.Add(RequestsTotal, map[string]string{"protocol": "other", "method": "GET", "status": "200"}, 8)
	current.Restore(old.Snapshot())
	if got := current.Value(RequestsTotal, map[string]string{"protocol": "other", "method": "GET", "status": "200"}); got != 8 {
		t.Fatalf("counter after restoring older state = %v, want 8", got)
	}

	// A newer snapshot still wins, and restoring it twice must not double-count.
	newer := NewRegistry()
	newer.Add(RequestsTotal, map[string]string{"protocol": "other", "method": "GET", "status": "200"}, 12)
	payload := newer.Snapshot()
	current.Restore(payload)
	current.Restore(payload)
	if got := current.Value(RequestsTotal, map[string]string{"protocol": "other", "method": "GET", "status": "200"}); got != 12 {
		t.Fatalf("counter after repeated restore = %v, want 12", got)
	}
}

// TestRegistryMergeHourKeepsLarger covers the hourly ring merge rule.
func TestRegistryMergeHourKeepsLarger(t *testing.T) {
	registry := NewRegistry()
	registry.AddHour(600000, "openai_chat", 4, 4, 0, 40, 8)
	registry.Restore(State{Hours: []HourBucket{{Hour: 600000, Requests: 2, Success: 2, Input: 10, Output: 1}}})
	registry.Restore(State{Hours: []HourBucket{{Hour: 600000, Requests: 9, Success: 8, Timeout: 1, Protocols: map[string]int64{"openai_chat": 9}, Input: 90, Output: 18}}})
	hours := registry.Hours()
	if len(hours) != 1 {
		t.Fatalf("hour buckets = %d, want 1", len(hours))
	}
	if hours[0].Requests != 9 || hours[0].Input != 90 || hours[0].Timeout != 1 {
		t.Fatalf("merged hour = %+v, want the larger bucket", hours[0])
	}
}
