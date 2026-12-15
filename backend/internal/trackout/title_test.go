package trackout

import "testing"

func TestCleanTitle(t *testing.T) {
	cases := []struct{ input, want string }{
		{"艺人A - 曲目A (Live).mp4", "艺人A 曲目A Live"},
		{"【1080P】榜单A_2024-05-01_艺人A_专辑A.mp4", "榜单A 艺人A 专辑A"},
		{"抖音-20240101-轻音乐A.flac", "轻音乐A"},
		{"第01集_曲目B.mp4", "曲目B"},
		{"第02集_曲目C.mp4", "曲目C"},
		{"video.mp4", "video"},
		{"01.曲目D.mp4", "01 曲目D"},
		{"..hidden.mkv", "hidden"},
		{"[标题A]_DVD_Rip|DhX.mp3_[720x480].avi", "标题A"},
	}
	for _, tc := range cases {
		if got := CleanTitle(tc.input); got != tc.want {
			t.Errorf("CleanTitle(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestSimpleNameFilter(t *testing.T) {
	filters, err := CompileSimpleNameFilter(DefaultNameFilter)
	if err != nil {
		t.Fatalf("default simple filter failed to compile: %v", err)
	}
	cases := []struct{ input, want string }{
		{"004-片段A", "片段A"},
		{"001-片段A", "片段A"},
		{"01 片段B", "片段B"},
		{"第一集 曲目C", "曲目C"},
		{"第2集 曲目C", "曲目C"},
		{"标题A DVDx", "标题A"},
		{"标题B 1920x1080.mp5hd3", "标题B"},
		{"bilibili 标题A DVDx", "标题A"},
		{"西瓜视频 标题A", "标题A"},
	}
	for _, tc := range cases {
		if got := ApplyNameFilter(tc.input, filters); got != tc.want {
			t.Errorf("ApplyNameFilter(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestUserTermsRunBeforePrefilledDefaults(t *testing.T) {
	filters, err := CompileSimpleNameFilter(DefaultNameFilter + ";1080p特别版")
	if err != nil {
		t.Fatal(err)
	}
	if got := ApplyNameFilter("1080p特别版 标题A", filters); got != "标题A" {
		t.Fatalf("user term should run before prefilled 1080p: %q", got)
	}
}

func TestUserTermsRunBeforeBuiltInCleanup(t *testing.T) {
	const filename = "系列A 第1集 曲目E-超高清 4K.mp4"
	userFilters, defaultFilters, err := CompileSimpleNameFilterParts(DefaultNameFilter + ";DIVX;《;》;系列B;系列A;-超高清;")
	if err != nil {
		t.Fatal(err)
	}
	if got := DeriveOutputTitle(filename, userFilters, defaultBuiltInFilters, defaultFilters, nil); got != "曲目E" {
		t.Fatalf("DeriveOutputTitle(%q) = %q, want %q", filename, got, "曲目E")
	}
}

func TestDeriveOutputTitleWithDottedName(t *testing.T) {
	userFilters, defaultFilters, err := CompileSimpleNameFilterParts(DefaultNameFilter)
	if err != nil {
		t.Fatal(err)
	}
	if got := DeriveOutputTitle("01.曲目D.mp4", userFilters, defaultBuiltInFilters, defaultFilters, nil); got != "曲目D" {
		t.Fatalf("DeriveOutputTitle = %q, want %q", got, "曲目D")
	}
}

func TestSimpleFilterAsteriskMatchesOneCharacter(t *testing.T) {
	filters, err := CompileSimpleNameFilter("第*集")
	if err != nil {
		t.Fatal(err)
	}
	if got := ApplyNameFilter("第一集 曲目F", filters); got != "曲目F" {
		t.Fatalf("single-character wildcard failed: %q", got)
	}
	if got := ApplyNameFilter("第XX集 曲目F", filters); got != "第XX集 曲目F" {
		t.Fatalf("wildcard should not match multiple characters: %q", got)
	}
}

func TestAdvancedFiltersStackWithSimpleFilters(t *testing.T) {
	simple, err := CompileSimpleNameFilter("西瓜视频")
	if err != nil {
		t.Fatal(err)
	}
	advanced, err := CompileNameFilter("(?i)DVD.*")
	if err != nil {
		t.Fatal(err)
	}
	filters := append(simple, advanced...)
	if got := ApplyNameFilter("西瓜视频 标题A DVDx", filters); got != "标题A" {
		t.Fatalf("stacked filters = %q", got)
	}
}

func TestCompileNameFilterRejectsInvalidRegex(t *testing.T) {
	if _, err := CompileNameFilter("["); err == nil {
		t.Fatal("invalid regex should return an error")
	}
}

func TestCompileBuiltInCleanup(t *testing.T) {
	defaults, err := CompileBuiltInCleanup(DefaultBuiltInCleanup)
	if err != nil {
		t.Fatalf("default built-in cleanup failed to compile: %v", err)
	}
	if len(defaults) != 7 {
		t.Fatalf("default built-in cleanup rule count = %d, want 7", len(defaults))
	}
	empty, err := CompileBuiltInCleanup("")
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty built-in cleanup = %d, %v; want 0, nil", len(empty), err)
	}
	if _, err := CompileBuiltInCleanup("["); err == nil {
		t.Fatal("invalid built-in regex should return an error")
	}
}

func TestEditableBuiltInCleanupChangesTitle(t *testing.T) {
	userFilters, defaultFilters, err := CompileSimpleNameFilterParts("")
	if err != nil {
		t.Fatal(err)
	}
	// A custom rule that keeps source tags but still removes quality tags.
	custom, err := CompileBuiltInCleanup(`(?:4k|8k|2k|1080p|720p|480p|360p|2160p)`)
	if err != nil {
		t.Fatal(err)
	}
	// With defaults, the site tag is removed by the built-in cleanup.
	if got := DeriveOutputTitle("抖音 标题A 720p.mp4", userFilters, defaultBuiltInFilters, defaultFilters, nil); got != "标题A" {
		t.Fatalf("default built-in cleanup = %q, want %q", got, "标题A")
	}
	// With a custom rule set, only resolution is removed; the site tag remains.
	if got := DeriveOutputTitle("抖音 标题A 720p.mp4", userFilters, custom, defaultFilters, nil); got != "抖音 标题A" {
		t.Fatalf("custom built-in cleanup = %q, want %q", got, "抖音 标题A")
	}
}

func TestEmptyBuiltInCleanupDisablesCleanup(t *testing.T) {
	userFilters, defaultFilters, err := CompileSimpleNameFilterParts("")
	if err != nil {
		t.Fatal(err)
	}
	empty, err := CompileBuiltInCleanup("")
	if err != nil {
		t.Fatal(err)
	}
	if got := DeriveOutputTitle("抖音 标题A 720p.mp4", userFilters, empty, defaultFilters, nil); got != "抖音 标题A 720p" {
		t.Fatalf("empty built-in cleanup = %q, want %q", got, "抖音 标题A 720p")
	}
}

func TestSafeOutputName(t *testing.T) {
	if got := SafeOutputName("a/b:c?d", ".mp3"); got != "a_b_c_d.mp3" {
		t.Fatalf("SafeOutputName = %q", got)
	}
	if got := SafeOutputName("a||__b", ".mp3"); got != "a_b.mp3" {
		t.Fatalf("SafeOutputName duplicate separators = %q", got)
	}
	if got := SafeOutputName("   ", ".flac"); got != "audio.flac" {
		t.Fatalf("SafeOutputName fallback = %q", got)
	}
}
