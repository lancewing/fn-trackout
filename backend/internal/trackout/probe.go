package trackout

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// trackLanguageNames maps common ISO 639 language tags to Chinese labels.
// Unknown or "und" tags are left blank so the UI falls back to 音轨N / 字幕N.
var trackLanguageNames = map[string]string{
	"chi": "中文", "zho": "中文", "zh": "中文", "cmn": "中文",
	"eng": "英语", "en": "英语",
	"jpn": "日语", "ja": "日语",
	"kor": "韩语", "ko": "韩语",
	"fra": "法语", "fre": "法语", "fr": "法语",
	"deu": "德语", "ger": "德语", "de": "德语",
	"spa": "西班牙语", "es": "西班牙语",
	"ita": "意大利语", "it": "意大利语",
	"por": "葡萄牙语", "pt": "葡萄牙语",
	"rus": "俄语", "ru": "俄语",
	"ara": "阿拉伯语", "ar": "阿拉伯语",
	"tha": "泰语", "th": "泰语",
	"vie": "越南语", "vi": "越南语",
	"ind": "印尼语", "id": "印尼语",
}

// trackLabel prefers an explicit stream title, then a known language tag.
func trackLabel(title, language string) string {
	if name := strings.TrimSpace(title); name != "" {
		return name
	}
	code := strings.ToLower(strings.TrimSpace(language))
	return trackLanguageNames[code]
}

// AudioTrack describes one audio stream; Index is the ordinal used by -map 0:a:<n>.
type AudioTrack struct {
	Index      int    `json:"index"`
	Codec      string `json:"codec"`
	Channels   int    `json:"channels"`
	SampleRate string `json:"sampleRate"`
	Label      string `json:"label,omitempty"`
}

// bitmapSubtitleCodecs are ffprobe codec names for image-based subtitles.
// They cannot be converted to text lyrics by this application.
var bitmapSubtitleCodecs = map[string]bool{
	"xsub": true, "dvd_subtitle": true, "dvdsub": true,
	"hdmv_pgs_subtitle": true, "pgssub": true, "dvb_subtitle": true,
}

func isBitmapSubtitleCodec(codec string) bool {
	return bitmapSubtitleCodecs[strings.ToLower(strings.TrimSpace(codec))]
}

// SubtitleTrack describes one embedded subtitle stream; Index is the ordinal
// used by -map 0:s:<n>. IsBitmap marks image-based streams that cannot become
// text lyrics.
type SubtitleTrack struct {
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Label    string `json:"label,omitempty"`
	IsBitmap bool   `json:"isBitmap,omitempty"`
}

// ProbeResult is the compact information needed by the conversion queue.
type ProbeResult struct {
	Duration           float64         `json:"duration"`
	AudioTracks        []AudioTrack    `json:"audioTracks"`
	HasVideo           bool            `json:"hasVideo"`
	SubtitleStreams    int             `json:"subtitleStreams"`
	SubtitleTracks     []SubtitleTrack `json:"subtitleTracks"`
	HasSidecarSubtitle bool            `json:"hasSidecarSubtitle"`
}

type ffprobeStream struct {
	Index      int    `json:"index"`
	CodecType  string `json:"codec_type"`
	CodecName  string `json:"codec_name"`
	Channels   int    `json:"channels"`
	SampleRate string `json:"sample_rate"`
	Tags       struct {
		Language string `json:"language"`
		Title    string `json:"title"`
	} `json:"tags"`
}

type ffprobeOutput struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []ffprobeStream `json:"streams"`
}

// Probe reads duration and stream information with ffprobe.
func Probe(ctx context.Context, ffprobe, path string) (ProbeResult, error) {
	result := ProbeResult{AudioTracks: []AudioTrack{}, SubtitleTracks: []SubtitleTrack{}}
	args := []string{
		"-v", "error",
		"-show_entries", "format=duration:stream=index,codec_type,codec_name,channels,sample_rate:stream_tags=language,title",
		"-of", "json",
		path,
	}
	out, err := exec.CommandContext(ctx, ffprobe, args...).Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return result, fmt.Errorf("ffprobe 失败: %s", strings.TrimSpace(string(exitErr.Stderr)))
		}
		return result, fmt.Errorf("无法运行 ffprobe: %w", err)
	}
	var raw ffprobeOutput
	if err := json.Unmarshal(out, &raw); err != nil {
		return result, fmt.Errorf("解析 ffprobe 输出失败: %w", err)
	}
	if raw.Format.Duration != "" {
		result.Duration, _ = strconv.ParseFloat(raw.Format.Duration, 64)
	}
	audioOrdinal := 0
	subtitleOrdinal := 0
	for _, stream := range raw.Streams {
		label := trackLabel(stream.Tags.Title, stream.Tags.Language)
		switch stream.CodecType {
		case "audio":
			result.AudioTracks = append(result.AudioTracks, AudioTrack{
				Index:      audioOrdinal,
				Codec:      stream.CodecName,
				Channels:   stream.Channels,
				SampleRate: stream.SampleRate,
				Label:      label,
			})
			audioOrdinal++
		case "video":
			result.HasVideo = true
		case "subtitle":
			result.SubtitleStreams++
			result.SubtitleTracks = append(result.SubtitleTracks, SubtitleTrack{
				Index:    subtitleOrdinal,
				Codec:    stream.CodecName,
				Label:    label,
				IsBitmap: isBitmapSubtitleCodec(stream.CodecName),
			})
			subtitleOrdinal++
		}
	}
	return result, nil
}
