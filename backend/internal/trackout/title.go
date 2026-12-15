package trackout

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	junkWordRe    = regexp.MustCompile(`(?i)^(?:完整版|官方|official|mv|pv|竖屏|字幕版|中字|无字幕|纯音频|audio|aac|mp3|flac|wav|h264|h265|x264|x265|10bit|hd|sd|web|webm|mp4|mkv|mov|avi|ts|flv|dvd|dvdrip|rip|dhx|hdtv|bluray|bdrip)$`)
	spaceRe       = regexp.MustCompile(`\s+`)
	trimRe        = regexp.MustCompile(`^[\s\.\-—–·:：|｜,，]+|[\s\.\-—–·:：|｜,，]+$`)
	unsafeCharsRe = regexp.MustCompile(`[\\/:*?"<>|｜]+`)
	underscoreRe  = regexp.MustCompile(`_+`)
)

// DefaultBuiltInCleanup is the ordered list of built-in cleanup regexes shown in
// the UI. Each rule is applied case-insensitively with a space replacement.
// Regex-savvy users can edit or remove rules; the word-level junk vocabulary
// and structural normalization stay fixed and are intentionally not exposed.
const DefaultBuiltInCleanup = `[\[\]【】［］「」『』()（）{}｛｝];(?:bilibili|bili|抖音|西瓜视频|快手|youtube|腾讯视频|爱奇艺|优酷|芒果tv|acfun|niconico|tiktok|twitter|instagram|facebook|直播回放);(?:19|20)\d{2}[-._年/]?\d{1,2}[-._月/]?\d{1,2}日?|\d{8}|(?:19|20)\d{2}年?\d{1,2}月?;\b\d{3,4}\s?[x×]\s?\d{3,4}(?:i|p)?\b;(?:4k|8k|2k|1080p|720p|480p|360p|2160p|60fps|30fps|hdr|蓝光|高清|超清|原画|fullhd);(?:s\d{1,2}e\d{1,3}|ep\s?\d{1,3}|第\s?\d{1,3}\s?[集话期]|vol\.?\s?\d{1,3});[_．\.＋+|｜～~]+`

// CompileBuiltInCleanup parses semicolon-separated regex rules. An empty input
// yields an empty rule set, i.e. no built-in cleanup regex is applied.
func CompileBuiltInCleanup(input string) ([]*regexp.Regexp, error) {
	filters := make([]*regexp.Regexp, 0)
	for _, part := range strings.Split(input, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		compiled, err := regexp.Compile("(?i)" + part)
		if err != nil {
			return nil, fmt.Errorf("内置清洗正则 %q 无效: %w", part, err)
		}
		filters = append(filters, compiled)
	}
	return filters, nil
}

var defaultBuiltInFilters = mustCompileBuiltInCleanup(DefaultBuiltInCleanup)

func mustCompileBuiltInCleanup(input string) []*regexp.Regexp {
	filters, err := CompileBuiltInCleanup(input)
	if err != nil {
		panic(err)
	}
	return filters
}

// CleanTitle derives a local song title from a video filename using the default
// built-in cleanup rules. It never queries any remote metadata service.
func CleanTitle(filename string) string {
	base := filepath.Base(filename)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	return cleanTitleBaseWith(base, defaultBuiltInFilters)
}

// cleanTitleBaseWith removes noise with the supplied built-in regex rules and
// then applies the fixed word-level junk filter and structural normalization.
func cleanTitleBaseWith(base string, builtInFilters []*regexp.Regexp) string {
	s := base
	for _, filter := range builtInFilters {
		s = filter.ReplaceAllString(s, " ")
	}

	words := make([]string, 0)
	for _, word := range strings.Fields(s) {
		word = strings.Trim(word, "-—–·:：|｜,，")
		if word == "" || junkWordRe.MatchString(word) {
			continue
		}
		words = append(words, word)
	}
	cleaned := trimRe.ReplaceAllString(strings.Join(words, " "), "")
	cleaned = spaceRe.ReplaceAllString(cleaned, " ")
	if cleaned == "" {
		return base
	}
	return cleaned
}

// DefaultNameFilter is shown in the UI as plain semicolon-separated terms.
// A * matches exactly one character; the program converts terms to regexes.
// More specific terms come before broad patterns such as 0* so they are not damaged.
// User-added or edited terms are applied to the raw filename before built-in
// cleanup and before these prefilled defaults.
const DefaultNameFilter = `西瓜视频;bilibili;抖音;DVDx;1920x1080;1080p;720p;mp5hd3;第*集;第*话;第*期;00*;01;02;0*`

func splitNameFilterTerms(input string) []string {
	terms := make([]string, 0)
	for _, part := range strings.Split(input, ";") {
		if term := strings.TrimSpace(part); term != "" {
			terms = append(terms, term)
		}
	}
	return terms
}

func compileSimpleNameFilterTerm(part string) (*regexp.Regexp, error) {
	pattern := strings.ReplaceAll(regexp.QuoteMeta(part), `\*`, ".")
	compiled, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return nil, fmt.Errorf("输出名过滤词 %q 无效: %w", part, err)
	}
	return compiled, nil
}

// CompileSimpleNameFilterParts separates user-added or edited terms from the
// untouched prefilled defaults. Callers apply user terms before built-in cleanup.
func CompileSimpleNameFilterParts(input string) ([]*regexp.Regexp, []*regexp.Regexp, error) {
	defaults := make(map[string]bool)
	for _, term := range splitNameFilterTerms(DefaultNameFilter) {
		defaults[term] = true
	}
	userFilters := make([]*regexp.Regexp, 0)
	defaultFilters := make([]*regexp.Regexp, 0)
	for _, term := range splitNameFilterTerms(input) {
		compiled, err := compileSimpleNameFilterTerm(term)
		if err != nil {
			return nil, nil, err
		}
		if defaults[term] {
			defaultFilters = append(defaultFilters, compiled)
			continue
		}
		userFilters = append(userFilters, compiled)
	}
	return userFilters, defaultFilters, nil
}

// CompileSimpleNameFilter returns user terms followed by prefilled defaults.
func CompileSimpleNameFilter(input string) ([]*regexp.Regexp, error) {
	userFilters, defaultFilters, err := CompileSimpleNameFilterParts(input)
	if err != nil {
		return nil, err
	}
	return append(userFilters, defaultFilters...), nil
}

// DeriveOutputTitle applies user terms to the raw filename before built-in
// cleanup, then applies prefilled defaults and advanced regexes to the result.
// An empty builtInFilters slice disables the built-in cleanup regexes.
func DeriveOutputTitle(source string, userFilters, builtInFilters, defaultFilters, advancedFilters []*regexp.Regexp) string {
	base := filepath.Base(source)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	userFiltered := ApplyNameFilter(base, userFilters)
	if strings.TrimSpace(userFiltered) == "" {
		return ""
	}
	title := cleanTitleBaseWith(userFiltered, builtInFilters)
	title = ApplyNameFilter(title, defaultFilters)
	title = ApplyNameFilter(title, advancedFilters)
	return title
}

// CompileNameFilter parses semicolon-separated advanced regular expressions.
func CompileNameFilter(input string) ([]*regexp.Regexp, error) {
	filters := make([]*regexp.Regexp, 0)
	for _, part := range strings.Split(input, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		compiled, err := regexp.Compile(part)
		if err != nil {
			return nil, fmt.Errorf("高级输出名过滤规则 %q 无效: %w", part, err)
		}
		filters = append(filters, compiled)
	}
	return filters, nil
}

// ApplyNameFilter removes matched fragments from a locally derived title.
func ApplyNameFilter(title string, filters []*regexp.Regexp) string {
	result := title
	for _, filter := range filters {
		result = filter.ReplaceAllString(result, " ")
	}
	result = spaceRe.ReplaceAllString(strings.TrimSpace(result), " ")
	result = trimRe.ReplaceAllString(result, "")
	return result
}

// SafeOutputName builds a filesystem-safe output filename from a cleaned title.
func SafeOutputName(title, ext string) string {
	name := unsafeCharsRe.ReplaceAllString(strings.TrimSpace(title), "_")
	name = underscoreRe.ReplaceAllString(name, "_")
	name = spaceRe.ReplaceAllString(strings.TrimSpace(name), " ")
	name = strings.Trim(name, "_ .-")
	if name == "" {
		name = "audio"
	}
	runes := []rune(name)
	if len(runes) > 120 {
		name = strings.TrimSpace(string(runes[:120]))
	}
	return name + ext
}
