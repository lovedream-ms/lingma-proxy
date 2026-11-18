package main

import "testing"

// GetMetricsSnapshot must stay safe before the proxy is started, because the
// dashboard polls it on every refresh tick.
func TestGetMetricsSnapshotWithoutServer(t *testing.T) {
	app := &App{}
	snapshot := app.GetMetricsSnapshot()
	if snapshot == nil {
		t.Fatal("expected an empty map, got nil")
	}
	if len(snapshot) != 0 {
		t.Fatalf("expected empty snapshot, got %d keys", len(snapshot))
	}
}
