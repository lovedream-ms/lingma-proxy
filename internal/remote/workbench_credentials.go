package remote

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// WorkbenchAuth preserves the refreshable login and its enterprise routing
// context when exporting to a headless host. Never log this structure.
type WorkbenchAuth struct {
	RuntimeVersion        string `json:"runtimeVersion,omitempty"`
	SchemaVersion         int    `json:"schemaVersion"`
	AuthenticationContext string `json:"authenticationContext"`
	Token                 string `json:"token"`
	RefreshToken          string `json:"refreshToken"`
	ExpiresAt             string `json:"expiresAt"`
	RefreshTokenExpiresAt string `json:"refreshTokenExpiresAt,omitempty"`
	User                  struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"user"`
	Gateway   string `json:"gateway,omitempty"`
	Version   string `json:"version,omitempty"`
	MachineID string `json:"machineId,omitempty"`
}

type workbenchJob struct {
	inputHash  [32]byte
	credential Credential
}

var workbenchJobs = struct {
	sync.Mutex
	entries map[string]workbenchJob
}{entries: make(map[string]workbenchJob)}

func workbenchRoots() []string {
	if root := os.Getenv("LINGMA_QODER_APP_DIR"); root != "" {
		return []string{expandHome(root)}
	}
	// An explicit legacy profile override must remain isolated from real logins.
	if os.Getenv("LINGMA_CACHE_DIR") != "" {
		return nil
	}
	var roots []string
	if root := os.Getenv("APPDATA"); root != "" {
		roots = append(roots, filepath.Join(root, "com.qodercn.app.stable"))
	}
	if root := os.Getenv("XDG_CONFIG_HOME"); root != "" {
		roots = append(roots, filepath.Join(root, "com.qodercn.app.stable"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, ".config", "com.qodercn.app.stable"), filepath.Join(home, "Library", "Application Support", "com.qodercn.app.stable"))
	}
	return uniquePathStrings(roots)
}

func loadWorkbenchCredential() (Credential, bool, error) {
	for _, root := range workbenchRoots() {
		source := filepath.Join(root, "auth.v1.dat")
		if _, err := os.Stat(source); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return Credential{}, true, fmt.Errorf("read Qoder workbench login: %w", err)
		}
		plain, supported, err := readWorkbenchUser(root)
		if !supported {
			return Credential{}, true, fmt.Errorf("本平台暂不支持读取新版 Qoder 登录，请使用导出的 credentials.json")
		}
		if err != nil {
			return Credential{}, true, fmt.Errorf("读取新版 Qoder 登录失败: %w", err)
		}
		var auth WorkbenchAuth
		err = json.Unmarshal(plain, &auth)
		clear(plain)
		if err != nil {
			return Credential{}, true, fmt.Errorf("invalid Qoder workbench login format")
		}
		if data, err := os.ReadFile(filepath.Join(root, "auth.machine-id")); err == nil {
			auth.MachineID = strings.TrimSpace(string(data))
		}
		if home, err := os.UserHomeDir(); err == nil {
			var status struct {
				Version string `json:"version"`
			}
			if data, err := os.ReadFile(filepath.Join(home, ".qoder-cn", ".qoder-app-status.json")); err == nil && json.Unmarshal(data, &status) == nil {
				auth.Version = strings.TrimSpace(status.Version)
			}
		}
		cred, err := resolveWorkbenchCredential(auth, source, false)
		return cred, true, err
	}
	return Credential{}, false, nil
}

func workbenchContext(auth WorkbenchAuth) (openapi, clientID, gateway string, err error) {
	var context []string
	if auth.SchemaVersion != 1 || auth.User.ID == "" || auth.Token == "" || json.Unmarshal([]byte(auth.AuthenticationContext), &context) != nil || len(context) != 4 || context[2] == "" {
		return "", "", "", fmt.Errorf("invalid Qoder workbench authentication context; sign in to Qoder again")
	}
	for _, raw := range context[:2] {
		u, parseErr := url.Parse(raw)
		if parseErr != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.Fragment != "" {
			return "", "", "", fmt.Errorf("invalid Qoder workbench authentication endpoint")
		}
	}
	openapi, clientID = strings.TrimRight(context[1], "/"), context[2]
	gateway = strings.TrimRight(auth.Gateway, "/")
	if gateway == "" {
		u, _ := url.Parse(context[0])
		if strings.HasSuffix(u.Hostname(), ".vpc.qoder.com.cn") {
			u.Host = strings.TrimSuffix(u.Hostname(), ".vpc.qoder.com.cn") + "-gateway.vpc.qoder.com.cn"
		} else {
			u.Host = "gateway.qoder.com.cn"
		}
		u.Path, u.RawPath = "", ""
		gateway = strings.TrimRight(u.String(), "/")
	}
	u, parseErr := url.Parse(gateway)
	if parseErr != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", "", fmt.Errorf("invalid Qoder workbench inference endpoint")
	}
	return openapi, clientID, gateway, nil
}

type workbenchTokenResponse struct {
	Token                 string `json:"token"`
	DeviceToken           string `json:"device_token"`
	ExpiresAt             string `json:"expires_at"`
	ExpiresIn             int64  `json:"expires_in"`
	RefreshToken          string `json:"refresh_token"`
	RefreshTokenExpiresAt string `json:"refresh_token_expires_at"`
}

func workbenchTokenRequest(endpoint, token string, payload any) (workbenchTokenResponse, error) {
	var result workbenchTokenResponse
	body, err := json.Marshal(payload)
	if err != nil {
		return result, err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return result, fmt.Errorf("invalid Qoder authentication request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return result, fmt.Errorf("Qoder authentication service unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Authentication responses can contain secrets; report status only.
		return result, fmt.Errorf("Qoder authentication status %d; open Qoder and sign in again if credentials were rejected", resp.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1024*1024)).Decode(&result) != nil {
		return result, fmt.Errorf("invalid Qoder authentication response")
	}
	if result.Token == "" {
		result.Token = result.DeviceToken
	}
	if result.Token == "" {
		return result, fmt.Errorf("Qoder authentication response has no token")
	}
	if result.ExpiresAt == "" && result.ExpiresIn > 0 {
		result.ExpiresAt = time.Now().Add(time.Duration(result.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	return result, nil
}

func resolveWorkbenchCredential(auth WorkbenchAuth, source string, portable bool) (Credential, error) {
	openapi, clientID, gateway, err := workbenchContext(auth)
	if err != nil {
		return Credential{}, err
	}
	input, _ := json.Marshal(auth)
	hash := sha256.Sum256(input)
	clear(input)
	workbenchJobs.Lock()
	defer workbenchJobs.Unlock()
	if cached, ok := workbenchJobs.entries[source]; ok && cached.inputHash == hash && !IsExpired(cached.credential, time.Minute) {
		return cached.credential, nil
	}
	rotated := false
	if expiry, err := time.Parse(time.RFC3339, auth.ExpiresAt); err != nil || time.Until(expiry) < time.Minute {
		if !portable || auth.RefreshToken == "" {
			return Credential{}, fmt.Errorf("新版 Qoder 登录已过期，请打开 Qoder 刷新登录后重试")
		}
		refreshed, err := workbenchTokenRequest(openapi+"/api/v1/deviceToken/refresh", "", map[string]string{"refresh_token": auth.RefreshToken})
		if err != nil {
			return Credential{}, err
		}
		auth.Token, auth.ExpiresAt = refreshed.Token, refreshed.ExpiresAt
		if refreshed.RefreshToken != "" {
			auth.RefreshToken = refreshed.RefreshToken
		}
		if refreshed.RefreshTokenExpiresAt != "" {
			auth.RefreshTokenExpiresAt = refreshed.RefreshTokenExpiresAt
		}
		// Persist rotated refresh credentials before issuing another request.
		cred, err := buildWorkbenchCredential(auth, auth.Token, auth.ExpiresAt, source, gateway)
		if err != nil {
			return Credential{}, err
		}
		if err := SaveCredentialFile(cred, source); err != nil {
			return Credential{}, fmt.Errorf("save refreshed Qoder portable login: %w", err)
		}
		rotated = true
	}
	job, err := workbenchTokenRequest(openapi+"/api/v1/me/jobToken", auth.Token, map[string]string{"clientId": clientID})
	if err != nil {
		return Credential{}, err
	}
	cred, err := buildWorkbenchCredential(auth, job.Token, job.ExpiresAt, source, gateway)
	if err != nil {
		return Credential{}, err
	}
	if len(workbenchJobs.entries) >= 16 {
		clear(workbenchJobs.entries)
	}
	if rotated {
		// The next load reads the normalized context saved above.
		input, _ := json.Marshal(cred.Workbench)
		hash = sha256.Sum256(input)
		clear(input)
	}
	workbenchJobs.entries[source] = workbenchJob{inputHash: hash, credential: cred}
	return cred, nil
}

func buildWorkbenchCredential(auth WorkbenchAuth, token, expires, source, gateway string) (Credential, error) {
	key, info, err := encryptDesktopUser(desktopUser{ID: auth.User.ID, Name: auth.User.Name, Email: auth.User.Email, Token: token, LoginSource: "workbench"})
	if err != nil {
		return Credential{}, err
	}
	if auth.RuntimeVersion == "" {
		// COSY's version is the bundled CLI protocol version, not the desktop
		// shell version. The latter hides routes such as Fast (minimum 1.1.66).
		auth.RuntimeVersion = "1.1.75-hotfix.1"
	}
	if auth.MachineID == "" {
		auth.MachineID = auth.User.ID
	}
	auth.Gateway = gateway
	expiry, err := time.Parse(time.RFC3339, expires)
	if err != nil || !expiry.After(time.Now()) {
		return Credential{}, fmt.Errorf("Qoder returned an invalid or expired token expiry")
	}
	cred := Credential{CosyKey: key, EncryptUserInfo: info, UserID: auth.User.ID, MachineID: auth.MachineID, Source: source, TokenExpireTime: expiry.UnixMilli(), Workbench: &auth,
		Desktop: &DesktopCredentialContext{BaseURL: gateway, InferenceURL: gateway, Version: auth.RuntimeVersion, ClientType: "10", DataPolicy: "AGREE"}}
	return cred, validateCredential(cred)
}
