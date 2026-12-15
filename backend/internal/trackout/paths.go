package trackout

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var videoExtensions = map[string]bool{
	".mp4": true, ".m4v": true, ".mkv": true, ".mov": true, ".avi": true,
	".ts": true, ".m2ts": true, ".webm": true, ".flv": true, ".wmv": true,
	".mpg": true, ".mpeg": true, ".3gp": true,
}

const maxScanResults = 10000

// PathEntry is a directory, a video file, or a scan result exposed to the UI.
type PathEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size,omitempty"`
	ModTime string `json:"modTime,omitempty"`
	Title   string `json:"title,omitempty"`
}

type rootEntry struct {
	display  string
	resolved string
}

type grantEntry struct {
	display  string
	resolved string
	isDir    bool
}

// PathGuard keeps every filesystem operation inside fnOS-authorized directories.
// Global roots come from the application package; grants are added per NAS user
// after the backend verifies picker results with trim.file.checkUserACL.
type PathGuard struct {
	mu     sync.RWMutex
	roots  []rootEntry
	grants map[string][]grantEntry
}

// NewPathGuard builds a whitelist from absolute directories (TRIM_DATA_ACCESSIBLE_PATHS
// and/or TRIM_DATA_SHARE_PATHS). Missing directories are skipped; symlinks are resolved
// once so a symlink inside a root cannot escape to an unauthorized location.
func NewPathGuard(dirs []string) *PathGuard {
	g := &PathGuard{grants: make(map[string][]grantEntry)}
	seen := make(map[string]bool)
	for _, raw := range dirs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		abs, err := filepath.Abs(raw)
		if err != nil {
			continue
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			continue
		}
		abs = filepath.Clean(abs)
		resolved = filepath.Clean(resolved)
		if seen[resolved] {
			continue
		}
		seen[resolved] = true
		g.roots = append(g.roots, rootEntry{display: abs, resolved: resolved})
	}
	return g
}

// Roots returns the directories the UI may browse.
func (g *PathGuard) Roots() []string {
	roots := make([]string, 0, len(g.roots))
	for _, r := range g.roots {
		roots = append(roots, r.display)
	}
	return roots
}

// HasRoots reports whether any authorized directory was configured.
func (g *PathGuard) HasRoots() bool {
	return len(g.roots) > 0
}

func hasParentTraversal(input string) bool {
	input = strings.ReplaceAll(input, "\\", "/")
	for _, part := range strings.Split(input, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func isWithin(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// canonicalizePath resolves a user-supplied path to a clean absolute path and
// its symlink-resolved form. It deliberately does not apply any whitelist.
func canonicalizePath(input string) (string, string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", "", fmt.Errorf("路径不能为空")
	}
	if hasParentTraversal(input) {
		return "", "", fmt.Errorf("路径不允许包含 ../")
	}

	abs, err := filepath.Abs(input)
	if err != nil {
		return "", "", fmt.Errorf("无法解析路径: %w", err)
	}
	abs = filepath.Clean(abs)

	resolved := abs
	if _, err := os.Lstat(abs); err == nil {
		resolved, err = filepath.EvalSymlinks(abs)
		if err != nil {
			return "", "", fmt.Errorf("无法访问路径 %s: %w", abs, err)
		}
	} else if os.IsNotExist(err) {
		parent, perr := filepath.EvalSymlinks(filepath.Dir(abs))
		if perr != nil {
			return "", "", fmt.Errorf("目标目录不存在或不可访问: %s", filepath.Dir(abs))
		}
		resolved = filepath.Join(parent, filepath.Base(abs))
	} else {
		return "", "", fmt.Errorf("无法访问路径 %s: %w", abs, err)
	}
	return abs, filepath.Clean(resolved), nil
}

// Resolve converts a path to a canonical absolute path and rejects anything
// outside the application-level authorized roots.
func (g *PathGuard) Resolve(input string) (string, error) {
	_, resolved, err := canonicalizePath(input)
	if err != nil {
		return "", err
	}
	for _, root := range g.roots {
		if isWithin(root.resolved, resolved) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("路径不在已授权目录内: %s", input)
}

// ResolveForOwner accepts application roots plus paths granted to this NAS
// user through the native picker and verified by checkUserACL.
func (g *PathGuard) ResolveForOwner(owner, input string) (string, error) {
	_, resolved, err := canonicalizePath(input)
	if err != nil {
		return "", err
	}
	for _, root := range g.roots {
		if isWithin(root.resolved, resolved) {
			return resolved, nil
		}
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, grant := range g.grants[owner] {
		if isWithin(grant.resolved, resolved) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("路径不在已授权目录内: %s", input)
}

// RootsForOwner returns browsable directories for the current user: package
// roots plus directories granted through the picker. File grants do not become
// browse roots because only they themselves are authorized.
func (g *PathGuard) RootsForOwner(owner string) []string {
	seen := make(map[string]bool)
	roots := make([]string, 0, len(g.roots))
	add := func(path string) {
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		roots = append(roots, path)
	}
	for _, root := range g.roots {
		add(root.display)
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, grant := range g.grants[owner] {
		if grant.isDir {
			add(grant.display)
		}
	}
	return roots
}

// GrantPaths records picker-returned paths for one owner. Callers must verify
// the paths with checkUserACL before invoking this method.
func (g *PathGuard) GrantPaths(owner string, paths []string) []string {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	granted := make([]string, 0, len(paths))
	seen := make(map[string]bool)
	for _, grant := range g.grants[owner] {
		seen[grant.resolved] = true
	}
	for _, raw := range paths {
		display, resolved, err := canonicalizePath(raw)
		if err != nil || seen[resolved] {
			continue
		}
		info, err := os.Stat(resolved)
		entry := grantEntry{display: display, resolved: resolved, isDir: err == nil && info.IsDir()}
		g.grants[owner] = append(g.grants[owner], entry)
		seen[resolved] = true
		granted = append(granted, display)
	}
	return granted
}

// GrantedPaths returns all picker-granted paths for one owner.
func (g *PathGuard) GrantedPaths(owner string) []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	paths := make([]string, 0)
	for _, grant := range g.grants[owner] {
		paths = append(paths, grant.display)
	}
	return paths
}

// ValidateSource resolves a readable video file using application roots only.
func (g *PathGuard) ValidateSource(input string) (string, error) {
	return g.ValidateSourceForOwner("", input)
}

// ValidateSourceForOwner resolves a readable video file for one NAS user.
func (g *PathGuard) ValidateSourceForOwner(owner, input string) (string, error) {
	path, err := g.ResolveForOwner(owner, input)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("无法读取文件 %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("不是普通文件: %s", path)
	}
	if !isVideoFile(path) {
		return "", fmt.Errorf("不是支持的视频文件: %s", filepath.Base(path))
	}
	return path, nil
}

// ValidateOutputDir resolves an existing, writable output directory using
// application roots only.
func (g *PathGuard) ValidateOutputDir(input string) (string, error) {
	return g.ValidateOutputDirForOwner("", input)
}

// ValidateOutputDirForOwner resolves an existing, writable output directory,
// accepting both application roots and directories granted to this NAS user
// through the native picker (same whitelist as source paths).
func (g *PathGuard) ValidateOutputDirForOwner(owner, input string) (string, error) {
	path, err := g.ResolveForOwner(owner, input)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("输出目录不存在或不可访问: %s", path)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("输出路径不是目录: %s", path)
	}
	probe, err := os.CreateTemp(path, ".trackout-write-*")
	if err != nil {
		return "", fmt.Errorf("输出目录不可写: %s", path)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return path, nil
}

func isVideoFile(path string) bool {
	return videoExtensions[strings.ToLower(filepath.Ext(path))]
}

// ListDir lists authorized subdirectories and video files in one directory.
func (g *PathGuard) ListDir(input string) ([]PathEntry, error) {
	return g.ListDirForOwner("", input)
}

// ListDirForOwner lists one directory using application roots plus this user's grants.
func (g *PathGuard) ListDirForOwner(owner, input string) ([]PathEntry, error) {
	path, err := g.ResolveForOwner(owner, input)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("目录不存在或不可访问: %s", input)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, fmt.Errorf("无法读取目录: %w", err)
	}
	out := make([]PathEntry, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(path, name)
		detailed, err := entry.Info()
		if err != nil {
			continue
		}
		item := PathEntry{
			Name:    name,
			Path:    full,
			IsDir:   entry.IsDir(),
			Size:    detailed.Size(),
			ModTime: detailed.ModTime().UTC().Format(time.RFC3339),
		}
		if entry.IsDir() || isVideoFile(name) {
			if !entry.IsDir() {
				item.Title = CleanTitle(name)
			}
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// Scan recursively collects video files under the given authorized directories.
func (g *PathGuard) Scan(ctx context.Context, inputs []string, recursive bool, extensions []string, minSize, maxSize int64, excludeKeywords []string) ([]PathEntry, error) {
	return g.ScanForOwner("", ctx, inputs, recursive, extensions, minSize, maxSize, excludeKeywords)
}

// ScanForOwner scans application roots plus this user's granted directories.
func (g *PathGuard) ScanForOwner(owner string, ctx context.Context, inputs []string, recursive bool, extensions []string, minSize, maxSize int64, excludeKeywords []string) ([]PathEntry, error) {
	excludes := make([]string, 0, len(excludeKeywords))
	for _, keyword := range excludeKeywords {
		keyword = strings.ToLower(strings.TrimSpace(keyword))
		if keyword != "" {
			excludes = append(excludes, keyword)
		}
	}

	allowed := make(map[string]bool)
	for _, ext := range extensions {
		ext = strings.ToLower(strings.TrimSpace(ext))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		allowed[ext] = true
	}
	if len(allowed) == 0 {
		for ext := range videoExtensions {
			allowed[ext] = true
		}
	}

	result := make([]PathEntry, 0)
	seen := make(map[string]bool)
	for _, input := range inputs {
		root, err := g.ResolveForOwner(owner, input)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("扫描目录不存在: %s", input)
		}
		walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable subdirectories are skipped, not fatal
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				if path != root && !recursive {
					return filepath.SkipDir
				}
				if path != root && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			lowerName := strings.ToLower(d.Name())
			if strings.HasPrefix(lowerName, ".") || strings.HasSuffix(lowerName, ".tmp") || strings.HasSuffix(lowerName, ".part") {
				return nil
			}
			excluded := false
			for _, keyword := range excludes {
				if strings.Contains(lowerName, keyword) {
					excluded = true
					break
				}
			}
			if excluded || !allowed[strings.ToLower(filepath.Ext(path))] || seen[path] {
				return nil
			}
			detailed, err := d.Info()
			if err != nil {
				return nil
			}
			if (minSize > 0 && detailed.Size() < minSize) || (maxSize > 0 && detailed.Size() > maxSize) {
				return nil
			}
			seen[path] = true
			result = append(result, PathEntry{
				Name:    d.Name(),
				Path:    path,
				Size:    detailed.Size(),
				ModTime: detailed.ModTime().UTC().Format(time.RFC3339),
				Title:   CleanTitle(d.Name()),
			})
			if len(result) >= maxScanResults {
				return fmt.Errorf("扫描结果超过 %d 个，请缩小目录范围", maxScanResults)
			}
			return nil
		})
		if walkErr != nil {
			return nil, walkErr
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, nil
}
