package metrics

// Metric families used by the proxy. Labels are documented in the HELP text
// of the Prometheus exposition output; the dashboard card reads the same
// registry through the httpapi snapshot adapter.
var (
	// RequestsTotal counts completed requests; labels: protocol, method, status.
	RequestsTotal = &Counter{
		Name: "lingma_proxy_requests_total",
		Help: "Completed proxy requests by protocol, method and status code.",
	}
	// RequestDuration tracks end-to-end duration; label: protocol.
	RequestDuration = &Histogram{
		Name:    "lingma_proxy_request_duration_seconds",
		Help:    "End-to-end request duration in seconds.",
		Buckets: LatencyBuckets,
	}
	// QueueWait tracks concurrency-slot waits; label: protocol.
	QueueWait = &Histogram{
		Name:    "lingma_proxy_queue_wait_seconds",
		Help:    "Time spent waiting for a concurrency slot in seconds.",
		Buckets: LatencyBuckets,
	}
	// TTFT tracks time to first streamed activity; label: protocol.
	TTFT = &Histogram{
		Name:    "lingma_proxy_time_to_first_token_seconds",
		Help:    "Time until the first streamed token in seconds (streaming requests only).",
		Buckets: LatencyBuckets,
	}
	// TokensTotal counts consumed tokens; labels: model, direction, estimated.
	TokensTotal = &Counter{
		Name: "lingma_proxy_tokens_total",
		Help: "Tokens consumed by model and direction; estimated=true marks locally estimated counts.",
	}
	// UpstreamAttemptsTotal counts upstream attempts; labels: model, outcome.
	UpstreamAttemptsTotal = &Counter{
		Name: "lingma_proxy_upstream_attempts_total",
		Help: "Upstream attempts by model and raw outcome (accepted|rejected).",
	}
	// UpstreamResultsTotal classifies attempts for the dashboard; label: result.
	UpstreamResultsTotal = &Counter{
		Name: "lingma_proxy_upstream_results_total",
		Help: "Upstream attempts classified as success, retry, fallback, rate_limited or failed.",
	}
	// UpstreamRetries counts same-model retries scheduled after a transient failure; label: protocol.
	UpstreamRetries = &Counter{
		Name: "lingma_proxy_upstream_retries_total",
		Help: "Same-model retries scheduled after a transient upstream failure, by protocol.",
	}
	// ErrorsTotal counts traced error codes; label: code.
	ErrorsTotal = &Counter{
		Name: "lingma_proxy_errors_total",
		Help: "Requests that ended with a traced error code.",
	}
	// LLMRequestsTotal counts LLM-facing requests; labels: protocol, model, outcome.
	LLMRequestsTotal = &Counter{
		Name: "lingma_proxy_llm_requests_total",
		Help: "LLM-facing requests by protocol, model and outcome (ok|error).",
	}
	// InflightRequests is computed at scrape time; label: phase.
	InflightRequests = &Gauge{
		Name: "lingma_proxy_inflight_requests",
		Help: "Requests currently in flight by phase (queued|upstream|generating).",
	}
	// SemaphoreCapacity is the configured concurrency limit.
	SemaphoreCapacity = &Gauge{
		Name: "lingma_proxy_semaphore_capacity",
		Help: "Configured maximum number of concurrent upstream requests.",
	}
	// BuildInfo carries version labels; labels: version, backend.
	BuildInfo = &Gauge{
		Name: "lingma_proxy_build_info",
		Help: "Constant 1 carrying the proxy version and active backend as labels.",
	}
	RuntimeGoroutines = &Gauge{
		Name: "lingma_proxy_runtime_goroutines",
		Help: "Current number of goroutines in the proxy process.",
	}
	RuntimeHeapAlloc = &Gauge{
		Name: "lingma_proxy_runtime_heap_alloc_bytes",
		Help: "Bytes of allocated heap objects in the proxy process.",
	}
	RuntimeUptime = &Gauge{
		Name: "lingma_proxy_runtime_uptime_seconds",
		Help: "Seconds since the metrics registry was created (process lifetime).",
	}
)
