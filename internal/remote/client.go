package remote

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"lingma-ipc-proxy/internal/modelmeta"
	"lingma-ipc-proxy/internal/toolemulation"
	"lingma-ipc-proxy/internal/utils"
)

func modelContextWindow(ids ...string) int   { return modelmeta.ContextWindow(ids...) }
func modelSupportsVision(ids ...string) bool { return modelmeta.Vision(ids...) }

const (
	DefaultBaseURL = "https://lingma.alibabacloud.com"
	chatPath       = "/algo/api/v2/service/pro/sse/agent_chat_generation"
	chatQuery      = "?FetchKeys=llm_model_result&AgentId=agent_common"
	modelListPath  = "/algo/api/v2/model/list"
)

func (c *Client) validateURL(rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL format: %w", err)
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" {
		return fmt.Errorf("invalid remote HTTP(S) URL: %q", rawURL)
	}
	// The base URL is an explicit local setting, including custom/test upstreams.
	return nil
}

// sanitizeHeaders preserves protocol authentication while stripping CR/LF values.
func sanitizeHeaders(headers map[string]string) map[string]string {
	safeHeaders := make(map[string]string, len(headers))
	for k, v := range headers {
		safeHeaders[k] = sanitizeHeaderValue(v)
	}
	return safeHeaders
}
func sanitizeHeaderValue(value string) string {
	// Remove control characters and newlines that could be used for header injection
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	value = strings.TrimSpace(value)
	return value
}

type Config struct {
	MaxRetries     int
	RetryBaseDelay time.Duration
	BaseURL        string
	AuthFile       string
	ProxyURL       string
	CosyVersion    string
	Timeout        time.Duration
}

type Client struct {
	cfg         Config
	client      *http.Client
	autoBaseURL bool
	autoVersion bool
}

type Model struct {
	Enabled             *bool          `json:"enabled,omitempty"`
	ThinkingConfig      map[string]any `json:"thinking_config,omitempty"`
	MaxContextLength    int            `json:"max_context_length,omitempty"`
	ContextOptions      []int          `json:"context_options,omitempty"`
	MaxInputTokens      int            `json:"max_input_tokens,omitempty"`
	Key                 string         `json:"key"`
	DisplayName         string         `json:"display_name"`
	Model               string         `json:"model"`
	Enable              bool           `json:"enable"`
	ContextWindow       int            `json:"context_window,omitempty"`
	SupportsVision      bool           `json:"supports_vision,omitempty"`
	SupportsVisionKnown bool           `json:"-"`
}

type ChatRequest struct {
	OnReasoning     func(string)
	OnToolDelta     func(ToolCallFragment)
	Model           string
	Prompt          string
	Messages        []Message
	Images          []Image
	Stream          bool
	Temperature     *float64
	ReasoningEffort string
	Tools           []toolemulation.ToolDef
	ToolChoice      toolemulation.ToolChoice
}

type Image struct {
	MediaType string
	Data      string
	URL       string
}

type Message struct {
	Role       string
	Content    string
	Images     []Image
	Name       string
	ToolCallID string
	ToolCalls  []toolemulation.ToolCall
}

type ChatResult struct {
	Text                  string
	ThoughtText           string
	InputTokens           int
	OutputTokens          int
	InputTokensEstimated  bool
	OutputTokensEstimated bool
	CachedTokens          int
	CacheUsageKnown       bool
	ReasoningTokens       int
	RequestID             string
	CredentialSrc         string
	ToolCalls             []toolemulation.ToolCall
}

type StreamEvent struct {
	Delta string
}

func New(cfg Config) *Client {
	autoVersion := strings.TrimSpace(cfg.CosyVersion) == ""
	autoBaseURL := strings.TrimSpace(cfg.BaseURL) == "" && strings.TrimSpace(os.Getenv("LINGMA_REMOTE_BASE_URL")) == ""
	if cfg.BaseURL == "" {
		cfg.BaseURL = ResolveBaseURL("")
	}
	if cfg.CosyVersion == "" {
		cfg.CosyVersion = "2.11.2"
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")

	// Create HTTP client with connection pooling and timeout handling
	transport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		DisableKeepAlives:   false,
	}

	// Apply proxy if configured
	if proxyTransport, err := transportForProxy(cfg.ProxyURL); err == nil && proxyTransport != nil {
		transport = proxyTransport
	}

	client := &http.Client{
		Timeout:   cfg.Timeout,
		Transport: transport,
	}

	return &Client{cfg: cfg, client: client, autoBaseURL: autoBaseURL, autoVersion: autoVersion}
}

func ValidateProxyURL(value string) error {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("invalid remote proxy URL %q; expected http://, https://, or socks5:// URL", value)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "socks5":
		return nil
	default:
		return fmt.Errorf("invalid remote proxy URL scheme %q; expected http, https, or socks5", parsed.Scheme)
	}
}

func ProxySource(explicit string) (string, string) {
	if strings.TrimSpace(explicit) != "" {
		return strings.TrimSpace(explicit), "explicit config"
	}
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value, key
		}
	}
	return "", ""
}

func transportForProxy(proxyURL string) (*http.Transport, error) {
	raw := strings.TrimSpace(proxyURL)
	if raw == "" {
		return nil, nil
	}
	if err := ValidateProxyURL(raw); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyURL(parsed)
	return transport, nil
}

func (c *Client) Warmup(ctx context.Context) error {
	_, err := LoadCredential(c.cfg.AuthFile)
	if err != nil {
		return err
	}
	_, err = c.ListModels(ctx)
	return err
}

func (c *Client) ListModels(ctx context.Context) ([]Model, error) {
	cred, err := LoadCredential(c.cfg.AuthFile)
	if err != nil {
		return nil, err
	}
	models, err := c.listModelsWithCredential(ctx, cred)
	if err == nil || !c.autoBaseURL || ctx.Err() != nil || cred.Desktop != nil {
		return models, err
	}
	return c.listModelsWithAutoBaseURLFallback(ctx, err)
}

func (c *Client) listModels(ctx context.Context) ([]Model, error) {
	cred, err := LoadCredential(c.cfg.AuthFile)
	if err != nil {
		return nil, err
	}
	return c.listModelsWithCredential(ctx, cred)
}

func (c *Client) credentialBaseURL(cred Credential) string {
	if c.autoBaseURL && cred.Desktop != nil && cred.Desktop.BaseURL != "" {
		return strings.TrimRight(cred.Desktop.BaseURL, "/")
	}
	return c.cfg.BaseURL
}

func (c *Client) credentialVersion(cred Credential) string {
	if c.autoVersion && cred.Desktop != nil && cred.Desktop.Version != "" {
		return cred.Desktop.Version
	}
	return c.cfg.CosyVersion
}

func (c *Client) listModelsWithCredential(ctx context.Context, cred Credential) ([]Model, error) {
	baseURL := c.credentialBaseURL(cred)

	// Validate the base URL to prevent SSRF
	if err := c.validateURL(baseURL); err != nil {
		return nil, fmt.Errorf("invalid base URL: %w", err)
	}

	headers, err := c.headers(cred, modelListPath, "")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+modelListPath, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch models: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, c.modelListStatusError(resp.StatusCode, string(body))
	}
	parsed, err := modelmeta.ParseJSON(body, cred.Workbench != nil)
	if err != nil {
		return nil, fmt.Errorf("failed to parse model list response: %w", err)
	}
	models := make([]Model, 0, len(parsed))
	for _, m := range parsed {
		models = append(models, Model{Enabled: m.Enabled, ThinkingConfig: m.ThinkingConfig, Key: m.ID, DisplayName: m.Name, Enable: m.Enabled == nil || *m.Enabled, ContextWindow: m.ContextWindow, MaxContextLength: m.MaxContextLength, ContextOptions: m.ContextOptions, MaxInputTokens: m.MaxInputTokens, SupportsVision: m.SupportsVision, SupportsVisionKnown: m.SupportsVisionKnown})
	}
	if c.autoBaseURL {
		cacheSuccessfulBaseURL(baseURL)
	}
	return models, nil
}

func (c *Client) listModelsWithAutoBaseURLFallback(ctx context.Context, firstErr error) ([]Model, error) {
	candidates := ResolveBaseURLCandidates()
	tried := 1
	var lastErr error
	current := strings.TrimRight(c.cfg.BaseURL, "/")
	for _, candidate := range candidates {
		baseURL := strings.TrimRight(strings.TrimSpace(candidate.URL), "/")
		if baseURL == "" || baseURL == current {
			continue
		}
		tried++
		previous := c.cfg.BaseURL
		c.cfg.BaseURL = baseURL
		models, err := c.listModels(ctx)
		if err == nil {
			cacheSuccessfulBaseURL(c.cfg.BaseURL)
			return models, nil
		}
		lastErr = err
		c.cfg.BaseURL = previous
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if lastErr != nil {
		return nil, fmt.Errorf("%w。自动探测已尝试 %d 个候选域名，均不可用；最后错误：%v", firstErr, tried, lastErr)
	}
	return nil, firstErr
}

func (c *Client) modelListStatusError(statusCode int, body string) error {
	message := fmt.Sprintf("remote model list status %d from %s: %s", statusCode, c.cfg.BaseURL, truncate(body, 500))
	if statusCode == http.StatusNotFound || strings.Contains(body, "NoSuchKey") {
		message += "。这通常表示远端 API 域名自动探测命中了错误地址，请到设置页手动填写 Lingma 官方或企业专属远端 API 域名；官方默认域名为 https://lingma.alibabacloud.com。"
	}
	return fmt.Errorf("%s", message)
}

func (c *Client) chatAttempt(ctx context.Context, request ChatRequest, onDelta func(string)) (*ChatResult, error) {
	cred, err := LoadCredential(c.cfg.AuthFile)
	if err != nil {
		return nil, err
	}
	baseURL := c.credentialBaseURL(cred)
	if c.autoBaseURL && cred.Desktop != nil && cred.Desktop.InferenceURL != "" {
		baseURL = cred.Desktop.InferenceURL
	}
	if err := c.validateURL(baseURL); err != nil {
		return nil, fmt.Errorf("invalid base URL: %w", err)
	}
	requestID := newHexID()
	product := "jb_plugin"
	if cred.Desktop != nil && cred.Desktop.ClientType == "10" {
		product = "app"
	}
	body, err := c.buildBody(requestID, request, c.credentialVersion(cred), product)
	if err != nil {
		return nil, err
	}
	headers, err := c.headers(cred, chatPath, body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+chatPath+chatQuery, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
		return nil, newUpstreamError(resp.StatusCode, string(respBody), resp.Header)
	}
	var builder strings.Builder
	var reasoningBuilder strings.Builder
	var lastUsage *remoteUsage
	toolCallBuffer := newRemoteToolCallBuffer()
	if err := scanSSE(resp.Body, func(event sseEvent) error {
		if event.Done {
			return nil
		}
		if event.Usage != nil {
			lastUsage = mergeRemoteUsage(lastUsage, event.Usage)
		}
		if len(event.ToolCalls) > 0 {
			toolCallBuffer.Add(event.ToolCalls)
			if request.OnToolDelta != nil {
				for _, call := range event.ToolCalls {
					request.OnToolDelta(call)
				}
			}
		}
		if event.Reasoning != "" {
			reasoningBuilder.WriteString(event.Reasoning)
			if request.OnReasoning != nil {
				request.OnReasoning(event.Reasoning)
			}
		}
		if event.Content == "" {
			return nil
		}
		builder.WriteString(event.Content)
		if onDelta != nil {
			onDelta(event.Content)
		}
		return nil
	}); err != nil {
		var upstream *UpstreamError
		if errors.As(err, &upstream) {
			if delay := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()); delay > upstream.RetryAfter {
				upstream.RetryAfter = delay
			}
		}
		return nil, err
	}
	return buildChatResult(request, builder.String(), reasoningBuilder.String(), lastUsage, requestID, cred.Source, toolCallBuffer.Calls()), nil
}

// buildChatResult prefers token counts reported by the upstream and falls back
// to local estimates when the upstream streams no usage at all.
func buildChatResult(
	request ChatRequest,
	text string,
	reasoning string,
	usage *remoteUsage,
	requestID string,
	credentialSource string,
	toolCalls []toolemulation.ToolCall,
) *ChatResult {
	estimator := &utils.TokenEstimator{}
	result := &ChatResult{
		Text:                  text,
		ThoughtText:           reasoning,
		InputTokensEstimated:  true,
		OutputTokensEstimated: true,
		RequestID:             requestID,
		CredentialSrc:         credentialSource,
		ToolCalls:             toolCalls,
	}
	if usage != nil && (usage.promptPresent || usage.PromptTokens > 0) && usage.PromptTokens >= 0 {
		result.InputTokens = usage.PromptTokens
		result.InputTokensEstimated = false
	} else {
		prompt := request.Prompt
		if len(request.Tools) > 0 {
			tools, _ := json.Marshal(projectTools(request.Tools))
			prompt += string(tools)
		}
		result.InputTokens = estimator.EstimateTokensOrZero(prompt)
	}
	if usage != nil && (usage.completionPresent || usage.CompletionTokens > 0) && usage.CompletionTokens >= 0 {
		result.OutputTokens = usage.CompletionTokens
		result.OutputTokensEstimated = false
	} else {
		output := text + reasoning
		if len(toolCalls) > 0 {
			calls, _ := json.Marshal(toolCalls)
			output += string(calls)
		}
		result.OutputTokens = estimator.EstimateTokensOrZero(output)
	}
	result.CachedTokens = min(result.InputTokens, max(0, usage.cacheReadTokens()))
	result.CacheUsageKnown = !result.InputTokensEstimated && usage.cacheReported()
	if usage != nil && usage.CompletionTokensDetails != nil {
		result.ReasoningTokens = usage.reasoningTokens()
	} else {
		result.ReasoningTokens = estimator.EstimateTokensOrZero(reasoning)
	}
	result.ReasoningTokens = min(result.OutputTokens, max(0, result.ReasoningTokens))
	return result
}

func (c *Client) headers(cred Credential, path string, body string) (map[string]string, error) {
	if err := validateCredential(cred); err != nil {
		return nil, err
	}
	date := strconv.FormatInt(time.Now().Unix(), 10)
	version := c.credentialVersion(cred)
	ideVersion := ""
	if cred.Desktop != nil {
		ideVersion = version
	}
	authPayload := map[string]string{
		"cosyVersion": version,
		"ideVersion":  ideVersion,
		"info":        cred.EncryptUserInfo,
		"requestId":   newUUID(),
		"version":     "v1",
	}
	authPayloadBytes, err := json.Marshal(authPayload)
	if err != nil {
		return nil, err
	}
	payloadBase64 := base64.StdEncoding.EncodeToString(authPayloadBytes)
	preimage := strings.Join([]string{
		payloadBase64,
		cred.CosyKey,
		date,
		body,
		normalizePath(path),
	}, "\n")
	signature := md5.Sum([]byte(preimage))
	headers := map[string]string{
		"Authorization":     fmt.Sprintf("Bearer COSY.%s.%x", payloadBase64, signature),
		"Content-Type":      "application/json",
		"Appcode":           "cosy",
		"Cosy-Date":         date,
		"Cosy-Key":          cred.CosyKey,
		"Cosy-Machineid":    cred.MachineID,
		"Cosy-User":         cred.UserID,
		"Cosy-Clientip":     "198.18.0.1",
		"Cosy-Clienttype":   "2",
		"Cosy-Machineos":    MachineOSHeader(),
		"Cosy-Machinetoken": "",
		"Cosy-Machinetype":  "",
		"Cosy-Version":      version,
		"Login-Version":     "v2",
		"User-Agent":        "lingma-proxy/remote",
		"Accept":            "text/event-stream",
		"Cache-Control":     "no-cache",
	}
	if desktop := cred.Desktop; desktop != nil {
		headers["Cosy-Machinetoken"] = desktop.MachineToken
		headers["Cosy-Machinetype"] = desktop.MachineType
		headers["Cosy-Machinecode"] = desktop.MachineCode
		if desktop.MachineOS != "" {
			headers["Cosy-Machineos"] = desktop.MachineOS
		}
		headers["Cosy-Clienttype"] = "0"
		headers["Cosy-Organization-Id"] = desktop.OrganizationID
		headers["Cosy-Data-Policy"] = desktop.DataPolicy
		if desktop.ClientType == "10" {
			// Legacy Login-Version/Appcode/machine headers select a different
			// gateway policy. Match the workbench's authentication contract.
			headers = map[string]string{
				"Authorization": headers["Authorization"], "Cosy-Key": cred.CosyKey,
				"Cosy-Date": date, "Cosy-User": cred.UserID, "Cosy-Version": version,
				"Cosy-Clienttype": "10", "Cosy-Business-Product": "app",
				"X-IDE-Platform": "app", "X-Version": version,
				"Content-Type": "application/json", "Accept": "text/event-stream", "User-Agent": "Qoder",
			}
		}
	}

	// Sanitize headers to prevent injection attacks
	return sanitizeHeaders(headers), nil
}

func normalizePath(path string) string {
	return strings.TrimPrefix(path, "/algo")
}

func truncate(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) <= max {
		return value
	}
	return value[:max] + "... [truncated]"
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}
	return path
}

var hexCounter uint64
