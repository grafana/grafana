package router

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLimitedWarnCountsWhatItLeavesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l limitedWarn
		for range 5 {
			l.warn(t.Context(), "failing")
		}
		require.Equal(t, 4, l.suppressed, "one line was written, four were left out")
		time.Sleep(limitedWarnInterval)
		l.warn(t.Context(), "failing")
		require.Zero(t, l.suppressed, "the next line reports the count and starts over")
	})
}
