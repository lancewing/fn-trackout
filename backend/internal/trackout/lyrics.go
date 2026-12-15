package trackout

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// lyricCue is one timed text fragment read from a subtitle file.
type lyricCue struct {
	Start int64 // milliseconds from the beginning of the source
	Text  string
}

var (
	timeLineStamp = regexp.MustCompile(`^(\d{1,3}):(\d{2}):(\d{2})[,.](\d{1,3})\s*-->`)
	assStamp      = regexp.MustCompile(`^(\d{1,3}):(\d{2}):(\d{2})\.(\d{1,2})$`)
	assDialogue   = regexp.MustCompile(`(?m)^Dialogue:\s`)
	assOverride   = regexp.MustCompile(`\{[^}]*\}`)
	markupTag     = regexp.MustCompile(`<[^>]*>`)
)

// subtitleExtensions lists sidecar formats in the order they are preferred.
var subtitleExtensions = []string{".srt", ".vtt", ".ass", ".ssa"}

// decodeSubtitle strips a UTF BOM when present. Files without a BOM are
// treated as UTF-8; this keeps lyric generation dependency-free and offline.
func decodeSubtitle(data []byte) string {
	if len(data) >= 3 && bytes.Equal(data[:3], []byte{0xEF, 0xBB, 0xBF}) {
		return string(data[3:])
	}
	if len(data) >= 2 {
		switch {
		case data[0] == 0xFF && data[1] == 0xFE:
			return decodeUTF16(data[2:], binary.LittleEndian)
		case data[0] == 0xFE && data[1] == 0xFF:
			return decodeUTF16(data[2:], binary.BigEndian)
		}
	}
	return string(data)
}

func decodeUTF16(data []byte, order binary.ByteOrder) string {
	if len(data)%2 != 0 {
		data = data[:len(data)-1]
	}
	units := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		units = append(units, order.Uint16(data[i:i+2]))
	}
	return string(utf16.Decode(units))
}

func subtitleMillis(hours, minutes, seconds, fraction string) int64 {
	hh, _ := strconv.ParseInt(hours, 10, 64)
	mm, _ := strconv.ParseInt(minutes, 10, 64)
	ss, _ := strconv.ParseInt(seconds, 10, 64)
	ms := 0
	if fraction != "" {
		switch len(fraction) {
		case 1:
			fraction += "00"
		case 2:
			fraction += "0"
		}
		if len(fraction) > 3 {
			fraction = fraction[:3]
		}
		ms, _ = strconv.Atoi(fraction)
	}
	return ((hh*60+mm)*60+ss)*1000 + int64(ms)
}

func assMillis(hours, minutes, seconds, centiseconds string) int64 {
	if len(centiseconds) == 1 {
		centiseconds += "0"
	}
	cs, _ := strconv.Atoi(centiseconds)
	return subtitleMillis(hours, minutes, seconds, "") + int64(cs)*10
}

// parseSubtitleCues detects the subtitle format and returns timed text.
func parseSubtitleCues(data []byte) []lyricCue {
	text := strings.ReplaceAll(decodeSubtitle(data), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if assDialogue.MatchString(text) {
		return parseASSCues(text)
	}
	return parseTimeLineCues(text, strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "webvtt"))
}

// parseTimeLineCues reads SRT and WebVTT cues. The header, cue indexes and
// VTT cue settings are ignored; inline markup is stripped for VTT.
func parseTimeLineCues(text string, stripTags bool) []lyricCue {
	cues := make([]lyricCue, 0)
	var current *lyricCue
	flush := func() {
		if current == nil {
			return
		}
		body := strings.TrimSpace(current.Text)
		if stripTags {
			body = strings.TrimSpace(markupTag.ReplaceAllString(body, ""))
		}
		if body != "" {
			cues = append(cues, lyricCue{Start: current.Start, Text: body})
		}
		current = nil
	}
	for _, line := range strings.Split(text, "\n") {
		if match := timeLineStamp.FindStringSubmatch(line); match != nil {
			flush()
			current = &lyricCue{Start: subtitleMillis(match[1], match[2], match[3], match[4])}
			continue
		}
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if current != nil {
			current.Text += " " + strings.TrimSpace(line)
		}
	}
	flush()
	return cues
}

// parseASSCues reads ASS/SSA Dialogue lines, drops override tags and converts
// explicit line breaks to spaces so one cue maps to one LRC line.
func parseASSCues(text string) []lyricCue {
	cues := make([]lyricCue, 0)
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "Dialogue:") {
			continue
		}
		fields := strings.SplitN(line, ",", 10)
		if len(fields) < 10 {
			continue
		}
		match := assStamp.FindStringSubmatch(strings.TrimSpace(fields[1]))
		if match == nil {
			continue
		}
		body := assOverride.ReplaceAllString(fields[9], "")
		body = strings.ReplaceAll(body, `\N`, " ")
		body = strings.ReplaceAll(body, `\n`, " ")
		body = strings.ReplaceAll(body, `\h`, " ")
		body = strings.TrimSpace(markupTag.ReplaceAllString(body, ""))
		if body == "" {
			continue
		}
		cues = append(cues, lyricCue{Start: assMillis(match[1], match[2], match[3], match[4]), Text: body})
	}
	return cues
}

// findSidecarSubtitle looks for a same-named SRT/VTT/ASS/SSA file next to the
// source. Matching is case-insensitive on both the stem and the extension.
func findSidecarSubtitle(source string) (string, []byte, error) {
	stem := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	dir := filepath.Dir(source)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, nil
	}
	byExt := make(map[string]string)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.EqualFold(strings.TrimSuffix(name, filepath.Ext(name)), stem) {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if _, exists := byExt[ext]; !exists {
			byExt[ext] = name
		}
	}
	for _, ext := range subtitleExtensions {
		name, ok := byExt[ext]
		if !ok {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		return path, data, err
	}
	return "", nil, nil
}

// buildSubtitleExtractArgs maps one embedded subtitle stream to an SRT file.
func buildSubtitleExtractArgs(source string, track int, path string) []string {
	return []string{
		"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-i", source,
		"-map", fmt.Sprintf("0:s:%d", track), "-c:s", "srt",
		path,
	}
}

// extractEmbeddedSubtitle exports the selected embedded subtitle stream as
// SRT. Text subtitles convert losslessly; bitmap streams error out and are
// treated as "no lyrics" by the caller.
func extractEmbeddedSubtitle(ctx context.Context, ffmpeg, source string, track int) ([]byte, error) {
	file, err := os.CreateTemp("", "trackout-subtitle-*.srt")
	if err != nil {
		return nil, err
	}
	path := file.Name()
	_ = file.Close()
	_ = os.Remove(path)
	defer os.Remove(path)

	cmd := exec.CommandContext(ctx, ffmpeg, buildSubtitleExtractArgs(source, track, path)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("提取内嵌字幕失败: %s", lastErrorLine(stderr.String()))
	}
	return os.ReadFile(path)
}

// formatLRC renders cues as standard LRC with hundredth-second precision.
func formatLRC(cues []lyricCue) string {
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].Start < cues[j].Start })
	var out strings.Builder
	for _, cue := range cues {
		total := cue.Start / 1000
		fmt.Fprintf(&out, "[%02d:%02d.%02d]%s\n", total/60, total%60, (cue.Start%1000)/10, cue.Text)
	}
	return out.String()
}

func writeLRCAtomic(path, content string) error {
	tmp := path + ".part"
	defer os.Remove(tmp)
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// generateLyrics writes a same-named .lrc beside the planned audio output.
// SubtitleTrack follows the per-file choice: -1 disables lyrics, 0 prefers a
// sidecar subtitle (falling back to the first embedded stream), and 1..N picks
// the Nth embedded stream. Callers must ignore errors so lyrics never affect
// the audio result.
func generateLyrics(ctx context.Context, cfg Config, task *Task) (string, error) {
	if task.SubtitleTrack < 0 {
		return "", nil
	}
	ext := filepath.Ext(task.plannedOutput)
	lrcPath := strings.TrimSuffix(task.plannedOutput, ext) + ".lrc"

	var cues []lyricCue
	if task.SubtitleTrack == 0 {
		_, data, err := findSidecarSubtitle(task.Source)
		if err != nil {
			return "", err
		}
		if data != nil {
			cues = parseSubtitleCues(data)
		}
	}
	if len(cues) == 0 {
		track := 0
		if task.SubtitleTrack > 0 {
			track = task.SubtitleTrack - 1
		}
		probe, err := Probe(ctx, cfg.FFprobe, task.Source)
		if err != nil {
			return "", err
		}
		if track >= len(probe.SubtitleTracks) {
			return "", nil
		}
		if probe.SubtitleTracks[track].IsBitmap {
			return "", fmt.Errorf("字幕 %d 为图像字幕，不支持生成歌词", track+1)
		}
		data, err := extractEmbeddedSubtitle(ctx, cfg.FFmpeg, task.Source, track)
		if err != nil {
			return "", err
		}
		cues = parseSubtitleCues(data)
	}
	if len(cues) == 0 {
		return "", nil
	}
	if err := writeLRCAtomic(lrcPath, formatLRC(cues)); err != nil {
		return "", err
	}
	return lrcPath, nil
}
