package main

// GetMetricsSnapshot exposes the cumulative /metrics view to the desktop
// dashboard. It reads the same registry that backs GET /metrics?format=json,
// so the card and any Prometheus scrape always agree. Returns an empty object
// while the proxy is stopped.
func (a *App) GetMetricsSnapshot() map[string]any {
	a.mu.RLock()
	server := a.server
	a.mu.RUnlock()
	if server == nil {
		return map[string]any{}
	}
	return server.MetricsSnapshot()
}
