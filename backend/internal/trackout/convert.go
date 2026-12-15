package trackout

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type formatInfo struct {
	Ext        string
	Codec      string
	UseBitrate bool
}

var supportedFormats = map[string]formatInfo{
	"mp3":  {Ext: ".mp3", Codec: "libmp3lame", UseBitrate: true},
	"m4a":  {Ext: ".m4a", Codec: "aac", UseBitrate: true},
	"aac":  {Ext: ".m4a", Codec: "aac", UseBitrate: true},
	"flac": {Ext: ".flac", Codec: "flac"},
	"wav":  {Ext: ".wav", Codec: "pcm_s16le"},
}

// SupportedFormats returns the format names exposed by the API.
func SupportedFormats() []string {
	return []string{"mp3", "m4a", "flac", "wav"}
}

// NormalizeFormat validates a requested output format and returns its canonical name.
func NormalizeFormat(input string) (string, error) {
	format := strings.ToLower(strings.TrimSpace(input))
	info, ok := supportedFormats[format]
	if !ok {
		return "", fmt.Errorf("不支持的输出格式: %s", input)
	}
	if format == "aac" {
		format = "m4a"
	}
	_ = info
	return format, nil
}

// LoadTextSetting reads a single-line setting written by a lifecycle script.
// Missing, empty, or unreadable files are treated as "not configured".
func LoadTextSetting(path string) string {
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// LoadDefaultFormat reads the wizard-persisted format and falls back to mp3.
func LoadDefaultFormat(path string) string {
	format, err := NormalizeFormat(LoadTextSetting(path))
	if err != nil {
		return "mp3"
	}
	return format
}

// NormalizeBitrate applies sane bounds and a default for lossy formats.
func NormalizeBitrate(input int) int {
	if input <= 0 {
		return 192
	}
	if input < 32 {
		return 32
	}
	if input > 320 {
		return 320
	}
	return input
}

var allowedSampleRates = map[int]bool{
	0: true, 8000: true, 11025: true, 12000: true, 16000: true,
	22050: true, 24000: true, 32000: true, 44100: true, 48000: true,
	88200: true, 96000: true,
}

// NormalizeSampleRate accepts 0 (keep source) or a common output rate in Hz.
func NormalizeSampleRate(input int) (int, error) {
	if !allowedSampleRates[input] {
		return 0, fmt.Errorf("不支持的采样率: %d Hz", input)
	}
	return input, nil
}

// NormalizeChannels accepts 0 (keep source), 1 (mono) or 2 (stereo).
func NormalizeChannels(input int) (int, error) {
	if input != 0 && input != 1 && input != 2 {
		return 0, fmt.Errorf("声道数需为 0（保持源）、1 或 2")
	}
	return input, nil
}

// Preset is a reusable set of encoding settings exposed by /api/config.
type Preset struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	Format         string `json:"format"`
	BitrateKbps    int    `json:"bitrateKbps"`
	SampleRate     int    `json:"sampleRate"`
	Channels       int    `json:"channels"`
	GenerateLyrics bool   `json:"generateLyrics"`
}

// Grouped by format (lossless first) and ordered from higher to lower quality
// inside each format. The frontend keeps the same order inside its optgroups.
var builtInPresets = []Preset{
	{Name: "无损 FLAC", Description: "无损保留，保持源采样率与声道", Format: "flac", GenerateLyrics: true},
	{Name: "兼容 M4A", Description: "AAC 源优先流拷贝，其他源 192 kbps", Format: "m4a", BitrateKbps: 192, GenerateLyrics: true},
	{Name: "高音质 MP3", Description: "320 kbps，48 kHz 立体声", Format: "mp3", BitrateKbps: 320, SampleRate: 48000, Channels: 2, GenerateLyrics: true},
	{Name: "标准 MP3", Description: "192 kbps，保持源采样率与声道", Format: "mp3", BitrateKbps: 192, GenerateLyrics: true},
	{Name: "语音 MP3", Description: "128 kbps，44.1 kHz 单声道", Format: "mp3", BitrateKbps: 128, SampleRate: 44100, Channels: 1, GenerateLyrics: false},
}

// BuiltInPresets returns a copy so callers cannot mutate the shared defaults.
func BuiltInPresets() []Preset {
	return append([]Preset(nil), builtInPresets...)
}

func buildFFmpegArgs(source, output, format string, bitrate, track, sampleRate, channels int, title, artist, sourceCodec string) []string {
	info := supportedFormats[format]
	args := []string{
		"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-i", source,
		"-map", fmt.Sprintf("0:a:%d", track),
		"-vn",
		"-map_metadata", "0",
		"-metadata", "title=" + title,
	}
	if artist != "" {
		args = append(args, "-metadata", "artist="+artist)
	}
	canCopy := format == "m4a" && strings.EqualFold(sourceCodec, "aac") && sampleRate == 0 && channels == 0
	if canCopy {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", info.Codec)
		if info.UseBitrate {
			args = append(args, "-b:a", fmt.Sprintf("%dk", NormalizeBitrate(bitrate)))
		}
		if sampleRate > 0 {
			args = append(args, "-ar", strconv.Itoa(sampleRate))
		}
		if channels > 0 {
			args = append(args, "-ac", strconv.Itoa(channels))
		}
	}
	return append(args, "-progress", "pipe:1", "-nostats", output)
}

// partFilePath keeps the final extension at the end so ffmpeg can infer the
// muxer from a temporary file such as ".song.part-<id>.mp3".
func partFilePath(plannedOutput, id string) string {
	ext := filepath.Ext(plannedOutput)
	base := strings.TrimSuffix(filepath.Base(plannedOutput), ext)
	return filepath.Join(filepath.Dir(plannedOutput), "."+base+".part-"+id+ext)
}

type progressLine struct {
	key   string
	value string
}

func parseProgressLine(line string) (progressLine, bool) {
	line = strings.TrimSpace(line)
	idx := strings.IndexByte(line, '=')
	if idx <= 0 {
		return progressLine{}, false
	}
	return progressLine{key: line[:idx], value: line[idx+1:]}, true
}

func updateProgressFromLine(line string, duration float64) (float64, bool) {
	item, ok := parseProgressLine(line)
	if !ok {
		return 0, false
	}
	switch item.key {
	case "progress":
		if item.value == "end" {
			return 1, true
		}
	case "out_time_ms", "out_time_us":
		micros, err := strconv.ParseFloat(item.value, 64)
		if err != nil || duration <= 0 || micros <= 0 {
			return 0, false
		}
		seconds := micros / 1_000_000
		percent := seconds / duration
		if percent > 0.99 {
			percent = 0.99
		}
		return percent, true
	}
	return 0, false
}

func lastErrorLine(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(lines) == 0 {
		return "ffmpeg 转换失败"
	}
	tail := lines[len(lines)-1]
	if len(tail) > 500 {
		tail = tail[len(tail)-500:]
	}
	return tail
}

// runConversion probes the source, runs ffmpeg, and atomically renames the
// completed .part file to its final output path.
func runConversion(ctx context.Context, cfg Config, task *Task, onProgress func(float64)) (string, error) {
	probe, err := Probe(ctx, cfg.FFprobe, task.Source)
	if err != nil {
		return "", err
	}
	if len(probe.AudioTracks) == 0 {
		return "", fmt.Errorf("源文件没有音频流: %s", filepath.Base(task.Source))
	}
	if task.AudioTrack < 0 || task.AudioTrack >= len(probe.AudioTracks) {
		return "", fmt.Errorf("音轨序号 %d 不存在，源文件共有 %d 条音轨", task.AudioTrack+1, len(probe.AudioTracks))
	}

	format, err := NormalizeFormat(task.Format)
	if err != nil {
		return "", err
	}
	partPath := partFilePath(task.plannedOutput, task.ID)
	_ = os.Remove(partPath)
	args := buildFFmpegArgs(task.Source, partPath, format, task.BitrateKbps, task.AudioTrack,
		task.SampleRate, task.Channels, task.Title, task.Artist, probe.AudioTracks[task.AudioTrack].Codec)

	cmd := exec.CommandContext(ctx, cfg.FFmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("无法读取 ffmpeg 进度: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("无法启动 ffmpeg: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if percent, ok := updateProgressFromLine(scanner.Text(), probe.Duration); ok && onProgress != nil {
			onProgress(percent)
		}
	}
	waitErr := cmd.Wait()
	_ = stdout.Close()
	if ctx.Err() != nil {
		_ = os.Remove(partPath)
		return "", ctx.Err()
	}
	if waitErr != nil {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("ffmpeg 转换失败: %s", lastErrorLine(stderr.String()))
	}
	if err := os.Rename(partPath, task.plannedOutput); err != nil {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("写入结果文件失败: %w", err)
	}
	if onProgress != nil {
		onProgress(1)
	}
	return task.plannedOutput, nil
}
