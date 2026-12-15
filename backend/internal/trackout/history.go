package trackout

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
)

// historyLimit bounds the number of finished tasks kept on disk and in memory.
const historyLimit = 200

// historyEntry is the on-disk representation of a terminal task. Owner is
// stored here even though the public Task JSON intentionally hides it.
type historyEntry struct {
	ID          string  `json:"id"`
	Source      string  `json:"source"`
	OutputDir   string  `json:"outputDir"`
	Output      string  `json:"output,omitempty"`
	Lyrics      string  `json:"lyrics,omitempty"`
	Format      string  `json:"format"`
	BitrateKbps int     `json:"bitrateKbps"`
	SampleRate  int     `json:"sampleRate,omitempty"`
	Channels    int     `json:"channels,omitempty"`
	AudioTrack  int     `json:"audioTrack"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist,omitempty"`
	Status      string  `json:"status"`
	Progress    float64 `json:"progress"`
	Error       string  `json:"error,omitempty"`
	CreatedAt   string  `json:"createdAt"`
	StartedAt   string  `json:"startedAt,omitempty"`
	FinishedAt  string  `json:"finishedAt,omitempty"`
	Owner       string  `json:"owner"`
}

func isTerminalStatus(status string) bool {
	return status == "done" || status == "failed" || status == "canceled"
}

func historyEntryFrom(task *Task) historyEntry {
	return historyEntry{
		ID:          task.ID,
		Source:      task.Source,
		OutputDir:   task.OutputDir,
		Output:      task.Output,
		Lyrics:      task.Lyrics,
		Format:      task.Format,
		BitrateKbps: task.BitrateKbps,
		SampleRate:  task.SampleRate,
		Channels:    task.Channels,
		AudioTrack:  task.AudioTrack,
		Title:       task.Title,
		Artist:      task.Artist,
		Status:      task.Status,
		Progress:    task.Progress,
		Error:       task.Error,
		CreatedAt:   task.CreatedAt,
		StartedAt:   task.StartedAt,
		FinishedAt:  task.FinishedAt,
		Owner:       task.Owner,
	}
}

func (entry historyEntry) task() *Task {
	return &Task{
		ID:          entry.ID,
		Source:      entry.Source,
		OutputDir:   entry.OutputDir,
		Output:      entry.Output,
		Lyrics:      entry.Lyrics,
		Format:      entry.Format,
		BitrateKbps: entry.BitrateKbps,
		SampleRate:  entry.SampleRate,
		Channels:    entry.Channels,
		AudioTrack:  entry.AudioTrack,
		Title:       entry.Title,
		Artist:      entry.Artist,
		Status:      entry.Status,
		Progress:    entry.Progress,
		Error:       entry.Error,
		CreatedAt:   entry.CreatedAt,
		StartedAt:   entry.StartedAt,
		FinishedAt:  entry.FinishedAt,
		Owner:       entry.Owner,
	}
}

// loadHistory reads previously finished tasks. Corrupt or incomplete files are
// ignored so a broken history file cannot prevent the service from starting.
func loadHistory(path string) []historyEntry {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil
	}
	var entries []historyEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil
	}
	valid := make([]historyEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.ID == "" || !isTerminalStatus(entry.Status) {
			continue
		}
		valid = append(valid, entry)
	}
	sort.SliceStable(valid, func(i, j int) bool { return valid[i].CreatedAt < valid[j].CreatedAt })
	if len(valid) > historyLimit {
		valid = valid[len(valid)-historyLimit:]
	}
	return valid
}

// persistHistory atomically writes the newest terminal tasks and prunes older
// entries from memory. Callers must not hold m.mu.
func (m *Manager) persistHistory() {
	if m.cfg.HistoryFile == "" {
		return
	}

	m.mu.Lock()
	entries := make([]historyEntry, 0, len(m.order))
	prune := make([]string, 0)
	for _, id := range m.order {
		task := m.tasks[id]
		if task == nil || !isTerminalStatus(task.Status) {
			continue
		}
		entries = append(entries, historyEntryFrom(task))
	}
	if len(entries) > historyLimit {
		for _, entry := range entries[:len(entries)-historyLimit] {
			prune = append(prune, entry.ID)
		}
		entries = entries[len(entries)-historyLimit:]
	}
	for _, id := range prune {
		if task := m.tasks[id]; task != nil {
			delete(m.reserved, task.plannedOutput)
		}
		delete(m.tasks, id)
	}
	remaining := make([]string, 0, len(m.order)-len(prune))
	pruned := make(map[string]bool, len(prune))
	for _, id := range prune {
		pruned[id] = true
	}
	for _, id := range m.order {
		if !pruned[id] {
			remaining = append(remaining, id)
		}
	}
	m.order = remaining
	m.mu.Unlock()

	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		m.logf("序列化任务历史失败: %v", err)
		return
	}
	dir := filepath.Dir(m.cfg.HistoryFile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.logf("创建任务历史目录失败: %v", err)
		return
	}
	tmp := m.cfg.HistoryFile + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		m.logf("写入任务历史失败: %v", err)
		return
	}
	if err := os.Rename(tmp, m.cfg.HistoryFile); err != nil {
		_ = os.Remove(tmp)
		m.logf("保存任务历史失败: %v", err)
	}
}

// isResultPath reports whether path is an output (or lyrics file) of a task
// owned by the caller. This prevents arbitrary local files from being served.
func (m *Manager) isResultPath(owner, path string) bool {
	if path == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.order {
		task := m.tasks[id]
		if task == nil || (owner != "" && task.Owner != owner) {
			continue
		}
		if task.Output == path || task.Lyrics == path {
			return true
		}
	}
	return false
}
