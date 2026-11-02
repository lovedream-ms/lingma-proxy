package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWorkbenchPortableRefreshAndProxyRequests(t *testing.T) {
	var jobs, refreshes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/deviceToken/refresh":
			refreshes.Add(1)
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if body["refresh_token"] != "device-refresh" {
				t.Error("wrong refresh token")
			}
			fmt.Fprint(w, `{"device_token":"fresh-device","refresh_token":"rotated-refresh","expires_at":"2099-01-01T00:00:00Z"}`)
		case "/api/v1/me/jobToken":
			jobs.Add(1)
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if r.Header.Get("Authorization") != "Bearer fresh-device" || body["clientId"] != "app-client" {
				t.Error("job exchange lost authentication context")
			}
			fmt.Fprint(w, `{"token":"job-secret","expires_at":"2099-01-01T00:00:00Z"}`)
		case modelListPath, chatPath:
			if r.Header.Get("Cosy-Clienttype") != "10" || r.Header.Get("Cosy-Business-Product") != "app" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer COSY.") {
				t.Error("workbench identity or signature missing")
			}
			if r.URL.Path == modelListPath {
				fmt.Fprint(w, `{"app":[{"key":"test-model","display_name":"Test","enable":true},{"key":"limited-model","display_name":"Limited","enable":false}]}`)
			} else {
				var body struct{ Business struct{ Product string } }
				json.NewDecoder(r.Body).Decode(&body)
				if body.Business.Product != "app" {
					t.Error("wrong inference product")
				}
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n\ndata: [DONE]\n\n")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	contextJSON, _ := json.Marshal([]string{server.URL, server.URL, "app-client", "prod"})
	auth := WorkbenchAuth{SchemaVersion: 1, AuthenticationContext: string(contextJSON), Token: "expired-device", RefreshToken: "device-refresh", ExpiresAt: "2000-01-01T00:00:00Z", Gateway: server.URL}
	auth.User.ID = "test-user"
	path := filepath.Join(t.TempDir(), "credentials.json")
	var stored storedCredentialFile
	stored.Auth.Workbench = &auth
	data, _ := json.Marshal(stored)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	client := New(Config{AuthFile: path, Timeout: time.Second})
	models, err := client.ListModels(context.Background())
	if err != nil || len(models) != 2 {
		t.Fatalf("catalog: %v %v", models, err)
	}
	if models[1].Enabled == nil || *models[1].Enabled || models[1].Enable {
		t.Fatal("upstream disabled state was not retained")
	}
	if models[0].Enabled == nil || !*models[0].Enabled {
		t.Fatal("enabled route was hidden")
	}
	result, err := client.chatAttempt(context.Background(), ChatRequest{Model: "test-model", Prompt: "hello"}, nil)
	if err != nil || result.Text != "OK" {
		t.Fatalf("chat: %v %v", result, err)
	}
	// The first refresh rotates the device credential. Reload must retain it,
	// and subsequent calls must reuse the job instead of exchanging per request.
	if _, err := client.ListModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if refreshes.Load() != 1 || jobs.Load() != 1 {
		t.Fatalf("unbounded refreshes/jobs: %d/%d", refreshes.Load(), jobs.Load())
	}
	data, _ = os.ReadFile(path)
	if err := json.Unmarshal(data, &stored); err != nil || stored.Auth.Workbench.RefreshToken != "rotated-refresh" {
		t.Fatal("rotated credential was not persisted")
	}
	if strings.Contains(string(data), "job-secret") {
		t.Fatal("raw job token must not be exported")
	}
}

func TestWorkbenchContextAndRejectedLogin(t *testing.T) {
	for _, raw := range []string{"bad", `["https://qoder.cn","https://x","client"]`, `["https://qoder.cn","file:///secret","client","prod"]`} {
		auth := WorkbenchAuth{SchemaVersion: 1, AuthenticationContext: raw, Token: "token"}
		auth.User.ID = "user"
		if _, _, _, err := workbenchContext(auth); err == nil {
			t.Fatal("invalid context accepted")
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		fmt.Fprint(w, `{"token":"secret-never-log"}`)
	}))
	defer server.Close()
	if _, err := workbenchTokenRequest(server.URL, "token", nil); err == nil || strings.Contains(err.Error(), "secret-never-log") {
		t.Fatal("rejection not safely reported")
	}
}
