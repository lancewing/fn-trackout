package trackout

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Version is injected at build time via
// -ldflags "-X fn-trackout/internal/trackout.Version=<version>".
// Local `go run` without ldflags reports "dev".
var Version = "dev"

// NewRootHandler serves both the bare API (local development) and the fnOS
// gateway prefix /app/trackout (the official example registers both).
func NewRootHandler(cfg Config, mgr *Manager, guard *PathGuard) http.Handler {
	mux := http.NewServeMux()
	registerAPI(mux, cfg, mgr, guard)
	mux.Handle("/", staticHandler(cfg.UIDir))

	prefix := strings.TrimRight(cfg.GatewayPrefix, "/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if prefix == "" {
			mux.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == prefix {
			http.Redirect(w, r, prefix+"/", http.StatusFound)
			return
		}
		if strings.HasPrefix(r.URL.Path, prefix+"/") {
			clone := r.Clone(r.Context())
			urlCopy := *r.URL
			urlCopy.Path = strings.TrimPrefix(r.URL.Path, prefix)
			urlCopy.RawPath = ""
			clone.URL = &urlCopy
			mux.ServeHTTP(w, clone)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func registerAPI(mux *http.ServeMux, cfg Config, mgr *Manager, guard *PathGuard) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routeAPI(w, r, cfg, mgr, guard)
	})
	mux.Handle("/api/", handler)
	mux.Handle("/api", handler)
}

func routeAPI(w http.ResponseWriter, r *http.Request, cfg Config, mgr *Manager, guard *PathGuard) {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api"), "/")
	switch {
	case path == "health" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	case path == "config" && r.Method == http.MethodGet:
		handleConfig(w, r, cfg, mgr, guard)
	case path == "presets" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"presets": mgr.AllPresets(requestUser(r))})
	case path == "presets" && r.Method == http.MethodPost:
		handleSavePreset(w, r, mgr)
	case strings.HasPrefix(path, "presets/") && r.Method == http.MethodDelete:
		handleDeletePreset(w, r, mgr, strings.TrimPrefix(path, "presets/"))
	case path == "concurrency" && r.Method == http.MethodPost:
		handleSetConcurrency(w, r, mgr)
	case path == "paths" && r.Method == http.MethodGet:
		handlePaths(w, r, guard)
	case path == "user-files" && r.Method == http.MethodGet:
		handleUserFiles(w, r, guard)
	case path == "user-files/grant" && r.Method == http.MethodPost:
		handleGrantUserFiles(w, r, cfg, guard)
	case path == "user-files/refresh" && r.Method == http.MethodPost:
		handleRefreshUserFiles(w, r, cfg, guard)
	case path == "scan" && r.Method == http.MethodPost:
		handleScan(w, r, guard)
	case path == "probe" && r.Method == http.MethodPost:
		handleProbe(w, r, cfg, guard)
	case path == "tasks" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"tasks": mgr.List(requestUser(r))})
	case path == "tasks" && r.Method == http.MethodPost:
		handleCreateTasks(w, r, mgr)
	case path == "files" && r.Method == http.MethodGet:
		handleResultFile(w, r, mgr, guard)
	case path == "tasks/events" && r.Method == http.MethodGet:
		handleTaskEvents(w, r, mgr)
	case path == "tasks/cancel-all" && r.Method == http.MethodPost:
		writeJSON(w, http.StatusOK, map[string]any{"tasks": mgr.CancelAll(requestUser(r))})
	case path == "tasks/clear-history" && r.Method == http.MethodPost:
		owner := requestUser(r)
		cleared := mgr.ClearHistory(owner)
		writeJSON(w, http.StatusOK, map[string]any{"cleared": cleared, "tasks": mgr.List(owner)})
	case strings.HasPrefix(path, "tasks/") && strings.HasSuffix(path, "/cancel") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "tasks/"), "/cancel")
		task, err := mgr.Cancel(id, requestUser(r))
		if err != nil {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task})
	default:
		writeError(w, http.StatusNotFound, fmt.Errorf("未知接口: %s %s", r.Method, r.URL.Path))
	}
}

// requestUser trusts only the identity injected by the fnOS gateway.
func requestUser(r *http.Request) string {
	user := strings.TrimSpace(r.Header.Get("X-Trim-Userid"))
	if user == "" {
		return "local"
	}
	return user
}

// requestUID requires the numeric uid injected by the fnOS gateway. Open API
// calls must never use a uid supplied by the client.
func requestUID(r *http.Request) (int, error) {
	user := requestUser(r)
	if user == "" || user == "local" {
		return 0, fmt.Errorf("当前环境未提供 NAS 用户身份")
	}
	uid, err := strconv.Atoi(user)
	if err != nil || uid <= 0 {
		return 0, fmt.Errorf("无法识别当前 NAS 用户身份")
	}
	return uid, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func decodeJSON(r *http.Request, dst any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("请求 JSON 无效: %w", err)
	}
	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func handleConfig(w http.ResponseWriter, r *http.Request, cfg Config, mgr *Manager, guard *PathGuard) {
	defaultFormat := cfg.DefaultFormat
	if defaultFormat == "" {
		defaultFormat = "mp3"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":               Version,
		"roots":                 guard.RootsForOwner(requestUser(r)),
		"defaultOutput":         cfg.DefaultOutput,
		"formats":               SupportedFormats(),
		"presets":               mgr.AllPresets(requestUser(r)),
		"defaultFormat":         defaultFormat,
		"defaultBitrateKbps":    192,
		"defaultSampleRate":     0,
		"defaultChannels":       0,
		"defaultNameFilter":     DefaultNameFilter,
		"defaultBuiltInCleanup": DefaultBuiltInCleanup,
		"concurrency":           mgr.Concurrency(),
		"minConcurrency":        minConcurrency,
		"maxConcurrency":        maxConcurrency,
		"historyLimit":          historyLimit,
		"ffmpegReady":           fileExists(cfg.FFmpeg),
		"ffprobeReady":          fileExists(cfg.FFprobe),
	})
}

func handleSavePreset(w http.ResponseWriter, r *http.Request, mgr *Manager) {
	var preset Preset
	if err := decodeJSON(r, &preset); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	presets, err := mgr.SavePreset(requestUser(r), preset)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"presets": presets})
}

func handleDeletePreset(w http.ResponseWriter, r *http.Request, mgr *Manager, name string) {
	presets, err := mgr.DeletePreset(requestUser(r), name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"presets": presets})
}

type concurrencyRequest struct {
	Concurrency int `json:"concurrency"`
}

func handleSetConcurrency(w http.ResponseWriter, r *http.Request, mgr *Manager) {
	var req concurrencyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	value, err := mgr.SetConcurrency(req.Concurrency)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"concurrency": value})
}

func handlePaths(w http.ResponseWriter, r *http.Request, guard *PathGuard) {
	input := strings.TrimSpace(r.URL.Query().Get("path"))
	if input == "" {
		entries := make([]PathEntry, 0)
		for _, root := range guard.RootsForOwner(requestUser(r)) {
			info, err := os.Stat(root)
			if err != nil {
				continue
			}
			entries = append(entries, PathEntry{
				Name:    filepath.Base(root),
				Path:    root,
				IsDir:   true,
				ModTime: info.ModTime().UTC().Format(time.RFC3339),
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
		return
	}
	entries, err := guard.ListDirForOwner(requestUser(r), input)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

type scanRequest struct {
	Paths           []string `json:"paths"`
	Recursive       bool     `json:"recursive"`
	Extensions      []string `json:"extensions"`
	MinSizeMB       float64  `json:"minSizeMB"`
	MaxSizeMB       float64  `json:"maxSizeMB"`
	ExcludeKeywords []string `json:"excludeKeywords"`
}

func handleScan(w http.ResponseWriter, r *http.Request, guard *PathGuard) {
	var req scanRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(req.Paths) == 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("请至少选择一个扫描目录"))
		return
	}
	var minSize, maxSize int64
	if req.MinSizeMB > 0 {
		minSize = int64(req.MinSizeMB * 1024 * 1024)
	}
	if req.MaxSizeMB > 0 {
		maxSize = int64(req.MaxSizeMB * 1024 * 1024)
	}
	if minSize > 0 && maxSize > 0 && minSize > maxSize {
		writeError(w, http.StatusBadRequest, fmt.Errorf("最小文件大小不能大于最大文件大小"))
		return
	}
	entries, err := guard.ScanForOwner(requestUser(r), r.Context(), req.Paths, req.Recursive, req.Extensions, minSize, maxSize, req.ExcludeKeywords)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": entries, "count": len(entries)})
}

type probeRequest struct {
	Path string `json:"path"`
}

func handleProbe(w http.ResponseWriter, r *http.Request, cfg Config, guard *PathGuard) {
	var req probeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	source, err := guard.ValidateSourceForOwner(requestUser(r), req.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := Probe(r.Context(), cfg.FFprobe, source)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	_, sidecarData, _ := findSidecarSubtitle(source)
	result.HasSidecarSubtitle = len(sidecarData) > 0
	writeJSON(w, http.StatusOK, result)
}

func handleCreateTasks(w http.ResponseWriter, r *http.Request, mgr *Manager) {
	var req CreateTasksRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	tasks, err := mgr.AddTasks(requestUser(r), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"tasks": tasks})
}

func writeSSE(w http.ResponseWriter, event string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	return err
}

// handleResultFile serves only paths recorded as outputs of the caller's
// tasks. The path guard is applied as a second layer so a tampered history
// file cannot expose files outside authorized directories.
func handleResultFile(w http.ResponseWriter, r *http.Request, mgr *Manager, guard *PathGuard) {
	requested := strings.TrimSpace(r.URL.Query().Get("path"))
	if requested == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("缺少文件路径"))
		return
	}
	if !mgr.isResultPath(requestUser(r), requested) {
		writeError(w, http.StatusForbidden, fmt.Errorf("只能下载自己任务的已生成结果"))
		return
	}
	resolved, err := guard.ResolveForOwner(requestUser(r), requested)
	if err != nil {
		writeError(w, http.StatusForbidden, err)
		return
	}
	if !fileExists(resolved) {
		writeError(w, http.StatusNotFound, fmt.Errorf("结果文件不存在或已被移除"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(filepath.Base(resolved)))
	http.ServeFile(w, r, resolved)
}

func handleTaskEvents(w http.ResponseWriter, r *http.Request, mgr *Manager) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("当前连接不支持 SSE"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	owner := requestUser(r)
	updates := mgr.hub.Subscribe()
	defer mgr.hub.Unsubscribe(updates)

	if err := writeSSE(w, "snapshot", map[string]any{"tasks": mgr.List(owner)}); err != nil {
		return
	}
	flusher.Flush()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case task, ok := <-updates:
			if !ok {
				return
			}
			if task.Owner == owner {
				if err := writeSSE(w, "task", task); err != nil {
					return
				}
				flusher.Flush()
			}
		case <-ticker.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

type userFilesRequest struct {
	Paths []string `json:"paths"`
}

func normalizeGrantPaths(paths []string, max int) ([]string, error) {
	result := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		path := strings.TrimSpace(raw)
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		result = append(result, path)
		if len(result) > max {
			return nil, fmt.Errorf("一次最多处理 %d 个路径", max)
		}
	}
	return result, nil
}

// handleGrantUserFiles accepts paths returned by pickUserFile, verifies that
// the current NAS user can read them, then grants them only to that owner.
func handleGrantUserFiles(w http.ResponseWriter, r *http.Request, cfg Config, guard *PathGuard) {
	uid, err := requestUID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var req userFilesRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	paths, err := normalizeGrantPaths(req.Paths, 1000)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(paths) == 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("请选择至少一个文件或目录"))
		return
	}
	if cfg.Trim == nil {
		writeError(w, http.StatusServiceUnavailable, fmt.Errorf("当前环境不支持用户文件授权校验"))
		return
	}
	readable, err := cfg.Trim.CheckUserACL(r.Context(), uid, paths)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	accepted := make([]string, 0, len(paths))
	for _, path := range paths {
		if readable[path] {
			accepted = append(accepted, path)
		}
	}
	if len(accepted) == 0 {
		writeError(w, http.StatusForbidden, fmt.Errorf("所选路径当前用户不可读，或尚未授权给本应用"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": guard.GrantPaths(requestUser(r), accepted)})
}

// handleRefreshUserFiles re-syncs directory grants after a page reload or a
// service restart. File grants are not listed by fnOS and are not refreshed.
func handleRefreshUserFiles(w http.ResponseWriter, r *http.Request, cfg Config, guard *PathGuard) {
	uid, err := requestUID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if cfg.Trim == nil {
		writeError(w, http.StatusServiceUnavailable, fmt.Errorf("当前环境不支持用户授权查询"))
		return
	}
	folders, err := cfg.Trim.GetUserAccessibleFolders(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	paths, err := normalizeGrantPaths(folders, 1000)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	readable, err := cfg.Trim.CheckUserACL(r.Context(), uid, paths)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	accepted := make([]string, 0, len(paths))
	for _, path := range paths {
		if readable[path] {
			accepted = append(accepted, path)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": guard.GrantPaths(requestUser(r), accepted)})
}

func handleUserFiles(w http.ResponseWriter, r *http.Request, guard *PathGuard) {
	writeJSON(w, http.StatusOK, map[string]any{"paths": guard.GrantedPaths(requestUser(r))})
}

// staticHandler serves the Vite build with an SPA fallback for gateway routes.
func staticHandler(uiDir string) http.Handler {
	fileServer := http.FileServer(http.Dir(uiDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if uiDir == "" {
			http.NotFound(w, r)
			return
		}
		clean := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		target := filepath.Join(uiDir, clean)
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}
		if strings.Contains(filepath.Base(r.URL.Path), ".") {
			http.NotFound(w, r)
			return
		}
		index, err := os.ReadFile(filepath.Join(uiDir, "index.html"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}
