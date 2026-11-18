package metrics

import (
	"strings"
	"sync"
	"testing"
)

func TestRegistryCounterAndEncode(t *testing.T) {
	r := NewRegistry()
	c := &Counter{Name: "test_requests_total", Help: "Test counter."}
	r.Add(c, map[string]string{"protocol": "anthropic", "status": "200"}, 1)
	r.Add(c, map[string]string{"protocol": "anthropic", "status": "200"}, 2)
	r.Add(c, map[string]string{"protocol": "openai_chat", "status": "500"}, 1)
	if got := r.Sum(c); got != 4 {
		t.Fatalf("sum = %v, want 4", got)
	}
	if got := r.Value(c, map[string]string{"protocol": "anthropic", "status": "200"}); got != 3 {
		t.Fatalf("value = %v, want 3", got)
	}
	text := r.Encode()
	for _, want := range []string{
		"# HELP test_requests_total Test counter.",
		"# TYPE test_requests_total counter",
		"test_requests_total{protocol=\"anthropic\",status=\"200\"} 3",
		"test_requests_total{protocol=\"openai_chat\",status=\"500\"} 1",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("encoded text missing %q:\n%s", want, text)
		}
	}
}

func TestRegistryHistogramQuantile(t *testing.T) {
	r := NewRegistry()
	h := &Histogram{Name: "test_seconds", Help: "Test histogram.", Buckets: []float64{1, 2, 5}}
	for _, v := range []float64{0.5, 1.5, 1.5, 3, 9} {
		r.Observe(h, map[string]string{"protocol": "anthropic"}, v)
	}
	text := r.Encode()
	for _, want := range []string{
		"# TYPE test_seconds histogram",
		"test_seconds_bucket{le=\"1\",protocol=\"anthropic\"} 1",
		"test_seconds_bucket{le=\"2\",protocol=\"anthropic\"} 3",
		"test_seconds_bucket{le=\"5\",protocol=\"anthropic\"} 4",
		"test_seconds_bucket{le=\"+Inf\",protocol=\"anthropic\"} 5",
		"test_seconds_count{protocol=\"anthropic\"} 5",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("histogram text missing %q:\n%s", want, text)
		}
	}
	// Median falls inside the [1,2] bucket: linear interpolation between 1 and 2.
	if q := r.Quantile(h, 0.5); q < 1 || q > 2 {
		t.Fatalf("p50 = %v, want within [1,2]", q)
	}
	// Samples above the last bucket cap at the highest finite bound.
	if q := r.Quantile(h, 0.95); q != 5 {
		t.Fatalf("p95 = %v, want 5 (capped at highest bound)", q)
	}
	if q := r.Quantile(&Histogram{Name: "missing"}, 0.5); q != 0 {
		t.Fatalf("quantile of unknown family = %v, want 0", q)
	}
}

func TestRegistryLabelEscaping(t *testing.T) {
	r := NewRegistry()
	c := &Counter{Name: "test_quotes_total", Help: "Escaping."}
	r.Add(c, map[string]string{"code": "a\"b\\c\nd"}, 1)
	text := r.Encode()
	if !strings.Contains(text, "test_quotes_total{code=\"a\\\"b\\\\c\\nd\"} 1") {
		t.Fatalf("escaping wrong:\n%s", text)
	}
}

func TestRegistryHourRing(t *testing.T) {
	r := NewRegistry()
	base := int64(1000)
	for i := int64(0); i < maxHourBuckets+10; i++ {
		r.AddHour(base+i, "anthropic", 1, 1, 0, 10, 5)
	}
	hours := r.Hours()
	if len(hours) != maxHourBuckets {
		t.Fatalf("ring size = %d, want %d", len(hours), maxHourBuckets)
	}
	if hours[0].Hour != base+10 {
		t.Fatalf("oldest hour = %d, want %d", hours[0].Hour, base+10)
	}
	last := hours[len(hours)-1]
	if last.Requests != 1 || last.Input != 10 || last.Protocols["anthropic"] != 1 {
		t.Fatalf("last bucket wrong: %+v", last)
	}
	// Mutating the returned map must not corrupt the stored bucket.
	last.Protocols["anthropic"] = 99
	if again := r.Hours()[len(hours)-1].Protocols["anthropic"]; again != 1 {
		t.Fatalf("hours not isolated: %d", again)
	}
}

func TestRegistryConcurrentUse(t *testing.T) {
	r := NewRegistry()
	c := &Counter{Name: "conc_total", Help: "Concurrency."}
	h := &Histogram{Name: "conc_seconds", Help: "Concurrency.", Buckets: LatencyBuckets}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for n := 0; n < 50; n++ {
				r.Add(c, map[string]string{"worker": strings.Repeat("x", i+1)}, 1)
				r.Observe(h, map[string]string{"worker": strings.Repeat("x", i+1)}, float64(n))
				r.AddHour(int64(n), "other", 1, 1, 0, 1, 1)
				_ = r.Encode()
				_ = r.Quantile(h, 0.9)
				_ = r.Hours()
			}
		}(i)
	}
	wg.Wait()
	if got := r.Sum(c); got != 400 {
		t.Fatalf("sum = %v, want 400", got)
	}
}
