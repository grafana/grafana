package router

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCompileGroupPatterns(t *testing.T) {
	patterns := CompileGroupPatterns([]string{"*.grafana.app", "*.grafana.com"})

	require.True(t, MatchesAnyPattern("dashboard.grafana.app", patterns))
	require.True(t, MatchesAnyPattern("billing.grafana.com", patterns))
	require.False(t, MatchesAnyPattern("apps", patterns))
	require.False(t, MatchesAnyPattern("coordination.k8s.io", patterns))
}

func TestCompileGroupPatterns_DotsAreLiteral(t *testing.T) {
	// Regression test: dots in the pattern must match literal dots, not any character.
	// *.grafana.app should NOT match evilXgrafanaXapp (where X is any non-dot).
	patterns := CompileGroupPatterns([]string{"*.grafana.app"})

	require.True(t, MatchesAnyPattern("dashboard.grafana.app", patterns))
	require.False(t, MatchesAnyPattern("evilXgrafanaXapp", patterns), "pattern must not treat . as wildcard")
}

func TestMatchesAnyPattern_EmptyMeansMatchAll(t *testing.T) {
	require.True(t, MatchesAnyPattern("anything.at.all", nil))
}

func TestCompileGroupPatterns_RegexMetacharactersAreLiteral(t *testing.T) {
	// Regression test: only "*" is special. Escaping just "." left every other
	// regex metacharacter live, so "*.grafana+app" compiled to
	// ^.*\.grafana+app$ and over-matched "x.grafanaaaapp" -- the wrong
	// direction for a narrowing allowlist.
	patterns := CompileGroupPatterns([]string{"*.grafana+app"})

	require.False(t, MatchesAnyPattern("dashboard.grafanaaaapp", patterns), "+ must not act as a regex quantifier")
	require.False(t, MatchesAnyPattern("dashboard.grafanaapp", patterns), "+ must not act as a regex quantifier")
	require.True(t, MatchesAnyPattern("dashboard.grafana+app", patterns), "the literal pattern must still match itself")
}

// TestCompileGroupPatterns_NoPatternFailsToCompile documents the guarantee
// that replaced the old invalid-pattern test: regexp.QuoteMeta always emits a
// valid literal, so glob compilation is total -- input that looks like broken
// regex syntax is just a literal group name, never a compile error.
func TestCompileGroupPatterns_NoPatternFailsToCompile(t *testing.T) {
	patterns := CompileGroupPatterns([]string{"[unterminated"})
	require.Len(t, patterns, 1)

	require.True(t, MatchesAnyPattern("[unterminated", patterns))
	require.False(t, MatchesAnyPattern("unterminated", patterns))
	require.False(t, MatchesAnyPattern("u", patterns))
}

// An aggregate source polls at its interval, spread by the poll jitter.
func TestAggregateSourcePollInterval(t *testing.T) {
	source, err := NewAggregateSource(AggregateSourceOptions{Name: "first", URL: "https://first.invalid", PollInterval: 10 * time.Minute})
	require.NoError(t, err)
	require.Equal(t, "aggregate:first", source.source)
	now := time.Now()
	source.cooldown.OnSuccess(now)
	require.InDelta(t, float64(10*time.Minute), float64(source.cooldown.Until(now)), defaultAggregateJitter*float64(10*time.Minute), "the configured interval, spread by the jitter")

	source, err = NewAggregateSource(AggregateSourceOptions{Name: "default", URL: "https://default.invalid"})
	require.NoError(t, err)
	require.Equal(t, DefaultPollInterval, source.cooldown.steady)
}
