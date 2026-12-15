package trackout

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	customPresetLimit   = 50
	customPresetLabel   = "自定义预设"
	maxPresetNameLength = 40
)

type presetStoreFile struct {
	Owners map[string][]Preset `json:"owners"`
}

// PresetStore keeps per-user custom presets in one atomically written file.
type PresetStore struct {
	mu     sync.Mutex
	path   string
	owners map[string][]Preset
}

func NewPresetStore(path string) *PresetStore {
	store := &PresetStore{path: path, owners: make(map[string][]Preset)}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return store
	}
	var file presetStoreFile
	if err := json.Unmarshal(data, &file); err != nil {
		return store
	}
	for owner, presets := range file.Owners {
		owner = strings.TrimSpace(owner)
		if owner == "" {
			continue
		}
		valid := make([]Preset, 0, len(presets))
		for _, preset := range presets {
			normalized, err := ValidatePreset(preset)
			if err != nil {
				continue
			}
			valid = append(valid, normalized)
		}
		if len(valid) > customPresetLimit {
			valid = valid[:customPresetLimit]
		}
		sort.Slice(valid, func(i, j int) bool { return valid[i].Name < valid[j].Name })
		store.owners[owner] = valid
	}
	return store
}

// ValidatePreset normalizes and bounds a client-supplied preset.
func ValidatePreset(preset Preset) (Preset, error) {
	name := strings.TrimSpace(preset.Name)
	if name == "" {
		return Preset{}, fmt.Errorf("预设名称不能为空")
	}
	if utf8.RuneCountInString(name) > maxPresetNameLength {
		return Preset{}, fmt.Errorf("预设名称最多 %d 个字", maxPresetNameLength)
	}
	for _, ch := range name {
		if unicode.IsControl(ch) || ch == '/' || ch == '\\' {
			return Preset{}, fmt.Errorf("预设名称不能包含控制字符或路径分隔符")
		}
	}
	if isBuiltInPresetName(name) {
		return Preset{}, fmt.Errorf("内置预设名称不可覆盖: %s", name)
	}
	format, err := NormalizeFormat(preset.Format)
	if err != nil {
		return Preset{}, err
	}
	sampleRate, err := NormalizeSampleRate(preset.SampleRate)
	if err != nil {
		return Preset{}, err
	}
	channels, err := NormalizeChannels(preset.Channels)
	if err != nil {
		return Preset{}, err
	}
	return Preset{
		Name:           name,
		Description:    customPresetLabel,
		Format:         format,
		BitrateKbps:    NormalizeBitrate(preset.BitrateKbps),
		SampleRate:     sampleRate,
		Channels:       channels,
		GenerateLyrics: preset.GenerateLyrics,
	}, nil
}

func isBuiltInPresetName(name string) bool {
	for _, preset := range builtInPresets {
		if preset.Name == name {
			return true
		}
	}
	return false
}

// List returns a copy of one owner's custom presets.
func (s *PresetStore) List(owner string) []Preset {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Preset(nil), s.owners[strings.TrimSpace(owner)]...)
}

// Save inserts or replaces one custom preset for an owner.
func (s *PresetStore) Save(owner string, preset Preset) ([]Preset, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return nil, fmt.Errorf("无法确定当前用户")
	}
	normalized, err := ValidatePreset(preset)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	previous := append([]Preset(nil), s.owners[owner]...)
	next := append([]Preset(nil), previous...)
	replaced := false
	for i := range next {
		if next[i].Name == normalized.Name {
			next[i] = normalized
			replaced = true
			break
		}
	}
	if !replaced {
		if len(next) >= customPresetLimit {
			return nil, fmt.Errorf("自定义预设最多 %d 个", customPresetLimit)
		}
		next = append(next, normalized)
	}
	sort.Slice(next, func(i, j int) bool { return next[i].Name < next[j].Name })
	s.owners[owner] = next
	if err := s.persistLocked(); err != nil {
		s.owners[owner] = previous
		return nil, err
	}
	return append([]Preset(nil), next...), nil
}

// Delete removes one custom preset. Built-in names are never stored and are
// therefore rejected here as missing.
func (s *PresetStore) Delete(owner, name string) ([]Preset, error) {
	owner = strings.TrimSpace(owner)
	name = strings.TrimSpace(name)
	if owner == "" {
		return nil, fmt.Errorf("无法确定当前用户")
	}
	if name == "" {
		return nil, fmt.Errorf("预设名称不能为空")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	previous := append([]Preset(nil), s.owners[owner]...)
	next := make([]Preset, 0, len(previous))
	found := false
	for _, preset := range previous {
		if preset.Name == name {
			found = true
			continue
		}
		next = append(next, preset)
	}
	if !found {
		return nil, fmt.Errorf("预设不存在: %s", name)
	}
	s.owners[owner] = next
	if err := s.persistLocked(); err != nil {
		s.owners[owner] = previous
		return nil, err
	}
	return append([]Preset(nil), next...), nil
}

func (s *PresetStore) persistLocked() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(presetStoreFile{Owners: s.owners}, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化预设失败: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建预设目录失败: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("写入预设失败: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("保存预设失败: %w", err)
	}
	return nil
}
