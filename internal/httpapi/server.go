package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"lingma-ipc-proxy/internal/metrics"
	"lingma-ipc-proxy/internal/observe"
	"lingma-ipc-proxy/internal/service"
)

type Server struct {
	activeMu sync.Mutex
	active   map[string]*observe.Trace
	OnRecord func(DebugRequestRecord)

	svc     *service.Service
	http    *http.Server
	limiter *limiter
	recMu   sync.RWMutex
	records []debugRequestRecord
	logs    []debugLogRecord
	// OnRequest is called after each request completes with summary info.
	// method, path, statusCode, duration, requestBody, responseBody
	OnRequest func(method, path string, statusCode int, duration time.Duration, reqBody, respBody string)
	// AppLogs returns persisted desktop application logs. It is optional because
	// the CLI server does not have a desktop app state file.
	AppLogs func(limit int, source string) []DebugAppLogRecord
	// metrics accumulates cumulative operational counters for /metrics.
	metrics *metrics.Registry
}

type anthropicRequest struct {
	Model         string         `json:"model"`
	MaxTokens     int            `json:"max_tokens,omitempty"`
	System        any            `json:"system,omitempty"`
	Messages      []rawMessage   `json:"messages"`
	Stream        bool           `json:"stream,omitempty"`
	Tools         any            `json:"tools,omitempty"`
	ToolChoice    any            `json:"tool_choice,omitempty"`
	Temperature   *float64       `json:"temperature,omitempty"`
	TopP          *float64       `json:"top_p,omitempty"`
	TopK          int            `json:"top_k,omitempty"`
	StopSequences []string       `json:"stop_sequences,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	Thinking      any            `json:"thinking,omitempty"`
	OutputConfig  map[string]any `json:"output_config,omitempty"`
}

type openAIChatRequest struct {
	Model               string         `json:"model"`
	Messages            []rawMessage   `json:"messages"`
	Stream              bool           `json:"stream,omitempty"`
	MaxTokens           int            `json:"max_tokens,omitempty"`
	MaxCompletionTokens int            `json:"max_completion_tokens,omitempty"`
	Tools               any            `json:"tools,omitempty"`
	ToolChoice          any            `json:"tool_choice,omitempty"`
	ParallelToolCalls   *bool          `json:"parallel_tool_calls,omitempty"`
	Temperature         *float64       `json:"temperature,omitempty"`
	TopP                *float64       `json:"top_p,omitempty"`
	Stop                any            `json:"stop,omitempty"`
	PresencePenalty     float64        `json:"presence_penalty,omitempty"`
	FrequencyPenalty    float64        `json:"frequency_penalty,omitempty"`
	Logprobs            bool           `json:"logprobs,omitempty"`
	TopLogprobs         int            `json:"top_logprobs,omitempty"`
	ResponseFormat      any            `json:"response_format,omitempty"`
	Seed                int            `json:"seed,omitempty"`
	User                string         `json:"user,omitempty"`
	ReasoningEffort     string         `json:"reasoning_effort,omitempty"`
	StreamOptions       *streamOptions `json:"stream_options,omitempty"`
}

// streamOptions mirrors OpenAI's `stream_options` object. Clients set
// include_usage to ask for a final chunk carrying token usage.
type streamOptions struct {
	IncludeUsage bool `json:"include_usage,omitempty"`
}

type openAIResponsesRequest struct {
	Model             string   `json:"model"`
	Input             any      `json:"input"`
	Instructions      string   `json:"instructions,omitempty"`
	Stream            bool     `json:"stream,omitempty"`
	Tools             any      `json:"tools,omitempty"`
	ToolChoice        any      `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool    `json:"parallel_tool_calls,omitempty"`
	Temperature       *float64 `json:"temperature,omitempty"`
	TopP              *float64 `json:"top_p,omitempty"`
	MaxOutputTokens   int      `json:"max_output_tokens,omitempty"`
	MaxTokens         int      `json:"max_tokens,omitempty"`
	Stop              any      `json:"stop,omitempty"`
	User              string   `json:"user,omitempty"`
	Reasoning         any      `json:"reasoning,omitempty"`
	Text              any      `json:"text,omitempty"`
}

type rawMessage struct {
	Role       string `json:"role"`
	Content    any    `json:"content"`
	ToolCalls  []any  `json:"tool_calls,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}

type modelResponse struct {
	Enabled             *bool                         `json:"enabled,omitempty"`
	ThinkingConfig      map[string]any                `json:"thinking_config,omitempty"`
	AdapterCapabilities map[string]service.Capability `json:"adapter_capabilities"`

	ContextCapacity  int             `json:"contextWindow"`
	ContextOptions   []int           `json:"context_options,omitempty"`
	Capabilities     map[string]bool `json:"capabilities"`
	ID               string          `json:"id"`
	Object           string          `json:"object"`
	Created          int64           `json:"created"`
	OwnedBy          string          `json:"owned_by"`
	Name             string          `json:"name,omitempty"`
	ContextWindow    int             `json:"context_window"`
	MaxContextLength int             `json:"max_context_length"`
	MaxInputTokens   int             `json:"max_input_tokens,omitempty"`
	SupportsText     bool            `json:"supports_text"`
	SupportsVision   bool            `json:"supports_vision"`
	InputModalities  []string        `json:"input_modalities"`
}

type DebugRequestRecord struct {
	Trace        observe.Snapshot   `json:"trace"`
	Diagnosis    service.Diagnostic `json:"diagnosis"`
	InputTokens  int                `json:"inputTokens"`
	OutputTokens int                `json:"outputTokens"`

	Time       string `json:"time"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	StatusCode int    `json:"statusCode"`
	DurationMS int64  `json:"durationMs"`
	Request    string `json:"request,omitempty"`
	Response   string `json:"response,omitempty"`
}

type debugRequestRecord = DebugRequestRecord

type debugLogRecord struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

type DebugAppLogRecord struct {
	CreatedAt string `json:"createdAt,omitempty"`
	Time      string `json:"time"`
	Source    string `json:"source,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	ChatID    string `json:"chatId,omitempty"`
	MessageID string `json:"messageId,omitempty"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

func NewServer(addr string, svc *service.Service) *Server {
	s := &Server{
		svc:     svc,
		active:  make(map[string]*observe.Trace),
		limiter: newLimiter(svc.MaxConcurrentRequests),
		metrics: metrics.NewRegistry(),
	}
	// A hot reload may raise the concurrency limit while requests are queued, so the
	// limiter has to be woken up after every successful swap.
	svc.OnSettingsApplied = func(service.Config) {
		s.limiter.wake()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleRoot)
	mux.HandleFunc("/health", s.handleRoot)
	mux.HandleFunc("/debug/activity", s.handleActivity)
	mux.HandleFunc("/debug/diagnostics", s.handleDiagnostics)
	mux.HandleFunc("/debug/requests", s.handleDebugRequests)
	mux.HandleFunc("/debug/access-logs", s.handleDebugLogs)
	mux.HandleFunc("/debug/app-logs", s.handleDebugAppLogs)
	mux.HandleFunc("/api/requests", s.handleDebugRequests)
	mux.HandleFunc("/api/access-logs", s.handleDebugLogs)
	mux.HandleFunc("/api/app-logs", s.handleDebugAppLogs)
	mux.HandleFunc("/debug/logs", s.handleDebugLogs)
	mux.HandleFunc("/api/logs", s.handleDebugLogs)
	mux.HandleFunc("/capabilities", s.handleCapabilities)
	mux.HandleFunc("/v1/capabilities", s.handleCapabilities)
	mux.HandleFunc("/models", s.handleModels)
	mux.HandleFunc("/v1/models", s.handleModels)
	mux.HandleFunc("/api/v1/models", s.handleLMStudioModels)
	mux.HandleFunc("/api/tags", s.handleOllamaTags)
	mux.HandleFunc("/v1/props", s.handleModelProps)
	mux.HandleFunc("/props", s.handleModelProps)
	mux.HandleFunc("/version", s.handleVersion)
	mux.HandleFunc("/v1/messages/count_tokens", s.handleAnthropicCountTokens)
	mux.HandleFunc("/v1/messages", s.handleAnthropicMessages)
	mux.HandleFunc("/v1/chat/completions", s.handleOpenAIChatCompletions)
	mux.HandleFunc("/api/v1/chat/completions", s.handleOpenAIChatCompletions)
	mux.HandleFunc("/v1/responses", s.handleOpenAIResponses)
	mux.HandleFunc("/api/v1/responses", s.handleOpenAIResponses)
	mux.HandleFunc("/metrics", s.handleMetrics)

	s.http = &http.Server{
		Addr:              addr,
		Handler:           s.withAccess(s.withRecorder(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
	}
	return s
}

func (s *Server) ListenAndServe() error {
	if err := s.validateListener(); err != nil {
		return err
	}
	return s.http.ListenAndServe()
}

func (s *Server) Shutdown(ctx context.Context) error {
	err := s.http.Shutdown(ctx)
	if err != nil {
		if forceErr := s.http.Close(); forceErr != nil {
			err = fmt.Errorf("%w; force close failed: %v", err, forceErr)
		} else {
			err = nil
		}
	}
	closeErr := s.svc.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (s *Server) SetDefaultModel(model string) {
	s.svc.SetDefaultModel(model)
}

func (s *Server) applyDefaultModel(req *service.ChatRequest) {
	req.AggregateToolStream = s.svc.AggregateToolStream()
	if strings.TrimSpace(req.Model) == "" {
		req.Model = s.svc.DefaultModel()
	}
	req.Model = s.svc.PublicModelName(req.Model)
}
