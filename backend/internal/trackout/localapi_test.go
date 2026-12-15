package trackout

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadOrCreateLocalToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "local_api_token")

	token, err := LoadOrCreateLocalToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if !validLocalToken(token) {
		t.Fatalf("generated token is not strong enough: %q", token)
	}
	again, err := LoadOrCreateLocalToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if again != token {
		t.Fatal("token should be stable across restarts")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("token file mode = %o, want 600", perm)
	}
}

func TestLocalAPIAuthAndOwner(t *testing.T) {
	dir := t.TempDir()
	guard := NewPathGuard([]string{dir})
	mgr := NewManager(Config{Concurrency: 1}, guard, nil, nil)
	defer func() { close(mgr.queue) }()
	cfg := Config{DefaultFormat: "flac", DefaultOutput: dir}
	handler := NewLocalAPIHandler(cfg, mgr, guard, "test-token-1234567890")

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/local/v1/config", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("missing token = %d, want 401", unauthorized.Code)
	}

	request := httptest.NewRequest(http.MethodGet, "/local/v1/config", nil)
	request.Header.Set("X-Trackout-Token", "test-token-1234567890")
	request.Header.Set("X-Trim-Userid", "999")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("authorized config = %d %q", recorder.Code, recorder.Body.String())
	}
	var data map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data["defaultFormat"] != "flac" {
		t.Fatalf("defaultFormat = %v, want flac", data["defaultFormat"])
	}

	saveBody := `{"name":"脚本预设","format":"mp3","bitrateKbps":192}`
	save := httptest.NewRequest(http.MethodPost, "/local/v1/presets", strings.NewReader(saveBody))
	save.Header.Set("Authorization", "Bearer test-token-1234567890")
	save.Header.Set("X-Trim-Userid", "999")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, save)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save preset = %d %q", recorder.Code, recorder.Body.String())
	}
	if len(mgr.presets.List("999")) != 0 {
		t.Fatal("client-supplied uid must not determine local API owner")
	}
	if len(mgr.presets.List(LocalAPIOwner)) != 1 {
		t.Fatal("local API preset should be stored under local-api owner")
	}

	blocked := httptest.NewRequest(http.MethodGet, "/local/v1/user-files", nil)
	blocked.Header.Set("Authorization", "Bearer test-token-1234567890")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, blocked)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("user-files route = %d, want 404", recorder.Code)
	}
}

func TestLocalAPIStillValidatesPaths(t *testing.T) {
	dir := t.TempDir()
	guard := NewPathGuard([]string{dir})
	mgr := NewManager(Config{Concurrency: 1}, guard, nil, nil)
	defer func() { close(mgr.queue) }()
	handler := NewLocalAPIHandler(Config{}, mgr, guard, "test-token-1234567890")

	body := `{"paths":["/definitely/outside/trackout"]}`
	request := httptest.NewRequest(http.MethodPost, "/local/v1/scan", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer test-token-1234567890")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("outside path = %d %q, want 400", recorder.Code, recorder.Body.String())
	}
}
