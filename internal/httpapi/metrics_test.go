package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lingma-ipc-proxy/internal/service"
)

func metricsGet(t *testing.T, s *Server, target string, header string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr = "127.0.0.1:1234"
	if header != "" {
		req.Header.Set("Authorization", "Bearer "+header)
	}
	rec := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestMetricsEndpointCountsRequests(t *testing.T) {
	server, _ := verifyHarnessServer(t, func(int, map[string]any) []map[string]any {
		return []map[string]any{verifyDelta(map[string]any{"content": "ok"})}
	})
	if body := verifyHarnessRequestBody(t, server, verifyHarnessRequest); !strings.Contains(body, "ok") {
		t.Fatalf("harness reply missing: %s", body)
	}
	code, text := metricsGet(t, server, "/metrics", "")
	if code != http.StatusOK {
		t.Fatalf("metrics status %d: %s", code, text)
	}
	for _, want := range []string{
		"# TYPE lingma_proxy_requests_total counter",
		"lingma_proxy_requests_total{method=\"POST\",protocol=\"openai_chat\",status=\"200\"} 1",
		"# TYPE lingma_proxy_request_duration_seconds histogram",
		"lingma_proxy_llm_requests_total{model=\"kmodel\",outcome=\"ok\",protocol=\"openai_chat\"} 1",
		"lingma_proxy_build_info{backend=\"remote\",version=",
		"lingma_proxy_semaphore_capacity 4",
		"lingma_proxy_upstream_results_total{result=\"success\"} 1",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("metrics text missing %q:\n%s", want, text)
		}
	}
	// Scraping /metrics must not feed the registry, otherwise a Prometheus
	// poll would inflate lingma_proxy_requests_total on every interval.
	_, second := metricsGet(t, server, "/metrics", "")
	if strings.Contains(second, "protocol=\"other\"") {
		t.Fatalf("scrape recorded itself:\n%s", second)
	}
	if !strings.Contains(second, "lingma_proxy_requests_total{method=\"POST\",protocol=\"openai_chat\",status=\"200\"} 1") {
		t.Fatalf("scrape changed recorded counters:\n%s", second)
	}
}

func TestMetricsJSONSnapshot(t *testing.T) {
	server, _ := verifyHarnessServer(t, func(int, map[string]any) []map[string]any {
		return []map[string]any{verifyDelta(map[string]any{"content": "hi"})}
	})
	verifyHarnessRequestBody(t, server, verifyHarnessRequest)
	code, body := metricsGet(t, server, "/metrics?format=json", "")
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	var snapshot map[string]any
	if err := json.Unmarshal([]byte(body), &snapshot); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, body)
	}
	for _, key := range []string{"generatedAt", "build", "today", "totals", "latency", "hourly", "models", "upstream", "errors", "concurrency", "uptimeSeconds"} {
		if _, ok := snapshot[key]; !ok {
			t.Fatalf("snapshot missing %q: %s", key, body)
		}
	}
	today, _ := snapshot["today"].(map[string]any)
	if today["requests"] == nil {
		t.Fatalf("today.requests missing: %s", body)
	}
	models, _ := snapshot["models"].([]any)
	if len(models) == 0 {
		t.Fatalf("models empty: %s", body)
	}
}

func TestMetricsRequiresAdminKey(t *testing.T) {
	server := NewServer("", service.New(service.Config{AdminKey: "secret-admin"}))
	if code, body := metricsGet(t, server, "/metrics", ""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous metrics status %d: %s", code, body)
	}
	if code, body := metricsGet(t, server, "/metrics", "wrong-key"); code != http.StatusUnauthorized {
		t.Fatalf("wrong key metrics status %d: %s", code, body)
	}
	if code, body := metricsGet(t, server, "/metrics", "secret-admin"); code != http.StatusOK {
		t.Fatalf("admin key metrics status %d: %s", code, body)
	}
}
