package remote

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var remoteBaseURLPattern = regexp.MustCompile(`https?://[^\s"'<>),\]}]+`)

func candidateConfigFiles() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	paths := []string{
		filepath.Join(home, ".qoder-cn", "shared_client", "extension", "server", "config.json"),
		filepath.Join(home, ".qoder-cn", "shared_client", "extension", "local", "config.json"),
		filepath.Join(home, ".qoder-cn", "shared_client", "bin", "config.json"),
		filepath.Join(home, ".qoder-cn", "shared_client", "cache", "app-config.json"),
		filepath.Join(home, ".qodercn", "extension", "server", "config.json"),
		filepath.Join(home, ".qodercn", "extension", "local", "config.json"),
		filepath.Join(home, ".qodercn", "bin", "config.json"),
		filepath.Join(home, "Library", "Application Support", "QoderCN", "SharedClientCache", "cache", "app-config.json"),
		filepath.Join(home, "Library", "Application Support", "Qoder", "SharedClientCache", "cache", "app-config.json"),
		filepath.Join(home, ".lingma", "extension", "server", "config.json"),
		filepath.Join(home, ".lingma", "extension", "local", "config.json"),
		filepath.Join(home, ".lingma", "bin", "config.json"),
		filepath.Join(home, "Library", "Application Support", "Lingma", "SharedClientCache", "cache", "app-config.json"),
		filepath.Join(home, ".config", "lingma-proxy", "config.json"),
		filepath.Join(home, ".config", "lingma-ipc-proxy", "config.json"),
		filepath.Join(home, ".qoder-cn", "shared_client", "logs", "qodercn.log"),
		filepath.Join(home, ".qoder-cn", "shared_client", "logs", "qodercn-extension.log"),
		filepath.Join(home, ".qodercn", "logs", "qodercn.log"),
		filepath.Join(home, ".qodercn", "logs", "qodercn-extension.log"),
		filepath.Join(home, ".qodercn", "vscode", "sharedClientCache", "logs", "qodercn.log"),
		filepath.Join(home, ".qodercn", "vscode", "sharedClientCache", "logs", "qodercn-extension.log"),
		filepath.Join(home, ".lingma", "logs", "lingma.log"),
		filepath.Join(home, ".lingma", "logs", "lingma-extension.log"),
		filepath.Join(home, ".lingma", "vscode", "sharedClientCache", "logs", "lingma.log"),
		filepath.Join(home, ".lingma", "vscode", "sharedClientCache", "logs", "lingma-extension.log"),
	}
	for _, root := range lingmaLogRoots(home) {
		paths = append(paths, recentLingmaAppLogs(root)...)
	}
	for _, root := range windowsAppDataRoots() {
		paths = append(paths, windowsSharedClientConfigFiles(root)...)
	}
	for _, root := range jetBrainsRoots() {
		paths = append(paths, jetBrainsOptionFiles(root)...)
	}
	return paths
}

func uniqueBaseURLHints(hints []BaseURLHint) []BaseURLHint {
	seen := make(map[string]struct{}, len(hints))
	out := make([]BaseURLHint, 0, len(hints))
	for _, hint := range hints {
		url := strings.TrimRight(strings.TrimSpace(hint.URL), "/")
		if url == "" {
			continue
		}
		if _, ok := seen[url]; ok {
			continue
		}
		seen[url] = struct{}{}
		out = append(out, BaseURLHint{URL: url, Source: hint.Source})
	}
	return out
}

func sortBaseURLHints(hints []BaseURLHint) []BaseURLHint {
	sort.SliceStable(hints, func(i, j int) bool {
		return baseURLHintScore(hints[i].URL) > baseURLHintScore(hints[j].URL)
	})
	return hints
}

func baseURLHintScore(raw string) int {
	parsed, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	host := strings.ToLower(parsed.Host)
	switch {
	case strings.HasSuffix(host, ".rdc.aliyuncs.com"):
		return 100
	case isKnownEnterpriseRemoteHost(host):
		return 90
	case host == "lingma.alibabacloud.com":
		return 50
	case host == "lingma-api.tongyi.aliyun.com":
		return 10
	default:
		return 80
	}
}

func windowsAppDataRoots() []string {
	roots := make([]string, 0, 3)
	for _, envName := range []string{"APPDATA", "LOCALAPPDATA", "ProgramData"} {
		if value := strings.TrimSpace(os.Getenv(envName)); value != "" {
			roots = append(roots, value)
		}
	}
	return uniqueStrings(roots)
}

func windowsSharedClientConfigFiles(root string) []string {
	paths := make([]string, 0)
	for _, appName := range []string{"QoderCN", "Qoder", "Lingma"} {
		paths = append(paths,
			filepath.Join(root, appName, "SharedClientCache", "cache", "app-config.json"),
			filepath.Join(root, appName, "shared_client", "cache", "app-config.json"),
			filepath.Join(root, appName, "cache", "app-config.json"),
		)
	}
	return paths
}

func readBaseURLHint(path string) string {
	body, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return extractBaseURLFromText(string(body))
	}
	if value := findBaseURL(value); value != "" {
		return value
	}
	return extractBaseURLFromText(string(body))
}

func findBaseURL(value any) string {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "base") || strings.Contains(lower, "domain") || strings.Contains(lower, "url") {
				if text, ok := item.(string); ok && strings.HasPrefix(strings.TrimSpace(text), "http") && (strings.Contains(strings.ToLower(text), "lingma") || strings.Contains(strings.ToLower(text), "qoder")) {
					return strings.TrimSpace(text)
				}
			}
			if nested := findBaseURL(item); nested != "" {
				return nested
			}
		}
	case []any:
		for _, item := range typed {
			if nested := findBaseURL(item); nested != "" {
				return nested
			}
		}
	}
	return ""
}

func lingmaLogRoots(home string) []string {
	roots := []string{
		filepath.Join(home, ".lingma", "logs"),
		filepath.Join(home, ".lingma", "vscode", "sharedClientCache", "logs"),
		filepath.Join(home, ".qoder-cn", "shared_client", "logs"),
		filepath.Join(home, ".qoder-cn", "shared_client", "cli", "logs"),
		filepath.Join(home, ".qoder-cn", "logs"),
		filepath.Join(home, ".qodercn", "logs"),
		filepath.Join(home, ".qodercn", "vscode", "sharedClientCache", "logs"),
		filepath.Join(home, "Library", "Application Support", "Lingma", "logs"),
		filepath.Join(home, "Library", "Application Support", "Lingma", "SharedClientCache", "logs"),
		filepath.Join(home, "Library", "Application Support", "Lingma", "SharedClientCache", "cli", "logs"),
		filepath.Join(home, "Library", "Application Support", "QoderCN", "logs"),
		filepath.Join(home, "Library", "Application Support", "QoderCN", "SharedClientCache", "logs"),
		filepath.Join(home, "Library", "Application Support", "QoderCN", "SharedClientCache", "cli", "logs"),
		filepath.Join(home, "Library", "Application Support", "Qoder", "logs"),
		filepath.Join(home, "Library", "Application Support", "Qoder", "SharedClientCache", "logs"),
		filepath.Join(home, "Library", "Application Support", "Qoder", "SharedClientCache", "cli", "logs"),
	}
	for _, envName := range []string{"APPDATA", "LOCALAPPDATA", "ProgramData"} {
		if value := strings.TrimSpace(os.Getenv(envName)); value != "" {
			roots = append(roots,
				filepath.Join(value, "Lingma", "logs"),
				filepath.Join(value, "Lingma", "SharedClientCache", "logs"),
				filepath.Join(value, "Lingma", "SharedClientCache", "cli", "logs"),
				filepath.Join(value, "QoderCN", "logs"),
				filepath.Join(value, "QoderCN", "SharedClientCache", "logs"),
				filepath.Join(value, "QoderCN", "SharedClientCache", "cli", "logs"),
				filepath.Join(value, "Qoder", "logs"),
				filepath.Join(value, "Qoder", "SharedClientCache", "logs"),
				filepath.Join(value, "Qoder", "SharedClientCache", "cli", "logs"),
				filepath.Join(value, "Code", "User", "globalStorage", "alibaba-cloud.tongyi-lingma", "logs"),
			)
		}
	}
	for _, root := range jetBrainsRoots() {
		roots = append(roots, jetBrainsLogRoots(root)...)
	}
	if value := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); value != "" {
		roots = append(roots, filepath.Join(value, "Lingma", "logs"))
		roots = append(roots, filepath.Join(value, "QoderCN", "logs"))
	}
	if value := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); value != "" {
		roots = append(roots, filepath.Join(value, "Lingma", "logs"))
		roots = append(roots, filepath.Join(value, "QoderCN", "logs"))
	}
	roots = append(roots,
		filepath.Join(home, ".config", "Lingma", "logs"),
		filepath.Join(home, ".config", "QoderCN", "logs"),
		filepath.Join(home, ".local", "state", "Lingma", "logs"),
		filepath.Join(home, ".local", "state", "QoderCN", "logs"),
	)
	return uniqueStrings(roots)
}

func jetBrainsRoots() []string {
	roots := make([]string, 0, 2)
	for _, envName := range []string{"APPDATA", "LOCALAPPDATA"} {
		if value := strings.TrimSpace(os.Getenv(envName)); value != "" {
			roots = append(roots, filepath.Join(value, "JetBrains"))
		}
	}
	return uniqueStrings(roots)
}

func jetBrainsProductDirs(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	dirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := strings.ToLower(entry.Name())
		if strings.Contains(name, "idea") ||
			strings.Contains(name, "webstorm") ||
			strings.Contains(name, "pycharm") ||
			strings.Contains(name, "goland") ||
			strings.Contains(name, "clion") ||
			strings.Contains(name, "datagrip") ||
			strings.Contains(name, "phpstorm") ||
			strings.Contains(name, "rider") ||
			strings.Contains(name, "rubymine") {
			dirs = append(dirs, filepath.Join(root, entry.Name()))
		}
	}
	sort.Strings(dirs)
	return dirs
}

func jetBrainsLogRoots(root string) []string {
	dirs := jetBrainsProductDirs(root)
	roots := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		roots = append(roots, filepath.Join(dir, "log"))
	}
	return roots
}

func jetBrainsOptionFiles(root string) []string {
	dirs := jetBrainsProductDirs(root)
	paths := make([]string, 0)
	for _, dir := range dirs {
		optionsDir := filepath.Join(dir, "options")
		entries, err := os.ReadDir(optionsDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := strings.ToLower(entry.Name())
			if !(strings.Contains(name, "lingma") ||
				strings.Contains(name, "qoder") ||
				strings.Contains(name, "tongyi") ||
				strings.Contains(name, "alibaba")) {
				continue
			}
			if strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".properties") {
				paths = append(paths, filepath.Join(optionsDir, entry.Name()))
			}
		}
	}
	sort.Strings(paths)
	return paths
}

func recentLingmaAppLogs(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	type logDir struct {
		path    string
		modTime int64
	}
	dirs := make([]logDir, 0, len(entries))
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			appendCandidateLogPath(&paths, filepath.Join(root, entry.Name()), entry.Name())
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		dirs = append(dirs, logDir{path: filepath.Join(root, entry.Name()), modTime: info.ModTime().UnixNano()})
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].modTime > dirs[j].modTime })
	if len(dirs) > 5 {
		dirs = dirs[:5]
	}
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir.path, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}
			appendCandidateLogPath(&paths, path, entry.Name())
			return nil
		})
	}
	return paths
}

func appendCandidateLogPath(paths *[]string, path, name string) {
	lowerName := strings.ToLower(name)
	if lowerName == "renderer.log" ||
		lowerName == "sharedprocess.log" ||
		lowerName == "main.log" ||
		lowerName == "network.log" ||
		lowerName == "network-shared.log" ||
		lowerName == "agent.log" ||
		lowerName == "qoder.log" ||
		lowerName == "qodercn.log" ||
		lowerName == "lingma.log" ||
		lowerName == "lingma-extension.log" ||
		lowerName == "idea.log" ||
		lowerName == "webstorm.log" ||
		lowerName == "pycharm.log" ||
		lowerName == "goland.log" ||
		lowerName == "clion.log" ||
		lowerName == "datagrip.log" ||
		lowerName == "phpstorm.log" ||
		lowerName == "rider.log" ||
		lowerName == "rubymine.log" ||
		strings.HasSuffix(name, "Lingma.log") ||
		strings.Contains(lowerName, "lingma") && strings.HasSuffix(lowerName, ".log") ||
		strings.Contains(lowerName, "qoder") && strings.HasSuffix(lowerName, ".log") ||
		strings.Contains(lowerName, "tongyi") && strings.HasSuffix(lowerName, ".log") ||
		strings.Contains(lowerName, "alibaba") && strings.HasSuffix(lowerName, ".log") {
		*paths = append(*paths, path)
	}
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func extractBaseURLFromText(text string) string {
	matches := remoteBaseURLPattern.FindAllString(text, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		if value := normalizeRemoteAPIRequestURL(matches[i]); value != "" {
			return value
		}
	}
	for _, marker := range []string{
		"endpoint config:",
		"Endpoint:",
		"configGeneralDedicatedUrl",
		"dedicatedUrl",
		"Lingma endpoint configured",
		"Lingma endpoint from --api-endpoint flag",
		"Using service url:",
	} {
		if value := extractBaseURLAfterMarker(text, marker); value != "" {
			return value
		}
	}
	for i := len(matches) - 1; i >= 0; i-- {
		if value := normalizeRemoteBaseURLHint(matches[i]); value != "" {
			return value
		}
	}
	return ""
}

func extractBaseURLAfterMarker(text, marker string) string {
	lowerText := strings.ToLower(text)
	lowerMarker := strings.ToLower(marker)
	index := strings.LastIndex(lowerText, lowerMarker)
	if index < 0 {
		return ""
	}
	tail := text[index+len(marker):]
	if strings.HasPrefix(lowerMarker, "https://") {
		tail = marker + tail
	}
	for _, field := range strings.Fields(tail) {
		field = strings.Trim(field, `"'<>),]}`)
		if value := normalizeRemoteBaseURLHint(field); value != "" {
			return value
		}
	}
	return ""
}

func normalizeRemoteBaseURLHint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "ttps://") {
		raw = "h" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	if !isRemoteAPIURL(parsed) {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

func normalizeRemoteAPIRequestURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "ttps://") {
		raw = "h" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	if !isRemoteAPIRequestPath(parsed.EscapedPath()) {
		return ""
	}
	if !isRemoteAPIURL(parsed) {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

func isRemoteAPIRequestPath(path string) bool {
	path = strings.ToLower(path)
	if path == "/algo" || strings.HasPrefix(path, "/algo/") {
		return true
	}
	return strings.Contains(path, "/api/v2/model/list") ||
		strings.Contains(path, "/agent_chat_generation") ||
		strings.Contains(path, "/remoteagent/") ||
		strings.Contains(path, "/lingma/login") ||
		strings.Contains(path, "/extension/config/pull")
}

func isRemoteAPIURL(parsed *url.URL) bool {
	host := strings.ToLower(parsed.Host)
	if host == "" {
		return false
	}
	if isStaticAssetHost(host) {
		return false
	}
	path := strings.ToLower(parsed.EscapedPath())
	if strings.Contains(path, "/download") ||
		strings.Contains(path, "/extension/") ||
		strings.HasSuffix(path, ".zip") ||
		strings.HasSuffix(path, ".vsix") ||
		strings.HasSuffix(path, ".dmg") ||
		strings.HasSuffix(path, ".exe") {
		return false
	}
	return true
}

func isStaticAssetHost(host string) bool {
	return strings.Contains(host, ".oss-") ||
		strings.Contains(host, "oss-rg-") ||
		strings.Contains(host, ".oss.") ||
		strings.Contains(host, "marketplace.visualstudio.com") ||
		strings.Contains(host, "downloads.marketplace.jetbrains.com")
}

func isKnownEnterpriseRemoteHost(host string) bool {
	return strings.HasSuffix(host, ".rdc.aliyuncs.com") ||
		(strings.Contains(host, "lingma") && host != "lingma.alibabacloud.com" && host != "lingma-api.tongyi.aliyun.com") ||
		strings.Contains(host, "qoder")
}
