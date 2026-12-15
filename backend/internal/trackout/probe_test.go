package trackout

import "testing"

func TestIsBitmapSubtitleCodec(t *testing.T) {
	for _, codec := range []string{"xsub", "XSUB", "dvd_subtitle", "hdmv_pgs_subtitle", "dvb_subtitle"} {
		if !isBitmapSubtitleCodec(codec) {
			t.Fatalf("%s should be detected as image-based subtitle", codec)
		}
	}
	for _, codec := range []string{"subrip", "ass", "webvtt", "mov_text", "", "xsubtitle"} {
		if isBitmapSubtitleCodec(codec) {
			t.Fatalf("%s should not be detected as image-based subtitle", codec)
		}
	}
}

func TestTrackLabel(t *testing.T) {
	cases := []struct {
		title    string
		language string
		want     string
	}{
		{"", "chi", "中文"},
		{"", "ENG", "英语"},
		{"", "jpn", "日语"},
		{"", "und", ""},
		{"", "", ""},
		{"", "xyz", ""},
		{"  评论音轨  ", "chi", "评论音轨"},
	}
	for _, tc := range cases {
		if got := trackLabel(tc.title, tc.language); got != tc.want {
			t.Fatalf("trackLabel(%q, %q) = %q, want %q", tc.title, tc.language, got, tc.want)
		}
	}
}
