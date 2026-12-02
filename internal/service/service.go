package service

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"lingma-ipc-proxy/internal/lingmaipc"
	"lingma-ipc-proxy/internal/observe"
	"lingma-ipc-proxy/internal/remote"
	"lingma-ipc-proxy/internal/toolemulation"
)

type BackendMode string

const (
	StreamEventActivity             = "upstream_activity"
	BackendIPC          BackendMode = "ipc"
	BackendRemote       BackendMode = "remote"
)

type SessionMode string

const (
	SessionModeAuto  SessionMode = "auto"
	SessionModeFresh SessionMode = "fresh"
	SessionModeReuse SessionMode = "reuse"
)

const ipcSetupTimeout = 15 * time.Second

type Config struct {
	ModelAliases map[string]string

	APIKey              string
	AdminKey            string
	AllowedOrigins      []string
	LogMode             string
	LogBodyMaxBytes     int
	LogMaxBytes         int
	LogRetentionDays    int
	MaxRequestBytes     int
	QueueTimeoutSeconds int

	MaxConcurrentRequests  int
	RemoteRetryCount       *int
	RemoteRetryBaseDelayMS int
	AggregateToolStream    *bool
	Host                   string
	Port                   int
	Backend                BackendMode
	Transport              lingmaipc.Transport
	Pipe                   string
	WebSocketURL           string
	RemoteBaseURL          string
	RemoteAuthFile         string
	RemoteProxyURL         string
	RemoteVersion          string
	Cwd                    string
	CurrentFilePath        string
	Mode                   string
	Model                  string
	ShellType              string
	SessionMode            SessionMode
	Timeout                time.Duration
	WarmupTimeout          time.Duration
	RemoteFallbackEnabled  bool
	RemoteFallbackModels   []string
	AutoStartOnBoot        bool // Whether to start the proxy automatically on system boot
}

type Image struct {
	MediaType string // e.g. "image/jpeg", "image/png"
	Data      string // base64 encoded data without prefix
	URL       string // optional original URL
}

type ChatMessage struct {
	Role       string
	Text       string
	Images     []Image
	ToolCallID string
	ToolCalls  []toolemulation.ToolCall
}

type ChatRequest struct {
	toolLoopCorrection  bool
	AggregateToolStream *bool
	StreamNativeTools   bool
	Model               string
	System              string
	Messages            []ChatMessage
	Tools               []toolemulation.ToolDef
	ToolChoice          toolemulation.ToolChoice
	ParallelToolCalls   *bool

	// Generation parameters (passed through for API compatibility;
	// actual effect depends on Lingma backend support)
	Temperature      *float64
	TopP             *float64
	TopK             int
	Stop             []string
	PresencePenalty  float64
	FrequencyPenalty float64
	MaxTokens        int
	Seed             int
	User             string
	ReasoningEffort  string
	ResponseFormat   string // "json" or "json_schema"

	// IncludeUsage mirrors OpenAI's stream_options.include_usage: when true the
	// HTTP streaming handlers append a final usage chunk before [DONE] so that
	// clients can display token counts, token speed and context usage.
	IncludeUsage bool
}

type ChatResult struct {
	ContextUsageKnown     bool
	ContextUsageEstimated bool
	StreamedTokenEvents   int
	Text                  string
	ThoughtText           string
	Model                 string
	InputTokens           int
	OutputTokens          int
	InputTokensEstimated  bool
	OutputTokensEstimated bool
	SessionID             string
	RequestID             string
	FinishReason          string
	StopReason            string
	UsedTokens            int
	LimitTokens           int
	CachedTokens          int
	CacheUsageKnown       bool
	ReasoningTokens       int
	ThinkingDuration      int64
	PipePath              string
	Endpoint              string
	Transport             string
	EffectiveSession      SessionMode
	ToolCalls             []toolemulation.ToolCall
	StartTime             time.Time // Request start, before upstream work.
	FirstTokenTime        time.Time // First upstream text, reasoning, or tool fragment.
	EndTime               time.Time // Upstream completion time.
	OutputSpeed           float64   // Tokens per second, based on measured upstream time.
}

type StreamEvent struct {
	ToolDelta *remote.ToolCallFragment
	Type      string
	Delta     string
}

type StreamResult struct {
	Result *ChatResult
	Err    error
}

type Model struct {
	Enabled             *bool          `json:"enabled,omitempty"`
	ThinkingConfig      map[string]any `json:"thinking_config,omitempty"`
	MaxContextLength    int            `json:"max_context_length,omitempty"`
	ContextOptions      []int          `json:"context_options,omitempty"`
	MaxInputTokens      int            `json:"max_input_tokens,omitempty"`
	ID                  string         `json:"id"`
	Name                string         `json:"name"`
	Scene               string         `json:"scene,omitempty"`
	InternalID          string         `json:"-"`
	ContextWindow       int            `json:"context_window,omitempty"`
	SupportsVision      bool           `json:"supports_vision,omitempty"`
	SupportsVisionKnown bool           `json:"-"`
}

type State struct {
	Warning         string      `json:"warning,omitempty"`
	PipePath        string      `json:"pipe_path,omitempty"`
	Endpoint        string      `json:"endpoint,omitempty"`
	Transport       string      `json:"transport,omitempty"`
	Connected       bool        `json:"connected"`
	StickySessionID string      `json:"sticky_session_id,omitempty"`
	SessionMode     SessionMode `json:"session_mode"`
}

type Service struct {
	toolLoopPolicy   toolLoopPolicy
	cfg              Config
	mu               sync.Mutex
	client           *lingmaipc.Client
	pipePath         string
	endpoint         string
	transport        lingmaipc.Transport
	stickySessionID  string
	stickyModelID    string
	modelLimits      map[string]int
	modelMap         map[string]string // official name -> internal id
	publicModelNames map[string]string // upstream id -> public name
	remoteClient     *remote.Client
	remoteProbeCache map[string]remoteModelProbeEntry
	// OnSettingsApplied is fired after a successful hot reload so listeners
	// (for example the HTTP concurrency limiter) can react to the new config.
	OnSettingsApplied func(Config)
}

type promptRunResult struct {
	PromptResult     map[string]any
	FinishData       map[string]any
	ContextUsage     map[string]any
	AssistantText    string
	ThoughtText      string
	ThinkingDuration int64
	TimedOut         bool
}

const (
	StreamEventTool     = "tool"
	StreamEventText     = "text"
	StreamEventThinking = "thinking"
)

type remoteModelProbeEntry struct {
	Available bool
	ExpiresAt time.Time
}

func New(cfg Config) *Service {
	cfg = NormalizeRuntimeSettings(cfg)
	if strings.TrimSpace(cfg.Cwd) == "" {
		if wd, err := os.Getwd(); err == nil {
			cfg.Cwd = wd
		}
	}
	if strings.TrimSpace(cfg.Mode) == "" {
		cfg.Mode = "agent"
	}
	cfg.Model = strings.TrimSpace(cfg.Model)
	if strings.TrimSpace(cfg.ShellType) == "" {
		cfg.ShellType = lingmaipc.DefaultShellType()
	}
	if cfg.Transport == "" {
		cfg.Transport = lingmaipc.TransportAuto
	}
	if cfg.Backend == "" {
		cfg.Backend = BackendRemote
	}
	if cfg.Backend == BackendRemote {
		if len(cfg.RemoteFallbackModels) == 0 {
			cfg.RemoteFallbackModels = DefaultRemoteFallbackModels()
		}
	}
	if cfg.ModelAliases[cfg.Model] == "" {
		cfg.Model = normalizeModelForBackend(cfg.Backend, cfg.Model)
	}
	if cfg.SessionMode == "" {
		cfg.SessionMode = SessionModeAuto
	}
	return &Service{cfg: cfg, toolLoopPolicy: newToolLoopPolicy()}
}

func (s *Service) SetDefaultModel(model string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.ModelAliases[model] == "" {
		model = normalizeModelForBackend(s.cfg.Backend, model)
	}
	s.cfg.Model = model
}

func (s *Service) DefaultModel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimSpace(s.cfg.Model)
}

func (s *Service) Warmup(ctx context.Context) error {
	if s.backend() == BackendRemote {
		_, err := s.ListModels(ctx)
		return err
	}
	_, err := s.ensureConnected(ctx)
	return err
}

func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeClientLocked()
}

func contextWithOptionalTimeout(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, timeout)
}

func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Backend == BackendRemote {
		return State{
			Warning:     remote.CredentialCompatibilityWarning(s.cfg.RemoteAuthFile),
			Endpoint:    remote.ResolveBaseURL(s.cfg.RemoteBaseURL),
			Transport:   "remote",
			Connected:   s.remoteClient != nil,
			SessionMode: s.cfg.SessionMode,
		}
	}
	return State{
		PipePath:        s.pipePath,
		Endpoint:        s.endpoint,
		Transport:       string(s.transport),
		Connected:       s.client != nil,
		StickySessionID: s.stickySessionID,
		SessionMode:     s.cfg.SessionMode,
	}
}

func (s *Service) Generate(ctx context.Context, req ChatRequest) (result *ChatResult, err error) {
	observe.Requested(ctx, req.Model)
	observe.Emit(ctx, "upstream", req.Model, 0)
	started := time.Now()
	defer func() {
		if err != nil {
			d := DiagnoseError(err)
			observe.Fail(ctx, d.Code, d.Message, d.Action)
		}
		if result != nil {
			result.StartTime = started
			result.EndTime = time.Now()
			s.completeContextUsage(result)
			observe.Usage(ctx, result.InputTokens, result.OutputTokens, result.CachedTokens, result.CacheUsageKnown)
		}
	}()

	return s.generateGuarded(ctx, req, nil)
}

func (s *Service) GenerateStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, <-chan StreamResult, error) {
	observe.Requested(ctx, req.Model)
	observe.Emit(ctx, "upstream", req.Model, 0)
	events := make(chan StreamEvent, 256)
	done := make(chan StreamResult, 1)

	go func() {
		started := time.Now()
		var firstToken time.Time
		streamedTokenEvents := 0
		result, err := s.generateGuarded(ctx, req, func(event StreamEvent) {
			if event.Delta != "" || event.ToolDelta != nil || event.Type == StreamEventActivity {
				observe.Emit(ctx, "generating", "", 0)
			}
			if event.Type == StreamEventActivity {
				streamedTokenEvents++
				if firstToken.IsZero() {
					firstToken = time.Now()
				}
				return
			}
			if event.Delta == "" && event.ToolDelta == nil {
				return
			}
			streamedTokenEvents++
			if firstToken.IsZero() {
				firstToken = time.Now()
			}
			select {
			case events <- event:
			case <-ctx.Done():
			}
		})

		if err != nil {
			d := DiagnoseError(err)
			observe.Fail(ctx, d.Code, d.Message, d.Action)
		}
		if result != nil {
			result.StreamedTokenEvents = streamedTokenEvents
			result.StartTime = started
			result.FirstTokenTime = firstToken
			result.EndTime = time.Now()
			s.completeContextUsage(result)
			observe.Usage(ctx, result.InputTokens, result.OutputTokens, result.CachedTokens, result.CacheUsageKnown)
		}
		close(events)
		done <- StreamResult{Result: result, Err: err}
		close(done)
	}()

	return events, done, nil
}

// completeContextUsage keeps unknown occupancy distinct from an empty context.
// Per-request input includes cache reads; they must never be added a second time.
func (s *Service) completeContextUsage(result *ChatResult) {
	if result.LimitTokens == 0 {
		s.mu.Lock()
		result.LimitTokens = s.modelLimits[result.Model]
		if result.LimitTokens == 0 {
			result.LimitTokens = s.modelLimits[strings.ToLower(result.Model)]
		}
		s.mu.Unlock()
	}
	if !result.ContextUsageKnown && result.UsedTokens <= 0 && result.InputTokens+result.OutputTokens > 0 {
		result.UsedTokens = max(0, result.InputTokens) + max(0, result.OutputTokens)
		result.ContextUsageEstimated = true
	}
}

func (s *Service) backend() BackendMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Backend == "" {
		return BackendIPC
	}
	return s.cfg.Backend
}
