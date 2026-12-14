package router

import (
	"regexp"
	"strings"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/setting"
)

// ReadGroupPatterns reads a group pattern key, or its old *_regex name. The
// old name must keep working: a router that ignored it would match every group
// the target serves.
func ReadGroupPatterns(section *setting.DynamicSection, sectionName, key string, legacyKey ...string) []string {
	value := section.Key(key).MustString("")
	if value != "" {
		return SplitGroupPatterns(value)
	}
	for _, k := range legacyKey {
		value = section.Key(k).MustString("")
		if value != "" {
			logging.DefaultLogger.Warn("router: deprecated config key", "section", sectionName, "key", k, "replacement", key)
			return SplitGroupPatterns(value)
		}
	}
	return nil
}

// SplitGroupPatterns splits a comma-separated list of glob patterns. Empty
// input yields nil, which matches every group.
func SplitGroupPatterns(raw string) []string {
	if raw == "" {
		return nil
	}
	var patterns []string
	for p := range strings.SplitSeq(raw, ",") {
		patterns = append(patterns, strings.TrimSpace(p))
	}
	return patterns
}

// CompileGroupPatterns turns glob patterns ("*.grafana.app") into anchored
// regexps. "*" is the only special character; everything else is quoted,
// since the patterns are an allowlist and a live metacharacter would widen it.
// Quoting also means no pattern can fail to compile.
func CompileGroupPatterns(patterns []string) []*regexp.Regexp {
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		var b strings.Builder
		b.WriteString("^")
		parts := strings.Split(p, "*")
		for i, part := range parts {
			b.WriteString(regexp.QuoteMeta(part))
			// Each * in the original pattern becomes .* in the regex
			if i < len(parts)-1 {
				b.WriteString(".*")
			}
		}
		b.WriteString("$")
		compiled = append(compiled, regexp.MustCompile(b.String()))
	}
	return compiled
}

// MatchesAnyPattern reports whether groupName matches any of patterns. No
// patterns means every group matches.
func MatchesAnyPattern(groupName string, patterns []*regexp.Regexp) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, re := range patterns {
		if re.MatchString(groupName) {
			return true
		}
	}
	return false
}
