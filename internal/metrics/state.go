package metrics

import "sort"

// State is the persistence envelope for everything the registry accumulates
// that should survive a restart. Gauges are excluded on purpose: they describe
// live process state (in-flight requests, goroutines, uptime) and are recomputed
// on the next scrape.
type State struct {
	Counters   []CounterState   `json:"counters,omitempty"`
	Histograms []HistogramState `json:"histograms,omitempty"`
	Hours      []HourBucket     `json:"hours,omitempty"`
}

// CounterState is one persisted counter or gauge series.
type CounterState struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
	Value  float64           `json:"value"`
}

// HistogramState is one persisted histogram series: cumulative bucket counts
// (len == len(buckets)+1, the last entry being +Inf) plus the running sum.
type HistogramState struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
	Counts []float64         `json:"counts,omitempty"`
	Sum    float64           `json:"sum"`
}

// Snapshot exports every accumulated counter and histogram series together with
// the hourly ring, so the desktop shell can store them in its app-state file.
func (r *Registry) Snapshot() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	var state State
	names := make([]string, 0, len(r.series))
	for name := range r.series {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		kind := r.kinds[name]
		keys := make([]string, 0, len(r.series[name]))
		for key := range r.series[name] {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			data := r.series[name][key]
			switch kind {
			case kindCounter:
				state.Counters = append(state.Counters, CounterState{Name: name, Labels: cloneLabels(data.labels), Value: data.value})
			case kindHistogram:
				counts := make([]float64, len(data.counts))
				copy(counts, data.counts)
				state.Histograms = append(state.Histograms, HistogramState{Name: name, Labels: cloneLabels(data.labels), Counts: counts, Sum: data.value})
			}
		}
	}
	// Hours() locks the mutex, so copy the ring inline while it is held.
	state.Hours = make([]HourBucket, 0, len(r.hours))
	for _, bucket := range r.hours {
		state.Hours = append(state.Hours, *cloneHour(bucket))
	}
	sort.Slice(state.Hours, func(i, j int) bool { return state.Hours[i].Hour < state.Hours[j].Hour })
	return state
}

// Restore re-seeds the registry from a persisted snapshot. It is monotonic on
// purpose: a series is only written when the restored value is larger than what
// the process already recorded, so restoring twice (or restoring after traffic
// has already flowed) can never move a counter backwards.
func (r *Registry) Restore(state State) {
	r.mu.Lock()
	for _, counter := range state.Counters {
		if r.kinds[counter.Name] != kindCounter {
			continue
		}
		key := seriesKey(counter.Labels)
		data := r.series[counter.Name][key]
		if data == nil {
			data = &seriesData{labels: cloneLabels(counter.Labels)}
			if r.series[counter.Name] == nil {
				r.series[counter.Name] = map[string]*seriesData{}
			}
			r.series[counter.Name][key] = data
		}
		if counter.Value > data.value {
			data.value = counter.Value
		}
	}
	for _, histogram := range state.Histograms {
		if r.kinds[histogram.Name] != kindHistogram {
			continue
		}
		bounds := r.bounds[histogram.Name]
		if len(bounds) == 0 {
			continue
		}
		key := seriesKey(histogram.Labels)
		data := r.series[histogram.Name][key]
		if data == nil {
			data = &seriesData{labels: cloneLabels(histogram.Labels), counts: make([]float64, len(bounds)+1)}
			if r.series[histogram.Name] == nil {
				r.series[histogram.Name] = map[string]*seriesData{}
			}
			r.series[histogram.Name][key] = data
		}
		if len(data.counts) != len(bounds)+1 {
			data.counts = make([]float64, len(bounds)+1)
		}
		if len(histogram.Counts) != len(bounds)+1 {
			continue
		}
		if histogram.Counts[len(bounds)] <= data.counts[len(bounds)] {
			continue
		}
		copy(data.counts, histogram.Counts)
		data.value = histogram.Sum
	}
	r.mu.Unlock()
	for _, bucket := range state.Hours {
		r.mergeHour(bucket)
	}
}

// mergeHour folds one persisted hourly bucket into the ring, keeping whichever
// entry recorded more requests when the current process already has that hour.
func (r *Registry) mergeHour(bucket HourBucket) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing := r.hours[bucket.Hour]; existing != nil {
		if bucket.Requests <= existing.Requests {
			return
		}
	}
	r.hours[bucket.Hour] = cloneHour(&bucket)
	r.pruneHoursLocked()
}

// declareFamilies pre-registers every known metric family so a restored
// snapshot can find its kind and bucket boundaries before any traffic arrives.
// Encode skips families without series, so this adds nothing to the output.
func (r *Registry) declareFamilies() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, family := range knownFamilies() {
		r.declare(family.name, family.help, family.kind, family.bounds)
	}
}

type familyInfo struct {
	name   string
	help   string
	kind   string
	bounds []float64
}

func knownFamilies() []familyInfo {
	out := []familyInfo{
		{RequestsTotal.Name, RequestsTotal.Help, kindCounter, nil},
		{TokensTotal.Name, TokensTotal.Help, kindCounter, nil},
		{UpstreamAttemptsTotal.Name, UpstreamAttemptsTotal.Help, kindCounter, nil},
		{UpstreamResultsTotal.Name, UpstreamResultsTotal.Help, kindCounter, nil},
		{ErrorsTotal.Name, ErrorsTotal.Help, kindCounter, nil},
		{LLMRequestsTotal.Name, LLMRequestsTotal.Help, kindCounter, nil},
		{RequestDuration.Name, RequestDuration.Help, kindHistogram, RequestDuration.Buckets},
		{QueueWait.Name, QueueWait.Help, kindHistogram, QueueWait.Buckets},
		{TTFT.Name, TTFT.Help, kindHistogram, TTFT.Buckets},
		{InflightRequests.Name, InflightRequests.Help, kindGauge, nil},
		{SemaphoreCapacity.Name, SemaphoreCapacity.Help, kindGauge, nil},
		{BuildInfo.Name, BuildInfo.Help, kindGauge, nil},
		{RuntimeGoroutines.Name, RuntimeGoroutines.Help, kindGauge, nil},
		{RuntimeHeapAlloc.Name, RuntimeHeapAlloc.Help, kindGauge, nil},
		{RuntimeUptime.Name, RuntimeUptime.Help, kindGauge, nil},
	}
	return out
}
