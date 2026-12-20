package router

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

type scriptedFetcher struct {
	results [][]Backend
	err     error
	calls   int
}

func (f *scriptedFetcher) Fetch(context.Context) ([]Backend, int, error) {
	if f.err != nil {
		return nil, 0, f.err
	}
	r := f.results[min(f.calls, len(f.results)-1)]
	f.calls++
	return r, 0, nil
}

func shrinkBackends(n int) []Backend {
	out := make([]Backend, 0, n)
	for i := range n {
		out = append(out, priorityBackend(fmt.Sprintf("g%d.ext.grafana.app", i), fmt.Sprintf("k%d", i)))
	}
	return out
}

func newShrinkSource(results ...[]Backend) (*PolledSource, *scriptedFetcher) {
	f := &scriptedFetcher{results: results}
	return &PolledSource{source: "test", fetcher: f, cooldown: newCooldown(1, 1, 1)}, f
}

func TestPolledSourceHoldsSuspiciousShrinkUntilSecondPollAgrees(t *testing.T) {
	dirty := make(chan struct{}, 8)
	tests := map[string]struct {
		full, shrunk int
		held         bool
	}{
		"all groups gone":                    {full: 3, shrunk: 0, held: true},
		"small source loses most groups":     {full: 4, shrunk: 1, held: false},
		"large source loses over half":       {full: 10, shrunk: 4, held: true},
		"large source loses exactly half":    {full: 10, shrunk: 5, held: false},
		"large source loses a few":           {full: 10, shrunk: 8, held: false},
		"empty source stays empty":           {full: 0, shrunk: 0, held: false},
		"large source loses all but a group": {full: 20, shrunk: 1, held: true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			src, _ := newShrinkSource(shrinkBackends(tc.full), shrinkBackends(tc.shrunk), shrinkBackends(tc.shrunk))
			src.poll(t.Context(), dirty)
			require.Len(t, src.current().backends, tc.full)

			src.poll(t.Context(), dirty)
			if tc.held {
				require.Error(t, src.current().err)
				require.Len(t, src.current().backends, tc.full, "the previous backends keep serving")
				src.poll(t.Context(), dirty)
			}
			require.NoError(t, src.current().err)
			require.Len(t, src.current().backends, tc.shrunk)
		})
	}
}

func TestPolledSourceShrinkNeedsTheSameSetTwice(t *testing.T) {
	dirty := make(chan struct{}, 8)
	full := shrinkBackends(10)
	// Two different small sets in a row do not agree, so neither is accepted.
	src, _ := newShrinkSource(full, shrinkBackends(2), shrinkBackends(3), shrinkBackends(3))
	for range 2 {
		src.poll(t.Context(), dirty)
	}
	src.poll(t.Context(), dirty)
	require.Error(t, src.current().err)
	require.Len(t, src.current().backends, 10)
	src.poll(t.Context(), dirty)
	require.NoError(t, src.current().err)
	require.Len(t, src.current().backends, 3)
}

func TestPolledSourceShrinkConfirmationResetsOnRecovery(t *testing.T) {
	dirty := make(chan struct{}, 8)
	// A held empty result does not carry over to a later, unrelated empty one.
	src, _ := newShrinkSource(shrinkBackends(3), nil, shrinkBackends(3), nil)
	for range 3 {
		src.poll(t.Context(), dirty)
	}
	src.poll(t.Context(), dirty)
	require.Error(t, src.current().err)
	require.Len(t, src.current().backends, 3)
}
