package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"lingma-ipc-proxy/internal/metrics"
	"lingma-ipc-proxy/internal/observe"
	"lingma-ipc-proxy/internal/version"
)

// protocolForPath maps a request path to the stable protocol label used by
// every metric family. Unknown paths are grouped as "other" so non-LLM
// traffic (health checks, debug endpoints) stays visible but separate.
func protocolForPath(path string) string {
	switch path {
	case "/v1/messages":
		return "anthropic"
	case "/v1/chat/completions", "/api/v1/chat/completions":
		return "openai_chat"
	case "/v1/responses", "/api/v1/responses":
		return "openai_responses"
	default:
		return "other"
	}
}

func isLLMProtocol(protocol string) bool {
	return protocol != "other"
}

// ExportMetrics returns the accumulated metric state so the desktop shell can
// persist it across restarts. Gauges are excluded by the registry snapshot.
func (s *Server) ExportMetrics() metrics.State {
	if s.metrics == nil {
		return metrics.State{}
	}
	return s.metrics.Snapshot()
}

// RestoreMetrics re-seeds the registry from a persisted snapshot. It is called
// once, right after the server is built, before any traffic can be recorded.
func (s *Server) RestoreMetrics(state metrics.State) {
	if s.metrics == nil {
		return
	}
	s.metrics.Restore(state)
}

// observeMetrics is the single choke point that feeds the registry. It is
// called once per recorded request from withRecorder, so no service or
// remote code needs to know that metrics exist.
func (s *Server) observeMetrics(record DebugRequestRecord, duration time.Duration) {
	registry := s.metrics
	if registry == nil {
		return
	}
	protocol := protocolForPath(record.Path)
	trace := record.Trace
	labels := func(extra map[string]string) map[string]string {
		out := make(map[string]string, len(extra)+1)
		for key, value := range extra {
			out[key] = value
		}
		return out
	}
	registry.Add(metrics.RequestsTotal, labels(map[string]string{
		"protocol": protocol,
		"method":   record.Method,
		"status":   strconv.Itoa(record.StatusCode),
	}), 1)
	registry.Observe(metrics.RequestDuration, labels(map[string]string{"protocol": protocol}), duration.Seconds())
	if trace.QueueMS > 0 {
		registry.Observe(metrics.QueueWait, labels(map[string]string{"protocol": protocol}), float64(trace.QueueMS)/1000)
	}
	if trace.FirstActivityMS != nil && *trace.FirstActivityMS >= 0 {
		registry.Observe(metrics.TTFT, labels(map[string]string{"protocol": protocol}), float64(*trace.FirstActivityMS)/1000)
	}
	if trace.ErrorCode != "" {
		registry.Add(metrics.ErrorsTotal, labels(map[string]string{"code": trace.ErrorCode}), 1)
	}
	model := trace.ActualModel
	if model == "" {
		model = trace.RequestedModel
	}
	if model == "" {
		model = "unknown"
	}
	// estimated=true unless some attempt carried real upstream usage. The IPC
	// backend records no attempts at all, so it always counts as estimated.
	estimated := true
	for _, attempt := range trace.UpstreamAttempts {
		if !attempt.UsageEstimated {
			estimated = false
			break
		}
	}
	inputTokens, outputTokens := record.InputTokens, record.OutputTokens
	if isLLMProtocol(protocol) && (inputTokens > 0 || outputTokens > 0) {
		estimatedLabel := "false"
		if estimated {
			estimatedLabel = "true"
		}
		if inputTokens > 0 {
			registry.Add(metrics.TokensTotal, labels(map[string]string{
				"model": model, "direction": "input", "estimated": estimatedLabel,
			}), float64(inputTokens))
		}
		if outputTokens > 0 {
			registry.Add(metrics.TokensTotal, labels(map[string]string{
				"model": model, "direction": "output", "estimated": estimatedLabel,
			}), float64(outputTokens))
		}
	}
	for index, attempt := range trace.UpstreamAttempts {
		attemptModel := attempt.Model
		if attemptModel == "" {
			attemptModel = model
		}
		registry.Add(metrics.UpstreamAttemptsTotal, labels(map[string]string{
			"model": attemptModel, "outcome": attempt.Outcome,
		}), 1)
		registry.Add(metrics.UpstreamResultsTotal, labels(map[string]string{
			"result": classifyUpstreamAttempt(attempt, index, len(trace.UpstreamAttempts), record),
		}), 1)
	}
	// Same-model retries are emitted by the remote client as retry_wait trace
	// events; counting them here keeps service and remote code metric-agnostic.
	for _, event := range trace.Events {
		if event.Stage == "retry_wait" {
			registry.Add(metrics.UpstreamRetries, labels(map[string]string{"protocol": protocol}), 1)
		}
	}
	if !isLLMProtocol(protocol) {
		return
	}
	outcome := "ok"
	if record.StatusCode >= 400 || record.Diagnosis.Status == "error" {
		outcome = "error"
	}
	registry.Add(metrics.LLMRequestsTotal, labels(map[string]string{
		"protocol": protocol, "model": model, "outcome": outcome,
	}), 1)
	// Coarse hourly ring for the dashboard card (Prometheus counters cannot
	// express "today" or "per hour" without a recording window).
	hour := time.Now().Unix() / 3600
	if stamp, err := time.Parse(time.RFC3339, record.Time); err == nil {
		hour = stamp.Unix() / 3600
	}
	timeout := 0
	if record.Diagnosis.Code == "timeout" || record.Diagnosis.Code == "queue_timeout" ||
		record.StatusCode == http.StatusRequestTimeout || record.StatusCode == http.StatusGatewayTimeout {
		timeout = 1
	}
	success := 0
	if outcome == "ok" {
		success = 1
	}
	registry.AddHour(hour, protocol, 1, int64(success), int64(timeout), int64(inputTokens), int64(outputTokens))
}

// classifyUpstreamAttempt maps one recorded upstream attempt onto the
// dashboard vocabulary: success | retry | fallback | rate_limited | failed.
func classifyUpstreamAttempt(attempt observe.UpstreamAttempt, index, total int, record DebugRequestRecord) string {
	if attempt.Outcome == "accepted" {
		if attempt.Phase == "repair" {
			return "retry"
		}
		return "success"
	}
	// Rejected attempts: 429 detection must not rely on sanitized bodies.
	if record.StatusCode == http.StatusTooManyRequests ||
		record.Diagnosis.Code == "rate_limited" ||
		strings.Contains(attempt.Error, "status 429") {
		return "rate_limited"
	}
	if index+1 < total {
		return "fallback"
	}
	return "failed"
}

// updateLiveGauges recomputes the scrape-time gauges: in-flight phases,
// semaphore capacity, runtime numbers and build info.
func (s *Server) updateLiveGauges() {
	registry := s.metrics
	if registry == nil {
		return
	}
	phases := map[string]float64{"queued": 0, "upstream": 0, "generating": 0}
	s.activeMu.Lock()
	for _, trace := range s.active {
		switch trace.Snapshot().Stage {
		case "generating":
			phases["generating"]++
		case "upstream":
			phases["upstream"]++
		default:
			phases["queued"]++
		}
	}
	s.activeMu.Unlock()
	for phase, value := range phases {
		registry.Set(metrics.InflightRequests, map[string]string{"phase": phase}, value)
	}
	registry.Set(metrics.SemaphoreCapacity, nil, float64(s.limiter.capacity()))
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	registry.Set(metrics.RuntimeGoroutines, nil, float64(runtime.NumGoroutine()))
	registry.Set(metrics.RuntimeHeapAlloc, nil, float64(mem.HeapAlloc))
	registry.Set(metrics.RuntimeUptime, nil, time.Since(registry.StartedAt()).Seconds())
	backend := "ipc"
	if state := s.svc.State(); state.Transport != "" {
		backend = state.Transport
	}
	registry.Set(metrics.BuildInfo, map[string]string{
		"version": version.Version,
		"backend": backend,
	}, 1)
}

// handleMetrics serves the Prometheus text exposition by default and a
// dashboard-oriented JSON snapshot via ?format=json. Access control is
// inherited: /metrics is listed in isDebugInspectionPath, so it requires the
// admin key (or a loopback request authorized by the API key).
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.metrics == nil {
		http.Error(w, "metrics unavailable", http.StatusInternalServerError)
		return
	}
	if r.URL.Query().Get("format") == "json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.MetricsSnapshot())
		return
	}
	s.updateLiveGauges()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(s.metrics.Encode()))
}

// MetricsSnapshot builds the card-oriented JSON view. It is consumed both by
// ?format=json and by the desktop binding GetMetricsSnapshot.
func (s *Server) MetricsSnapshot() map[string]any {
	registry := s.metrics
	if registry == nil {
		return map[string]any{}
	}
	s.updateLiveGauges()
	now := time.Now()
	today := now.Format("2006-01-02")
	var todayRequests, todaySuccess, todayTimeout int64
	todayProtocols := map[string]int64{}
	hours := registry.Hours()
	hourly := make([]map[string]any, 0, len(hours))
	for _, bucket := range hours {
		start := time.Unix(bucket.Hour*3600, 0)
		if start.Format("2006-01-02") == today {
			todayRequests += bucket.Requests
			todaySuccess += bucket.Success
			todayTimeout += bucket.Timeout
			for protocol, count := range bucket.Protocols {
				todayProtocols[protocol] += count
			}
		}
		hourly = append(hourly, map[string]any{
			"hour":     bucket.Hour,
			"label":    fmt.Sprintf("%d时", start.Hour()),
			"requests": bucket.Requests,
			"success":  bucket.Success,
			"timeout":  bucket.Timeout,
			"input":    bucket.Input,
			"output":   bucket.Output,
		})
	}
	var tokensIn, tokensOut, tokensEstimated int64
	for _, sample := range registry.Series(metrics.TokensTotal) {
		tokens := int64(sample.Value)
		if sample.Labels["direction"] == "output" {
			tokensOut += tokens
		} else {
			tokensIn += tokens
		}
		if sample.Labels["estimated"] == "true" {
			tokensEstimated += tokens
		}
	}
	estimatedShare := 0.0
	if tokensIn+tokensOut > 0 {
		estimatedShare = float64(tokensEstimated) / float64(tokensIn+tokensOut)
	}
	modelCounts := map[string]int64{}
	for _, sample := range registry.Series(metrics.LLMRequestsTotal) {
		modelCounts[sample.Labels["model"]] += int64(sample.Value)
	}
	type modelRow struct {
		Model    string
		Requests int64
	}
	rows := make([]modelRow, 0, len(modelCounts))
	for model, count := range modelCounts {
		rows = append(rows, modelRow{Model: model, Requests: count})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Requests != rows[j].Requests {
			return rows[i].Requests > rows[j].Requests
		}
		return rows[i].Model < rows[j].Model
	})
	models := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		models = append(models, map[string]any{"model": row.Model, "requests": row.Requests})
	}
	upstream := map[string]int64{"success": 0, "retry": 0, "fallback": 0, "rate_limited": 0, "failed": 0}
	upstreamTotal := int64(0)
	for _, sample := range registry.Series(metrics.UpstreamResultsTotal) {
		count := int64(sample.Value)
		upstreamTotal += count
		key := sample.Labels["result"]
		if _, ok := upstream[key]; ok {
			upstream[key] += count
		}
	}
	errors := map[string]int64{}
	for _, sample := range registry.Series(metrics.ErrorsTotal) {
		errors[sample.Labels["code"]] += int64(sample.Value)
	}
	inflight := map[string]int64{"queued": 0, "upstream": 0, "generating": 0}
	for _, sample := range registry.GaugeSeries(metrics.InflightRequests) {
		key := sample.Labels["phase"]
		if _, ok := inflight[key]; ok {
			inflight[key] = int64(sample.Value)
		}
	}
	backend := ""
	buildVersion := version.Version
	for _, sample := range registry.GaugeSeries(metrics.BuildInfo) {
		backend = sample.Labels["backend"]
		if sample.Labels["version"] != "" {
			buildVersion = sample.Labels["version"]
		}
	}
	return map[string]any{
		"generatedAt":   now.Format(time.RFC3339),
		"build":         map[string]any{"version": buildVersion, "backend": backend},
		"uptimeSeconds": time.Since(registry.StartedAt()).Seconds(),
		"concurrency": map[string]any{
			"capacity": s.limiter.capacity(),
			"inflight": inflight,
		},
		"today": map[string]any{
			"requests":  todayRequests,
			"success":   todaySuccess,
			"failed":    todayRequests - todaySuccess,
			"timeout":   todayTimeout,
			"protocols": todayProtocols,
		},
		"totals": map[string]any{
			"requests":       int64(registry.Sum(metrics.RequestsTotal)),
			"tokensIn":       tokensIn,
			"tokensOut":      tokensOut,
			"estimatedShare": estimatedShare,
		},
		"latency": map[string]any{
			"ttftP50":     registry.Quantile(metrics.TTFT, 0.5),
			"ttftP95":     registry.Quantile(metrics.TTFT, 0.95),
			"queueP50":    registry.Quantile(metrics.QueueWait, 0.5),
			"queueP95":    registry.Quantile(metrics.QueueWait, 0.95),
			"durationP50": registry.Quantile(metrics.RequestDuration, 0.5),
			"durationP95": registry.Quantile(metrics.RequestDuration, 0.95),
		},
		"hourly": hourly,
		"models": models,
		"upstream": map[string]any{
			"total":  upstreamTotal,
			"counts": upstream,
			// retries is a different axis from counts: it counts extra same-model
			// attempts, not the outcome of an attempt.
			"retries": int64(registry.Sum(metrics.UpstreamRetries)),
		},
		"errors": errors,
	}
}
