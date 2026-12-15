package trackout

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Config holds runtime paths and limits resolved by the entrypoint.
type Config struct {
	Roots           []string
	DefaultOutput   string
	DefaultFormat   string
	FFmpeg          string
	FFprobe         string
	Concurrency     int
	ConcurrencyFile string
	GatewayPrefix   string
	UIDir           string
	LogPath         string
	TempLogFile     string
	HistoryFile     string
	PresetFile      string
	LocalSocket     string
	LocalAPIToken   string
	Trim            *TrimClient
}

// Task is one conversion job. Owner comes from the trusted gateway header and
// is never read from the request body.
type Task struct {
	ID          string  `json:"id"`
	Source      string  `json:"source"`
	OutputDir   string  `json:"outputDir"`
	Output      string  `json:"output,omitempty"`
	Format      string  `json:"format"`
	BitrateKbps int     `json:"bitrateKbps"`
	SampleRate  int     `json:"sampleRate,omitempty"`
	Channels    int     `json:"channels,omitempty"`
	AudioTrack  int     `json:"audioTrack"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist,omitempty"`
	Lyrics      string  `json:"lyrics,omitempty"`
	Status      string  `json:"status"`
	Progress    float64 `json:"progress"`
	Error       string  `json:"error,omitempty"`
	CreatedAt   string  `json:"createdAt"`
	StartedAt   string  `json:"startedAt,omitempty"`
	FinishedAt  string  `json:"finishedAt,omitempty"`

	Owner          string `json:"-"`
	GenerateLyrics bool   `json:"-"`
	SubtitleTrack  int    `json:"-"`
	cancel         context.CancelFunc
	plannedOutput  string
}

func (t *Task) snapshot() Task {
	copy := *t
	return copy
}

// CreateTasksRequest is the JSON body of POST /api/tasks.
type CreateTasksRequest struct {
	OutputDir      string  `json:"outputDir"`
	Format         string  `json:"format"`
	BitrateKbps    int     `json:"bitrateKbps"`
	SampleRate     int     `json:"sampleRate"`
	Channels       int     `json:"channels"`
	NameFilter     string  `json:"nameFilter"`
	BuiltInCleanup *string `json:"builtInCleanup"`
	// AdvancedNameFilter is kept for API compatibility; the UI now sends its
	// custom rules inside builtInCleanup, applied before the prefilled terms.
	AdvancedNameFilter string     `json:"advancedNameFilter"`
	Artist             string     `json:"artist"`
	GenerateLyrics     bool       `json:"generateLyrics"`
	Items              []TaskItem `json:"items"`
}

// TaskItem selects one source file and, optionally, one audio track.
type TaskItem struct {
	Source        string `json:"source"`
	AudioTrack    int    `json:"audioTrack"`
	SubtitleTrack int    `json:"subtitleTrack"`
}

type Manager struct {
	mu          sync.Mutex
	tasks       map[string]*Task
	order       []string
	reserved    map[string]bool
	queue       chan *Task
	guard       *PathGuard
	cfg         Config
	hub         *Hub
	logger      *log.Logger
	concurrency int
	workerStops []chan struct{}
	presets     *PresetStore
}

var taskSeq atomic.Uint64

func newTaskID() string {
	return fmt.Sprintf("%d-%d", time.Now().UnixNano(), taskSeq.Add(1))
}

func nowString() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// minConcurrency and maxConcurrency bound the runtime selectable worker count.
const (
	minConcurrency = 1
	maxConcurrency = 8
)

// clampConcurrency keeps a requested value inside the supported 1-8 range.
func clampConcurrency(value int) int {
	if value < minConcurrency {
		return minConcurrency
	}
	if value > maxConcurrency {
		return maxConcurrency
	}
	return value
}

// persistConcurrency writes the effective value atomically so a restart can
// restore the user's choice without a partially written file.
func persistConcurrency(path string, value int) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(value)+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadConcurrency reads a persisted value; invalid or missing content returns 0
// so callers fall back to the startup default.
func LoadConcurrency(path string) int {
	if path == "" {
		return 0
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	value, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || value < minConcurrency || value > maxConcurrency {
		return 0
	}
	return value
}

// NewManager starts a pool of conversion workers that can be resized at runtime.
func NewManager(cfg Config, guard *PathGuard, hub *Hub, logger *log.Logger) *Manager {
	cfg.Concurrency = clampConcurrency(cfg.Concurrency)
	m := &Manager{
		tasks:       make(map[string]*Task),
		reserved:    make(map[string]bool),
		queue:       make(chan *Task, 4096),
		guard:       guard,
		cfg:         cfg,
		hub:         hub,
		logger:      logger,
		concurrency: cfg.Concurrency,
		presets:     NewPresetStore(cfg.PresetFile),
	}
	for _, entry := range loadHistory(cfg.HistoryFile) {
		task := entry.task()
		m.tasks[task.ID] = task
		m.order = append(m.order, task.ID)
	}
	for i := 0; i < cfg.Concurrency; i++ {
		m.startWorker()
	}
	return m
}

// startWorker launches one worker and records its stop channel for downscaling.
// Runtime callers must hold m.mu; construction runs before any worker exists.
func (m *Manager) startWorker() {
	stop := make(chan struct{})
	m.workerStops = append(m.workerStops, stop)
	go m.worker(stop)
}

// Concurrency returns the effective worker count.
func (m *Manager) Concurrency() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.concurrency
}

// AllPresets returns built-in presets followed by the owner's custom presets.
func (m *Manager) AllPresets(owner string) []Preset {
	return append(BuiltInPresets(), m.presets.List(owner)...)
}

func (m *Manager) SavePreset(owner string, preset Preset) ([]Preset, error) {
	custom, err := m.presets.Save(owner, preset)
	if err != nil {
		return nil, err
	}
	return append(BuiltInPresets(), custom...), nil
}

func (m *Manager) DeletePreset(owner, name string) ([]Preset, error) {
	custom, err := m.presets.Delete(owner, name)
	if err != nil {
		return nil, err
	}
	return append(BuiltInPresets(), custom...), nil
}

// SetConcurrency resizes the worker pool, persists the value and logs the change.
// Running conversions are left to finish; only idle workers are retired.
func (m *Manager) SetConcurrency(value int) (int, error) {
	target := clampConcurrency(value)
	if value < minConcurrency || value > maxConcurrency {
		return 0, fmt.Errorf("并发数需在 %d-%d 之间", minConcurrency, maxConcurrency)
	}

	m.mu.Lock()
	if target > m.concurrency {
		for i := m.concurrency; i < target; i++ {
			m.startWorker()
		}
	} else if target < m.concurrency {
		retire := m.workerStops[target:]
		m.workerStops = m.workerStops[:target]
		for _, stop := range retire {
			close(stop)
		}
	}
	m.concurrency = target
	m.cfg.Concurrency = target
	m.mu.Unlock()

	if m.cfg.ConcurrencyFile != "" {
		if err := persistConcurrency(m.cfg.ConcurrencyFile, target); err != nil {
			m.logf("持久化并发数失败: %v", err)
			m.writeTempLog("持久化并发数失败: %v", err)
		}
	}
	m.logf("concurrency set to %d", target)
	m.writeTempLog("并发数已调整为 %d", target)
	return target, nil
}

func (m *Manager) logf(format string, args ...any) {
	if m.logger != nil {
		m.logger.Printf(format, args...)
	}
}

func (m *Manager) writeTempLog(format string, args ...any) {
	if m.cfg.TempLogFile == "" {
		return
	}
	file, err := os.OpenFile(m.cfg.TempLogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = fmt.Fprintf(file, "%s - %s\n", nowString(), fmt.Sprintf(format, args...))
}

// AddTasks validates and enqueues a batch of conversions.
func (m *Manager) AddTasks(owner string, req CreateTasksRequest) ([]Task, error) {
	format, err := NormalizeFormat(req.Format)
	if err != nil {
		return nil, err
	}
	if len(req.Items) == 0 {
		return nil, fmt.Errorf("请至少选择一个视频文件")
	}
	if len(req.Items) > 500 {
		return nil, fmt.Errorf("单次最多入队 500 个任务")
	}
	outputInput := strings.TrimSpace(req.OutputDir)
	if outputInput == "" {
		outputInput = m.cfg.DefaultOutput
	}
	if outputInput == "" {
		return nil, fmt.Errorf("未设置默认输出目录，请选择输出目录")
	}
	outputDir, err := m.guard.ValidateOutputDirForOwner(owner, outputInput)
	if err != nil {
		return nil, err
	}
	bitrate := NormalizeBitrate(req.BitrateKbps)
	sampleRate, err := NormalizeSampleRate(req.SampleRate)
	if err != nil {
		return nil, err
	}
	channels, err := NormalizeChannels(req.Channels)
	if err != nil {
		return nil, err
	}
	artist := strings.TrimSpace(req.Artist)
	userFilters, defaultFilters, err := CompileSimpleNameFilterParts(req.NameFilter)
	if err != nil {
		return nil, err
	}
	advancedFilters, err := CompileNameFilter(req.AdvancedNameFilter)
	if err != nil {
		return nil, err
	}
	builtInFilters := defaultBuiltInFilters
	if req.BuiltInCleanup != nil {
		builtInFilters, err = CompileBuiltInCleanup(*req.BuiltInCleanup)
		if err != nil {
			return nil, err
		}
	}

	m.mu.Lock()
	created := make([]*Task, 0, len(req.Items))
	for _, item := range req.Items {
		source, err := m.guard.ValidateSourceForOwner(owner, item.Source)
		if err != nil {
			m.rollbackLocked(created)
			m.mu.Unlock()
			return nil, err
		}
		if item.AudioTrack < 0 {
			m.rollbackLocked(created)
			m.mu.Unlock()
			return nil, fmt.Errorf("音轨序号不能为负数: %s", item.Source)
		}
		if item.SubtitleTrack < -1 {
			m.rollbackLocked(created)
			m.mu.Unlock()
			return nil, fmt.Errorf("字幕序号无效: %s", item.Source)
		}
		title := DeriveOutputTitle(source, userFilters, builtInFilters, defaultFilters, advancedFilters)
		if title == "" {
			title = "audio"
		}
		filename := SafeOutputName(title, supportedFormats[format].Ext)
		planned, err := m.uniqueOutputLocked(outputDir, filename)
		if err != nil {
			m.rollbackLocked(created)
			m.mu.Unlock()
			return nil, err
		}
		task := &Task{
			ID:             newTaskID(),
			Source:         source,
			OutputDir:      outputDir,
			Format:         format,
			BitrateKbps:    bitrate,
			SampleRate:     sampleRate,
			Channels:       channels,
			AudioTrack:     item.AudioTrack,
			Title:          title,
			Artist:         artist,
			GenerateLyrics: req.GenerateLyrics,
			SubtitleTrack:  item.SubtitleTrack,
			Status:         "queued",
			CreatedAt:      nowString(),
			Owner:          owner,
			plannedOutput:  planned,
		}
		m.tasks[task.ID] = task
		m.order = append(m.order, task.ID)
		m.reserved[planned] = true
		created = append(created, task)
	}
	snapshots := make([]Task, 0, len(created))
	for _, task := range created {
		snapshots = append(snapshots, task.snapshot())
	}
	m.mu.Unlock()

	for i, task := range created {
		m.queue <- task
		m.publish(snapshots[i])
		m.logf("task %s queued: %s -> %s", task.ID, task.Source, task.plannedOutput)
	}
	return snapshots, nil
}

func (m *Manager) rollbackLocked(created []*Task) {
	for _, task := range created {
		delete(m.tasks, task.ID)
		delete(m.reserved, task.plannedOutput)
	}
	if len(created) > 0 {
		m.order = m.order[:len(m.order)-len(created)]
	}
}

func (m *Manager) uniqueOutputLocked(dir, filename string) (string, error) {
	ext := filepath.Ext(filename)
	base := strings.TrimSuffix(filename, ext)
	candidate := filepath.Join(dir, filename)
	for i := 1; i <= 9999; i++ {
		_, err := os.Stat(candidate)
		if os.IsNotExist(err) && !m.reserved[candidate] {
			return candidate, nil
		}
		if err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("无法检查输出文件 %s: %w", candidate, err)
		}
		candidate = filepath.Join(dir, fmt.Sprintf("%s_%d%s", base, i, ext))
	}
	return "", fmt.Errorf("同名输出过多，无法为 %s 分配文件名", filename)
}

// List returns the caller's tasks, newest first.
func (m *Manager) List(owner string) []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]Task, 0, len(m.order))
	for i := len(m.order) - 1; i >= 0; i-- {
		task := m.tasks[m.order[i]]
		if task != nil && (owner == "" || task.Owner == owner) {
			result = append(result, task.snapshot())
		}
	}
	return result
}

// Cancel stops a queued or running task belonging to the caller.
func (m *Manager) Cancel(id, owner string) (Task, error) {
	m.mu.Lock()
	task := m.tasks[id]
	if task == nil || (owner != "" && task.Owner != owner) {
		m.mu.Unlock()
		return Task{}, fmt.Errorf("任务不存在: %s", id)
	}
	if task.Status != "queued" && task.Status != "running" {
		snap := task.snapshot()
		m.mu.Unlock()
		return snap, nil
	}
	task.Status = "canceled"
	task.Error = "已取消"
	task.FinishedAt = nowString()
	if task.cancel != nil {
		task.cancel()
	}
	snap := task.snapshot()
	m.mu.Unlock()
	m.publish(snap)
	m.persistHistory()
	m.logf("task %s canceled", id)
	return snap, nil
}

// CancelAll stops every active task belonging to the caller.
func (m *Manager) CancelAll(owner string) []Task {
	m.mu.Lock()
	canceled := make([]Task, 0)
	for _, id := range m.order {
		task := m.tasks[id]
		if task == nil || (owner != "" && task.Owner != owner) {
			continue
		}
		if task.Status != "queued" && task.Status != "running" {
			continue
		}
		task.Status = "canceled"
		task.Error = "已取消"
		task.FinishedAt = nowString()
		if task.cancel != nil {
			task.cancel()
		}
		canceled = append(canceled, task.snapshot())
	}
	m.mu.Unlock()
	for _, task := range canceled {
		m.publish(task)
		m.logf("task %s canceled", task.ID)
	}
	if len(canceled) > 0 {
		m.persistHistory()
	}
	return canceled
}

// ClearHistory removes terminal tasks belonging to one owner. Active tasks are
// untouched, and output names reserved by removed tasks become available again.
func (m *Manager) ClearHistory(owner string) int {
	m.mu.Lock()
	removed := make(map[string]bool)
	for _, id := range m.order {
		task := m.tasks[id]
		if task == nil || (owner != "" && task.Owner != owner) || !isTerminalStatus(task.Status) {
			continue
		}
		delete(m.reserved, task.plannedOutput)
		delete(m.tasks, id)
		removed[id] = true
	}
	remaining := make([]string, 0, len(m.order)-len(removed))
	for _, id := range m.order {
		if !removed[id] {
			remaining = append(remaining, id)
		}
	}
	m.order = remaining
	cleared := len(removed)
	m.mu.Unlock()

	if cleared > 0 {
		m.persistHistory()
	}
	return cleared
}

// Shutdown cancels all active tasks when the process receives SIGTERM.
func (m *Manager) Shutdown() {
	m.CancelAll("")
}

func (m *Manager) publish(task Task) {
	if m.hub != nil {
		m.hub.Publish(task)
	}
}

func (m *Manager) setProgress(task *Task, percent float64) {
	m.mu.Lock()
	if task.Status != "running" || percent < task.Progress {
		m.mu.Unlock()
		return
	}
	task.Progress = percent
	snap := task.snapshot()
	m.mu.Unlock()
	m.publish(snap)
}

func (m *Manager) worker(stop <-chan struct{}) {
	for {
		// Check stop first so a retired worker finishes its current task and
		// then exits instead of picking another one from the queue. This makes
		// a concurrency downscale take effect as soon as in-flight work ends.
		select {
		case <-stop:
			return
		default:
		}
		select {
		case <-stop:
			return
		case task, ok := <-m.queue:
			if !ok {
				return
			}
			m.execute(task)
		}
	}
}

func (m *Manager) execute(task *Task) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	m.mu.Lock()
	if task.Status == "canceled" {
		m.mu.Unlock()
		return
	}
	task.Status = "running"
	task.StartedAt = nowString()
	task.cancel = cancel
	snap := task.snapshot()
	m.mu.Unlock()
	m.publish(snap)
	m.logf("task %s started: %s", task.ID, task.Source)

	output, convErr := runConversion(ctx, m.cfg, task, func(percent float64) {
		m.setProgress(task, percent)
	})

	// 歌词是附加产物：任何失败只记录日志，不影响音频转换结果。
	var lyricsPath string
	if convErr == nil && ctx.Err() == nil && task.GenerateLyrics {
		var lyricsErr error
		lyricsPath, lyricsErr = generateLyrics(ctx, m.cfg, task)
		if lyricsErr != nil {
			m.logf("task %s lyrics skipped: %v", task.ID, lyricsErr)
			m.writeTempLog("任务 %s 歌词生成跳过: %v", task.ID, lyricsErr)
		}
	}

	m.mu.Lock()
	task.cancel = nil
	switch {
	case convErr != nil && ctx.Err() != nil:
		task.Status = "canceled"
		task.Error = "已取消"
	case convErr != nil:
		task.Status = "failed"
		task.Error = convErr.Error()
	case task.Status == "canceled":
		task.Output = output
	default:
		task.Status = "done"
		task.Output = output
		task.Lyrics = lyricsPath
		task.Progress = 1
	}
	task.FinishedAt = nowString()
	snap = task.snapshot()
	m.mu.Unlock()
	m.publish(snap)
	if snap.Status == "failed" {
		m.logf("task %s failed: %s", snap.ID, snap.Error)
		m.writeTempLog("任务 %s 失败: %s", snap.ID, snap.Error)
	} else {
		m.logf("task %s %s: %s", snap.ID, snap.Status, snap.Output)
	}
	m.persistHistory()
}
