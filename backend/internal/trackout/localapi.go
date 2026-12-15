package trackout

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	// LocalAPIOwner isolates work submitted through the script API from every
	// NAS user's UI history, presets, and grants.
	LocalAPIOwner = "local-api"
	// LocalAPIPrefix is the only route namespace served on the local socket.
	LocalAPIPrefix = "/local/v1"

	localAPITokenBytes     = 32
	localAPIMinTokenLength = 16
)

// LoadOrCreateLocalToken reads the persistent script-API token, creating a
// strong random one on first use. The token is never sent to the browser.
func LoadOrCreateLocalToken(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("本地 API 令牌路径未设置")
	}
	data, err := os.ReadFile(path)
	if err == nil {
		token := strings.TrimSpace(string(data))
		if validLocalToken(token) {
			return token, nil
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}

	token, err := generateLocalToken()
	if err != nil {
		return "", err
	}
	if err := writeLocalTokenAtomic(path, token); err != nil {
		return "", err
	}
	return token, nil
}

func validLocalToken(token string) bool {
	return len(token) >= localAPIMinTokenLength && token == strings.TrimSpace(token)
}

func generateLocalToken() (string, error) {
	buf := make([]byte, localAPITokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成本地 API 令牌失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func writeLocalTokenAtomic(path, token string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	defer func() { _ = os.Remove(tmp) }()
	if err := os.WriteFile(tmp, []byte(token+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// NewLocalAPIHandler authenticates the token, maps a deliberately small set of
// routes onto the existing API handlers, and replaces identity headers with
// the dedicated local-api owner. Client-supplied user headers are ignored.
func NewLocalAPIHandler(cfg Config, mgr *Manager, guard *PathGuard, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !localTokenProvided(r, token) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="trackout-local"`)
			writeError(w, http.StatusUnauthorized, fmt.Errorf("本地 API 令牌无效"))
			return
		}
		apiPath, ok := localAPIPath(r.URL.Path)
		if !ok {
			writeError(w, http.StatusNotFound, fmt.Errorf("未知本地 API: %s", r.URL.Path))
			return
		}

		clone := r.Clone(r.Context())
		urlCopy := *r.URL
		urlCopy.Path = "/api/" + apiPath
		urlCopy.RawPath = ""
		clone.URL = &urlCopy
		clone.Header = r.Header.Clone()
		clone.Header.Del("Authorization")
		clone.Header.Del("X-Trackout-Token")
		clone.Header.Set("X-Trim-Userid", LocalAPIOwner)
		clone.Header.Set("X-Trim-Isadmin", "false")
		clone.Header.Set("X-Trim-Username", LocalAPIOwner)
		routeAPI(w, clone, cfg, mgr, guard)
	})
}

func localTokenProvided(r *http.Request, expected string) bool {
	if expected == "" {
		return false
	}
	supplied := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(supplied) >= 7 && strings.EqualFold(supplied[:7], "Bearer ") {
		supplied = strings.TrimSpace(supplied[7:])
	} else {
		supplied = strings.TrimSpace(r.Header.Get("X-Trackout-Token"))
	}
	if supplied == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(supplied), []byte(expected)) == 1
}

func localAPIPath(requestPath string) (string, bool) {
	if !strings.HasPrefix(requestPath, LocalAPIPrefix+"/") {
		return "", false
	}
	path := strings.Trim(strings.TrimPrefix(requestPath, LocalAPIPrefix), "/")
	if path == "" {
		return "", false
	}
	switch {
	case path == "health",
		path == "config",
		path == "paths",
		path == "scan",
		path == "probe",
		path == "tasks",
		path == "tasks/events",
		path == "tasks/cancel-all",
		path == "tasks/clear-history",
		path == "concurrency",
		path == "presets",
		path == "files":
		return path, true
	case strings.HasPrefix(path, "presets/") && strings.TrimPrefix(path, "presets/") != "":
		return path, true
	case strings.HasPrefix(path, "tasks/") && strings.HasSuffix(path, "/cancel"):
		return path, true
	default:
		return "", false
	}
}
