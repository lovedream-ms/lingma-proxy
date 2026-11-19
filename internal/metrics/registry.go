// Package metrics provides a small self-contained Prometheus-style metric
// registry. It exists so the proxy can expose cumulative operational counters
// without pulling in prometheus/client_golang (and its transitive dependency
// tree) and so the desktop dashboard can read the same numbers in-process.
//
// The registry is intentionally minimal: fixed metric families declared at
// package level, labelled series stored per family, histogram buckets chosen
// for LLM request latency, and a bounded hourly ring used by the dashboard.
package metrics

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	kindCounter   = "counter"
	kindHistogram = "histogram"
	kindGauge     = "gauge"

	// maxHourBuckets bounds the hourly ring kept for the dashboard card.
	maxHourBuckets = 48
)

// LatencyBuckets covers sub-second queue waits up to ten-minute generations,
// which is the realistic range for proxied LLM traffic.
var LatencyBuckets = []float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600}

// Counter is a monotonically increasing labelled metric family.
type Counter struct {
	Name string
	Help string
}

// Gauge is a labelled metric family whose value can move in both directions.
type Gauge struct {
	Name string
	Help string
}

// Histogram is a labelled distribution family with fixed bucket boundaries.
type Histogram struct {
	Name    string
	Help    string
	Buckets []float64
}

// Sample is a single labelled series value returned to callers that compute
// dashboard views from the registry.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// HourBucket accumulates coarse hourly totals. Prometheus counters cannot
// express "today" or "per hour", so the dashboard card reads this ring.
type HourBucket struct {
	Hour      int64            `json:"hour"`
	Requests  int64            `json:"requests"`
	Success   int64            `json:"success"`
	Timeout   int64            `json:"timeout,omitempty"`
	Protocols map[string]int64 `json:"protocols,omitempty"`
	Input     int64            `json:"input"`
	Output    int64            `json:"output"`
}

type seriesData struct {
	labels map[string]string
	value  float64
	// counts holds cumulative bucket counts, len == len(buckets)+1.
	counts []float64
}

// Registry stores metric series and encodes them in the Prometheus text
// exposition format (version 0.0.4). It is safe for concurrent use.
type Registry struct {
	mu      sync.Mutex
	kinds   map[string]string
	helps   map[string]string
	bounds  map[string][]float64
	series  map[string]map[string]*seriesData
	hours   map[int64]*HourBucket
	started time.Time
}

// NewRegistry returns an empty registry stamped with the current time.
func NewRegistry() *Registry {
	registry := &Registry{
		kinds:   map[string]string{},
		helps:   map[string]string{},
		bounds:  map[string][]float64{},
		series:  map[string]map[string]*seriesData{},
		hours:   map[int64]*HourBucket{},
		started: time.Now(),
	}
	registry.declareFamilies()
	return registry
}

// StartedAt reports when the registry (i.e. the proxy process) began counting.
func (r *Registry) StartedAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started
}

func (r *Registry) declare(name, help, kind string, bounds []float64) {
	if _, ok := r.kinds[name]; ok {
		return
	}
	r.kinds[name] = kind
	r.helps[name] = help
	r.bounds[name] = bounds
}

func (r *Registry) seriesFor(name string, labels map[string]string) *seriesData {
	family := r.series[name]
	if family == nil {
		family = map[string]*seriesData{}
		r.series[name] = family
	}
	key := seriesKey(labels)
	data := family[key]
	if data == nil {
		data = &seriesData{labels: cloneLabels(labels)}
		family[key] = data
	}
	return data
}

// Add increments a counter series.
func (r *Registry) Add(c *Counter, labels map[string]string, delta float64) {
	if delta == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.declare(c.Name, c.Help, kindCounter, nil)
	r.seriesFor(c.Name, labels).value += delta
}

// Set assigns a gauge series value.
func (r *Registry) Set(g *Gauge, labels map[string]string, value float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.declare(g.Name, g.Help, kindGauge, nil)
	r.seriesFor(g.Name, labels).value = value
}

// Observe records one sample into a histogram series.
func (r *Registry) Observe(h *Histogram, labels map[string]string, value float64) {
	if math.IsNaN(value) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.declare(h.Name, h.Help, kindHistogram, h.Buckets)
	data := r.seriesFor(h.Name, labels)
	if len(data.counts) == 0 {
		data.counts = make([]float64, len(h.Buckets)+1)
	}
	for i, bound := range h.Buckets {
		if value <= bound {
			data.counts[i]++
		}
	}
	data.counts[len(h.Buckets)]++
	data.value += value
}

// Sum returns the total value of every series in a counter family.
func (r *Registry) Sum(c *Counter) float64 {
	return r.sumOf(c.Name)
}

// SumGauge returns the total value of every series in a gauge family.
func (r *Registry) SumGauge(g *Gauge) float64 {
	return r.sumOf(g.Name)
}

func (r *Registry) sumOf(name string) float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	var total float64
	for _, data := range r.series[name] {
		total += data.value
	}
	return total
}

// Value returns the value of one labelled series, or 0 when absent.
func (r *Registry) Value(c *Counter, labels map[string]string) float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if data := r.series[c.Name][seriesKey(labels)]; data != nil {
		return data.value
	}
	return 0
}

// Series lists every labelled series of a counter family.
func (r *Registry) Series(c *Counter) []Sample {
	return r.seriesOf(c.Name)
}

// GaugeSeries lists every labelled series of a gauge family.
func (r *Registry) GaugeSeries(g *Gauge) []Sample {
	return r.seriesOf(g.Name)
}

func (r *Registry) seriesOf(name string) []Sample {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Sample, 0, len(r.series[name]))
	for _, data := range r.series[name] {
		out = append(out, Sample{Labels: cloneLabels(data.labels), Value: data.value})
	}
	sort.Slice(out, func(i, j int) bool {
		return seriesKey(out[i].Labels) < seriesKey(out[j].Labels)
	})
	return out
}

// Quantile merges every series of a histogram family and returns the
// Prometheus-style linear interpolation at q. It reports 0 when nothing has
// been observed and caps at the highest finite bucket when the sample falls
// into the +Inf bucket.
func (r *Registry) Quantile(h *Histogram, q float64) float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return quantileLocked(r, h.Name, q)
}

func quantileLocked(r *Registry, name string, q float64) float64 {
	bounds := r.bounds[name]
	if len(bounds) == 0 {
		return 0
	}
	merged := make([]float64, len(bounds)+1)
	for _, data := range r.series[name] {
		if len(data.counts) != len(merged) {
			continue
		}
		for i, c := range data.counts {
			merged[i] += c
		}
	}
	count := merged[len(bounds)]
	if count <= 0 {
		return 0
	}
	if q <= 0 {
		return 0
	}
	if q > 1 {
		q = 1
	}
	rank := q * count
	var prev float64
	for i, cum := range merged {
		if cum < rank {
			prev = cum
			continue
		}
		if i == len(bounds) {
			return bounds[len(bounds)-1]
		}
		lower := 0.0
		if i > 0 {
			lower = bounds[i-1]
		}
		upper := bounds[i]
		if cum == prev {
			return upper
		}
		return lower + (upper-lower)*(rank-prev)/(cum-prev)
	}
	return bounds[len(bounds)-1]
}

// AddHour accumulates the coarse hourly totals used by the dashboard card.
func (r *Registry) AddHour(hour int64, protocol string, requests, success, timeout, input, output int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	bucket := r.hours[hour]
	if bucket == nil {
		bucket = &HourBucket{Hour: hour, Protocols: map[string]int64{}}
		r.hours[hour] = bucket
		r.pruneHoursLocked()
	}
	bucket.Requests += requests
	bucket.Success += success
	bucket.Timeout += timeout
	bucket.Input += input
	bucket.Output += output
	if protocol != "" && requests > 0 {
		bucket.Protocols[protocol] += requests
	}
}

// Hours returns the retained hourly buckets in ascending order.
func (r *Registry) Hours() []HourBucket {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]HourBucket, 0, len(r.hours))
	for _, bucket := range r.hours {
		out = append(out, *cloneHour(bucket))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Hour < out[j].Hour })
	return out
}

func (r *Registry) pruneHoursLocked() {
	if len(r.hours) <= maxHourBuckets {
		return
	}
	var newest int64
	for hour := range r.hours {
		if hour > newest {
			newest = hour
		}
	}
	limit := newest - maxHourBuckets + 1
	for hour := range r.hours {
		if hour < limit {
			delete(r.hours, hour)
		}
	}
}

func cloneHour(bucket *HourBucket) *HourBucket {
	clone := *bucket
	clone.Protocols = map[string]int64{}
	for key, value := range bucket.Protocols {
		clone.Protocols[key] = value
	}
	return &clone
}

// Encode renders every family in the Prometheus text exposition format.
func (r *Registry) Encode() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.kinds))
	for name := range r.kinds {
		names = append(names, name)
	}
	sort.Strings(names)
	var builder strings.Builder
	for _, name := range names {
		family := r.series[name]
		if len(family) == 0 {
			continue
		}
		builder.WriteString("# HELP ")
		builder.WriteString(name)
		builder.WriteByte(' ')
		builder.WriteString(r.helps[name])
		builder.WriteByte('\n')
		builder.WriteString("# TYPE ")
		builder.WriteString(name)
		builder.WriteByte(' ')
		builder.WriteString(r.kinds[name])
		builder.WriteByte('\n')
		keys := make([]string, 0, len(family))
		for key := range family {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		bounds := r.bounds[name]
		for _, key := range keys {
			data := family[key]
			if r.kinds[name] != kindHistogram {
				builder.WriteString(name)
				builder.WriteString(renderLabels(data.labels))
				builder.WriteByte(' ')
				builder.WriteString(formatValue(data.value))
				builder.WriteByte('\n')
				continue
			}
			var cum float64
			for i, bound := range bounds {
				if len(data.counts) == len(bounds)+1 {
					cum = data.counts[i]
				}
				builder.WriteString(name)
				builder.WriteString("_bucket")
				builder.WriteString(renderLabels(data.labels, "le", formatBound(bound)))
				builder.WriteByte(' ')
				builder.WriteString(formatValue(cum))
				builder.WriteByte('\n')
			}
			if len(data.counts) == len(bounds)+1 {
				cum = data.counts[len(bounds)]
			}
			builder.WriteString(name)
			builder.WriteString("_bucket")
			builder.WriteString(renderLabels(data.labels, "le", "+Inf"))
			builder.WriteByte(' ')
			builder.WriteString(formatValue(cum))
			builder.WriteByte('\n')
			builder.WriteString(name)
			builder.WriteString("_sum")
			builder.WriteString(renderLabels(data.labels))
			builder.WriteByte(' ')
			builder.WriteString(formatValue(data.value))
			builder.WriteByte('\n')
			builder.WriteString(name)
			builder.WriteString("_count")
			builder.WriteString(renderLabels(data.labels))
			builder.WriteByte(' ')
			builder.WriteString(formatValue(cum))
			builder.WriteByte('\n')
		}
	}
	return builder.String()
}

// renderLabels writes the Prometheus label map. The optional extra pairs (used
// for the histogram "le" label) are merged before sorting so every label
// stays in lexicographic order, as the exposition format requires.
func renderLabels(labels map[string]string, extra ...string) string {
	merged := cloneLabels(labels)
	for i := 0; i+1 < len(extra); i += 2 {
		merged[extra[i]] = extra[i+1]
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, key+"=\""+escapeLabelValue(merged[key])+"\"")
	}
	if len(pairs) == 0 {
		return ""
	}
	return "{" + strings.Join(pairs, ",") + "}"
}

func seriesKey(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var builder strings.Builder
	for index, key := range keys {
		if index > 0 {
			builder.WriteByte(',')
		}
		builder.WriteString(key)
		builder.WriteByte('=')
		builder.WriteString(labels[key])
	}
	return builder.String()
}

func cloneLabels(labels map[string]string) map[string]string {
	out := make(map[string]string, len(labels))
	for key, value := range labels {
		out[key] = value
	}
	return out
}

func escapeLabelValue(value string) string {
	if !strings.ContainsAny(value, "\\\"\n") {
		return value
	}
	var builder strings.Builder
	builder.Grow(len(value) + 2)
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '\\':
			builder.WriteString("\\\\")
		case '"':
			builder.WriteString("\\\"")
		case '\n':
			builder.WriteString("\\n")
		default:
			builder.WriteByte(value[i])
		}
	}
	return builder.String()
}

func formatValue(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return strconv.FormatFloat(value, 'g', -1, 64)
	}
	if value == math.Trunc(value) && math.Abs(value) < 1e15 {
		return strconv.FormatInt(int64(value), 10)
	}
	return strconv.FormatFloat(value, 'g', -1, 64)
}

func formatBound(bound float64) string {
	return strconv.FormatFloat(bound, 'g', -1, 64)
}
