package trackout

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSRTAndFormatLRC(t *testing.T) {
	srt := "1\n00:00:01,250 --> 00:00:03,000\n曲目A歌词\n\n" +
		"2\n00:01:05,500 --> 00:01:07,000\n第二句\n"
	cues := parseSubtitleCues([]byte(srt))
	if len(cues) != 2 {
		t.Fatalf("cues = %d, want 2: %+v", len(cues), cues)
	}
	if cues[0].Start != 1250 || cues[0].Text != "曲目A歌词" {
		t.Fatalf("first cue = %+v", cues[0])
	}
	if cues[1].Start != 65500 || cues[1].Text != "第二句" {
		t.Fatalf("second cue = %+v", cues[1])
	}
	got := formatLRC(cues)
	want := "[00:01.25]曲目A歌词\n[01:05.50]第二句\n"
	if got != want {
		t.Fatalf("formatLRC = %q, want %q", got, want)
	}
}

func TestParseVTT(t *testing.T) {
	vtt := "WEBVTT\n\n" +
		"cue-1\n00:00:02.000 --> 00:00:04.000 align:start\n" +
		"<c.yellow>带标记的第一句</c>\n\n" +
		"00:00:06.100 --> 00:00:08.000\n第二句\n"
	cues := parseSubtitleCues([]byte(vtt))
	if len(cues) != 2 {
		t.Fatalf("cues = %d, want 2: %+v", len(cues), cues)
	}
	if cues[0].Start != 2000 || strings.Contains(cues[0].Text, "<") {
		t.Fatalf("vtt first cue = %+v", cues[0])
	}
	if cues[1].Start != 6100 || cues[1].Text != "第二句" {
		t.Fatalf("vtt second cue = %+v", cues[1])
	}
}

func TestParseASS(t *testing.T) {
	ass := "[Script Info]\nTitle: sample\n\n[Events]\n" +
		"Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		`Dialogue: 0,0:00:03.25,0:00:05.00,Default,,0,0,0,,{\i1}带样式\N第二行{\i0}` + "\n" +
		`Dialogue: 0,0:00:07.10,0:00:09.00,Default,,0,0,0,,普通行` + "\n"
	cues := parseSubtitleCues([]byte(ass))
	if len(cues) != 2 {
		t.Fatalf("cues = %d, want 2: %+v", len(cues), cues)
	}
	if cues[0].Start != 3250 {
		t.Fatalf("ass start = %d, want 3250", cues[0].Start)
	}
	if cues[0].Text != "带样式 第二行" {
		t.Fatalf("ass text = %q, want stripped body", cues[0].Text)
	}
	if cues[1].Start != 7100 || cues[1].Text != "普通行" {
		t.Fatalf("ass second cue = %+v", cues[1])
	}
}

func TestDecodeSubtitleBOM(t *testing.T) {
	if got := decodeSubtitle(append([]byte{0xEF, 0xBB, 0xBF}, []byte("纯文本")...)); got != "纯文本" {
		t.Fatalf("utf8 bom = %q", got)
	}
	le := append([]byte{0xFF, 0xFE}, []byte{'H', 0x00, 'i', 0x00}...)
	if got := decodeSubtitle(le); got != "Hi" {
		t.Fatalf("utf16le bom = %q", got)
	}
}

func TestFindSidecarSubtitleCaseInsensitive(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "sample_clip.mp4")
	if err := os.WriteFile(source, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SAMPLE_CLIP.SRT"), []byte("1\n00:00:00,000 --> 00:00:01,000\n歌词\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, data, err := findSidecarSubtitle(source)
	if err != nil || path == "" || len(data) == 0 {
		t.Fatalf("sidecar = %q, %d bytes, %v", path, len(data), err)
	}
	cues := parseSubtitleCues(data)
	if len(cues) != 1 || cues[0].Text != "歌词" {
		t.Fatalf("sidecar cues = %+v", cues)
	}
}

func TestFormatLRCSortsCues(t *testing.T) {
	got := formatLRC([]lyricCue{{Start: 9000, Text: "后"}, {Start: 1500, Text: "先"}})
	want := "[00:01.50]先\n[00:09.00]后\n"
	if got != want {
		t.Fatalf("formatLRC = %q, want %q", got, want)
	}
}

func TestGenerateLyricsFromSidecar(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "sample_clip.mp4")
	sidecar := filepath.Join(dir, "sample_clip.srt")
	subtitle := "1\n00:00:01,000 --> 00:00:02,500\n本地歌词\n"
	if err := os.WriteFile(source, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sidecar, []byte(subtitle), 0o644); err != nil {
		t.Fatal(err)
	}
	planned := filepath.Join(dir, "输出名.mp3")
	task := &Task{Source: source, plannedOutput: planned, GenerateLyrics: true, SubtitleTrack: 0}

	path, err := generateLyrics(context.Background(), Config{}, task)
	if err != nil {
		t.Fatalf("generateLyrics: %v", err)
	}
	want := filepath.Join(dir, "输出名.lrc")
	if path != want {
		t.Fatalf("lrc path = %q, want %q", path, want)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "[00:01.00]本地歌词\n" {
		t.Fatalf("lrc content = %q, %v", string(data), err)
	}
}

func TestGenerateLyricsDisabled(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "sample_clip.mp4")
	if err := os.WriteFile(source, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	planned := filepath.Join(dir, "song.mp3")
	task := &Task{Source: source, plannedOutput: planned, SubtitleTrack: -1}
	path, err := generateLyrics(context.Background(), Config{}, task)
	if err != nil || path != "" {
		t.Fatalf("disabled lyrics = %q, %v", path, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "song.lrc")); !os.IsNotExist(err) {
		t.Fatalf("disabled lyrics should not create .lrc: %v", err)
	}
}

func TestBuildSubtitleExtractArgs(t *testing.T) {
	args := buildSubtitleExtractArgs("/in/video.mp4", 2, "/tmp/sub.srt")
	if !containsSequence(args, "-map", "0:s:2") {
		t.Fatalf("subtitle track map missing: %v", args)
	}
	if !containsSequence(args, "-c:s", "srt") {
		t.Fatalf("subtitle codec missing: %v", args)
	}
}

func TestWriteLRCAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "song.lrc")
	if err := writeLRCAtomic(path, "[00:01.00]歌词\n"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "[00:01.00]歌词\n" {
		t.Fatalf("lrc content = %q, %v", string(data), err)
	}
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Fatalf("temporary part file was not cleaned up: %v", err)
	}
}
