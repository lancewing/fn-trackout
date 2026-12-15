package trackout

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeFormatAndBitrate(t *testing.T) {
	format, err := NormalizeFormat("AAC")
	if err != nil || format != "m4a" {
		t.Fatalf("NormalizeFormat(AAC) = %q, %v", format, err)
	}
	if _, err := NormalizeFormat("ogg"); err == nil {
		t.Fatal("unsupported format should fail")
	}
	if got := NormalizeBitrate(0); got != 192 {
		t.Fatalf("default bitrate = %d", got)
	}
	if got := NormalizeBitrate(999); got != 320 {
		t.Fatalf("bitrate cap = %d", got)
	}
}

func TestLoadDefaultFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "default_format")

	if got := LoadDefaultFormat(path); got != "mp3" {
		t.Fatalf("missing default format = %q, want mp3", got)
	}
	if err := os.WriteFile(path, []byte("flac\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadDefaultFormat(path); got != "flac" {
		t.Fatalf("persisted default format = %q, want flac", got)
	}
	if err := os.WriteFile(path, []byte("ogg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadDefaultFormat(path); got != "mp3" {
		t.Fatalf("invalid default format = %q, want mp3 fallback", got)
	}
}

func TestBuildFFmpegArgs(t *testing.T) {
	copyArgs := buildFFmpegArgs("/in/video.mp4", "/out/song.m4a", "m4a", 192, 0, 0, 0, "曲目A", "", "aac")
	if !containsSequence(copyArgs, "-c:a", "copy") {
		t.Fatalf("AAC to M4A should stream-copy: %v", copyArgs)
	}
	if !containsSequence(copyArgs, "-metadata", "title=曲目A") {
		t.Fatalf("title tag missing: %v", copyArgs)
	}
	if !containsSequence(copyArgs, "-map", "0:a:0") {
		t.Fatalf("audio track map missing: %v", copyArgs)
	}

	encodeArgs := buildFFmpegArgs("/in/video.mp4", "/out/song.mp3", "mp3", 0, 1, 0, 0, "曲目A", "", "aac")
	if !containsSequence(encodeArgs, "-c:a", "libmp3lame") || !containsSequence(encodeArgs, "-b:a", "192k") {
		t.Fatalf("MP3 re-encode args wrong: %v", encodeArgs)
	}
	if !containsSequence(encodeArgs, "-map", "0:a:1") {
		t.Fatalf("second audio track not selected: %v", encodeArgs)
	}
}

func TestBuildFFmpegArgsWithArtist(t *testing.T) {
	args := buildFFmpegArgs("/in/video.mp4", "/out/song.mp3", "mp3", 192, 0, 0, 0, "曲目A", "艺人A", "aac")
	if !containsSequence(args, "-metadata", "artist=艺人A") {
		t.Fatalf("artist tag missing: %v", args)
	}
	withoutArtist := buildFFmpegArgs("/in/video.mp4", "/out/song.mp3", "mp3", 192, 0, 0, 0, "曲目A", "", "aac")
	if containsSequence(withoutArtist, "-metadata", "artist=") {
		t.Fatalf("empty artist should not write artist tag: %v", withoutArtist)
	}
}

func TestNormalizeSampleRateAndChannels(t *testing.T) {
	if got, err := NormalizeSampleRate(0); err != nil || got != 0 {
		t.Fatalf("keep source sample rate = %d, %v", got, err)
	}
	if got, err := NormalizeSampleRate(48000); err != nil || got != 48000 {
		t.Fatalf("48 kHz = %d, %v", got, err)
	}
	if _, err := NormalizeSampleRate(12345); err == nil {
		t.Fatal("unsupported sample rate should fail")
	}
	if got, err := NormalizeChannels(2); err != nil || got != 2 {
		t.Fatalf("stereo = %d, %v", got, err)
	}
	if _, err := NormalizeChannels(6); err == nil {
		t.Fatal("unsupported channel count should fail")
	}
}

func TestBuildFFmpegArgsResampleDisablesCopy(t *testing.T) {
	args := buildFFmpegArgs("/in/video.mp4", "/out/song.m4a", "m4a", 192, 0, 48000, 2, "曲目A", "", "aac")
	if containsSequence(args, "-c:a", "copy") {
		t.Fatalf("resampling must re-encode: %v", args)
	}
	if !containsSequence(args, "-ar", "48000") || !containsSequence(args, "-ac", "2") {
		t.Fatalf("sample rate/channel args missing: %v", args)
	}
}

func TestBuiltInPresetsAreValid(t *testing.T) {
	presets := BuiltInPresets()
	if len(presets) == 0 {
		t.Fatal("expected built-in presets")
	}
	for _, preset := range presets {
		if _, err := NormalizeFormat(preset.Format); err != nil {
			t.Fatalf("preset %s format: %v", preset.Name, err)
		}
		if _, err := NormalizeSampleRate(preset.SampleRate); err != nil {
			t.Fatalf("preset %s sample rate: %v", preset.Name, err)
		}
		if _, err := NormalizeChannels(preset.Channels); err != nil {
			t.Fatalf("preset %s channels: %v", preset.Name, err)
		}
	}

	wantOrder := []string{"无损 FLAC", "兼容 M4A", "高音质 MP3", "标准 MP3", "语音 MP3"}
	if len(presets) != len(wantOrder) {
		t.Fatalf("built-in preset count = %d, want %d", len(presets), len(wantOrder))
	}
	for i, name := range wantOrder {
		if presets[i].Name != name {
			t.Fatalf("built-in preset[%d] = %q, want %q", i, presets[i].Name, name)
		}
	}
}

func TestPartFilePathKeepsExtension(t *testing.T) {
	got := partFilePath("/out/sample_clip.mp3", "task-1")
	want := "/out/.sample_clip.part-task-1.mp3"
	if got != want {
		t.Fatalf("partFilePath = %q, want %q", got, want)
	}
}

func TestProgressParsing(t *testing.T) {
	if percent, ok := updateProgressFromLine("out_time_ms=30000000", 60); !ok || percent < 0.49 || percent > 0.51 {
		t.Fatalf("progress = %f, %v", percent, ok)
	}
	if percent, ok := updateProgressFromLine("progress=end", 60); !ok || percent != 1 {
		t.Fatalf("end progress = %f, %v", percent, ok)
	}
	if _, ok := updateProgressFromLine("frame=12", 60); ok {
		t.Fatal("unrelated line should be ignored")
	}
}

func containsSequence(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		matched := true
		for j := range seq {
			if args[i+j] != seq[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}
