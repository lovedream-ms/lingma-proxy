package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RuntimeSettingsFile is shared by desktop and console config readers.
// Pointers preserve explicit zero retries and false streaming overrides.
type RuntimeSettingsFile struct {
	ModelAliases map[string]string `json:"model_aliases"`

	APIKey              string   `json:"api_key"`
	AdminKey            string   `json:"admin_key"`
	AllowedOrigins      []string `json:"allowed_origins"`
	LogMode             string   `json:"log_mode"`
	LogBodyMaxBytes     int      `json:"log_body_max_bytes"`
	LogMaxBytes         int      `json:"log_max_bytes"`
	LogRetentionDays    int      `json:"log_retention_days"`
	MaxRequestBytes     int      `json:"max_request_bytes"`
	QueueTimeoutSeconds int      `json:"queue_timeout_seconds"`

	MaxConcurrentRequests  int   `json:"max_concurrent_requests"`
	RemoteRetryCount       *int  `json:"remote_retry_count"`
	RemoteRetryBaseDelayMS int   `json:"remote_retry_base_delay_ms"`
	AggregateToolStream    *bool `json:"aggregate_tool_stream"`
}

func (settings RuntimeSettingsFile) Apply(cfg *Config) {
	cfg.ModelAliases = settings.ModelAliases

	cfg.APIKey = settings.APIKey
	cfg.AdminKey = settings.AdminKey
	cfg.AllowedOrigins = settings.AllowedOrigins
	cfg.LogMode = settings.LogMode
	cfg.LogBodyMaxBytes = settings.LogBodyMaxBytes
	cfg.LogMaxBytes = settings.LogMaxBytes
	cfg.LogRetentionDays = settings.LogRetentionDays
	cfg.MaxRequestBytes = settings.MaxRequestBytes
	cfg.QueueTimeoutSeconds = settings.QueueTimeoutSeconds

	if settings.MaxConcurrentRequests != 0 {
		cfg.MaxConcurrentRequests = settings.MaxConcurrentRequests
	}
	if settings.RemoteRetryCount != nil {
		cfg.RemoteRetryCount = settings.RemoteRetryCount
	}
	if settings.RemoteRetryBaseDelayMS != 0 {
		cfg.RemoteRetryBaseDelayMS = settings.RemoteRetryBaseDelayMS
	}
	if settings.AggregateToolStream != nil {
		cfg.AggregateToolStream = settings.AggregateToolStream
	}
}

func NormalizeRuntimeSettings(cfg Config) Config {
	if key, ok := os.LookupEnv("LINGMA_PROXY_API_KEY"); ok {
		cfg.APIKey = key
	}
	if key, ok := os.LookupEnv("LINGMA_PROXY_ADMIN_KEY"); ok {
		cfg.AdminKey = key
	}
	if cfg.LogMode == "" || cfg.LogMode == "errors" || cfg.LogMode == "full" {
		cfg.LogMode = "raw"
	}
	if cfg.LogBodyMaxBytes == 0 {
		cfg.LogBodyMaxBytes = 65536
	}
	if cfg.LogMaxBytes == 0 {
		cfg.LogMaxBytes = 16 * 1024 * 1024
	}
	if cfg.LogRetentionDays == 0 {
		cfg.LogRetentionDays = 7
	}
	if cfg.MaxRequestBytes == 0 {
		cfg.MaxRequestBytes = 32 * 1024 * 1024
	}
	if cfg.QueueTimeoutSeconds == 0 {
		cfg.QueueTimeoutSeconds = 30
	}

	if cfg.MaxConcurrentRequests == 0 {
		cfg.MaxConcurrentRequests = 4
		if value, err := strconv.Atoi(os.Getenv("LINGMA_PROXY_MAX_CONCURRENT")); err == nil && value > 0 {
			cfg.MaxConcurrentRequests = min(value, 16)
		}
	}
	if cfg.RemoteRetryCount == nil {
		retries := 3
		cfg.RemoteRetryCount = &retries
	}
	if cfg.RemoteRetryBaseDelayMS == 0 {
		cfg.RemoteRetryBaseDelayMS = 1000
	}
	if cfg.AggregateToolStream == nil {
		value := strings.ToLower(strings.TrimSpace(os.Getenv("LINGMA_AGGREGATE_TOOL_STREAM")))
		enabled := value == "1" || value == "true" || value == "yes" || value == "on"
		cfg.AggregateToolStream = &enabled
	}
	return cfg
}

func (cfg Config) ValidateRuntimeSettings() error {
	for alias, target := range cfg.ModelAliases {
		if strings.TrimSpace(alias) == "" || strings.TrimSpace(target) == "" || alias == target {
			return fmt.Errorf("模型别名和目标必须有效且不同")
		}
		if _, chained := cfg.ModelAliases[target]; chained {
			return fmt.Errorf("模型别名不支持链式映射")
		}
	}

	if cfg.LogMode != "metadata" && cfg.LogMode != "raw" {
		return fmt.Errorf("日志模式必须为 raw / metadata")
	}
	if cfg.LogBodyMaxBytes < 1024 || cfg.LogBodyMaxBytes > 1024*1024 {
		return fmt.Errorf("单条正文上限必须在 1 KiB–1 MiB 之间")
	}
	if cfg.LogMaxBytes < 1024*1024 || cfg.LogMaxBytes > 128*1024*1024 {
		return fmt.Errorf("历史记录容量必须在 1–128 MiB 之间")
	}
	if cfg.LogRetentionDays < 1 || cfg.LogRetentionDays > 365 {
		return fmt.Errorf("保留天数必须在 1–365 之间")
	}
	if cfg.MaxRequestBytes < 1024 || cfg.MaxRequestBytes > 128*1024*1024 {
		return fmt.Errorf("请求体上限必须在 1 KiB–128 MiB 之间")
	}
	if cfg.QueueTimeoutSeconds < 1 || cfg.QueueTimeoutSeconds > 600 {
		return fmt.Errorf("排队上限必须在 1–600 秒之间")
	}
	for _, origin := range cfg.AllowedOrigins {
		if origin == "*" {
			return fmt.Errorf("浏览器来源需要填写明确的 Origin，不能使用 *")
		}
	}

	if cfg.MaxConcurrentRequests < 1 || cfg.MaxConcurrentRequests > 16 {
		return fmt.Errorf("最大并发数必须在 1–16 之间")
	}
	if cfg.RemoteRetryCount == nil || *cfg.RemoteRetryCount < 0 || *cfg.RemoteRetryCount > 10 {
		return fmt.Errorf("远程重试次数必须在 0–10 之间")
	}
	if cfg.RemoteRetryBaseDelayMS < 100 || cfg.RemoteRetryBaseDelayMS > 60000 {
		return fmt.Errorf("初始退避时间必须在 100–60000 毫秒之间")
	}
	return nil
}

func (s *Service) MaxConcurrentRequests() int {
	return max(1, min(16, s.config().MaxConcurrentRequests))
}
func (s *Service) AggregateToolStream() *bool { return s.config().AggregateToolStream }

func (s *Service) RuntimeConfig() Config { s.mu.Lock(); defer s.mu.Unlock(); return s.cfg }

// config snapshots the live configuration under the service mutex. Every read
// outside a locked function must go through it so a hot reload can swap the
// whole struct atomically.
func (s *Service) config() Config { return s.RuntimeConfig() }

// runtimeSettingKeys lists the config keys that can be swapped without a restart.
var runtimeSettingKeys = map[string]bool{
	"model_aliases": true, "api_key": true, "admin_key": true, "allowed_origins": true,
	"log_mode": true, "log_body_max_bytes": true, "log_max_bytes": true, "log_retention_days": true,
	"max_request_bytes": true, "queue_timeout_seconds": true, "max_concurrent_requests": true,
	"remote_retry_count": true, "remote_retry_base_delay_ms": true, "aggregate_tool_stream": true,
}

// ApplyRuntimeSettings hot-swaps the runtime settings of a running service. The
// live config is the base, so address, backend, transport and model routing keep
// their startup values: editing those still needs a restart. A rejected file
// leaves the running configuration untouched.
func (s *Service) ApplyRuntimeSettings(settings RuntimeSettingsFile) error {
	current := s.config()
	next := current
	settings.Apply(&next)
	next = NormalizeRuntimeSettings(next)
	if err := next.ValidateRuntimeSettings(); err != nil {
		return err
	}

	remoteChanged := retryCountValue(next.RemoteRetryCount) != retryCountValue(current.RemoteRetryCount) ||
		next.RemoteRetryBaseDelayMS != current.RemoteRetryBaseDelayMS ||
		next.RemoteBaseURL != current.RemoteBaseURL ||
		next.RemoteAuthFile != current.RemoteAuthFile ||
		next.RemoteProxyURL != current.RemoteProxyURL ||
		next.RemoteVersion != current.RemoteVersion ||
		next.Timeout != current.Timeout
	aliasesChanged := !stringMapsEqual(next.ModelAliases, current.ModelAliases)

	s.mu.Lock()
	s.cfg = next
	if remoteChanged {
		// The cached client carries retry and transport settings, so drop it and
		// let the next request rebuild from the new config.
		s.remoteClient = nil
	}
	if aliasesChanged {
		// Clearing the caches makes PreparePublicModel rebuild the catalogue with
		// the new aliases instead of serving the previous public names.
		s.modelMap = nil
		s.modelLimits = nil
		s.publicModelNames = nil
	}
	callback := s.OnSettingsApplied
	s.mu.Unlock()

	if callback != nil {
		callback(next)
	}
	return nil
}

func retryCountValue(value *int) int {
	if value == nil {
		return -1
	}
	return *value
}

func stringMapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if other, ok := b[key]; !ok || other != value {
			return false
		}
	}
	return true
}

// WatchConfigFile polls a config file and applies runtime edits as soon as they
// land. fsnotify is deliberately not a dependency: a coarse mtime/size poll is
// enough for a hand-edited personal config and keeps the build self-contained.
// Keys outside RuntimeSettingsFile are reported as restart-only.
func (s *Service) WatchConfigFile(ctx context.Context, path string, interval time.Duration, logf func(string, ...any)) {
	if strings.TrimSpace(path) == "" || interval <= 0 {
		return
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	defer func() {
		if err := recover(); err != nil {
			logf("config watcher stopped: %v", err)
		}
	}()

	var modified time.Time
	var size int64
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			info, err := os.Stat(path)
			if err != nil || info.IsDir() {
				// A missing file is normal while an editor writes it atomically.
				continue
			}
			stamp, currentSize := info.ModTime(), info.Size()
			if stamp.Equal(modified) && currentSize == size {
				continue
			}
			modified, size = stamp, currentSize
			s.applyConfigFile(path, logf)
		}
	}
}

func (s *Service) applyConfigFile(path string, logf func(string, ...any)) {
	raw, err := os.ReadFile(path)
	if err != nil {
		logf("config reload skipped, file unreadable: %v", err)
		return
	}
	var settings RuntimeSettingsFile
	if err := json.Unmarshal(raw, &settings); err != nil {
		logf("config reload rejected, keeping the running settings: %v", err)
		return
	}
	if err := s.ApplyRuntimeSettings(settings); err != nil {
		logf("config reload rejected, keeping the running settings: %v", err)
		return
	}
	logf("config reloaded from %s", path)

	// Report keys that the watcher cannot apply so the user knows to restart.
	var keys map[string]any
	if json.Unmarshal(raw, &keys) != nil {
		return
	}
	restart := make([]string, 0, len(keys))
	for key := range keys {
		if !runtimeSettingKeys[key] {
			restart = append(restart, key)
		}
	}
	if len(restart) > 0 {
		sort.Strings(restart)
		logf("these config keys need a proxy restart to take effect: %s", strings.Join(restart, ", "))
	}
}
