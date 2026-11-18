package httpapi

import (
	"lingma-ipc-proxy/internal/service"
	"lingma-ipc-proxy/internal/toolemulation"
)

func shouldAggregateToolStream(req service.ChatRequest) bool {
	if req.AggregateToolStream != nil {
		return len(req.Tools) > 0 && *req.AggregateToolStream
	}
	return len(req.Tools) > 0 && truthyEnv("LINGMA_AGGREGATE_TOOL_STREAM")
}

// actionMarkerTailRunes is how many trailing runes stay buffered so an action
// marker split across stream deltas is still detected before it reaches the
// client. It only has to cover the longest marker (three backticks plus
// "json action"), and a smaller tail means the first visible content chunk
// reaches the client far sooner - which matters because clients time tokens per
// second from that first chunk.
const actionMarkerTailRunes = 16

type toolStreamFilter struct {
	enabled bool
	buffer  string
	blocked bool
	context toolemulation.ActionTextState
}

func newToolStreamFilter(enabled bool) *toolStreamFilter {
	return &toolStreamFilter{enabled: enabled}
}

func (f *toolStreamFilter) Push(delta string) []string {
	if delta == "" {
		return nil
	}
	if !f.enabled {
		return []string{delta}
	}
	f.buffer += delta
	if f.blocked {
		return nil
	}
	if idx := f.context.StartIndex(f.buffer); idx >= 0 {
		safe := f.buffer[:idx]
		f.buffer = f.buffer[idx:]
		f.blocked = true
		if safe == "" {
			return nil
		}
		return []string{safe}
	}
	return f.flushSafeTail(actionMarkerTailRunes)
}

func (f *toolStreamFilter) Flush() []string {
	if f.buffer == "" || (f.blocked && toolemulation.LooksLikeToolSyntax(f.buffer)) {
		return nil
	}
	out := f.buffer
	f.buffer = ""
	return []string{out}
}

func (f *toolStreamFilter) flushSafeTail(tailRunes int) []string {
	runes := []rune(f.buffer)
	if len(runes) <= tailRunes {
		return nil
	}
	safe := string(runes[:len(runes)-tailRunes])
	f.context.Consume(safe)
	f.buffer = string(runes[len(runes)-tailRunes:])
	if safe == "" {
		return nil
	}
	return []string{safe}
}
