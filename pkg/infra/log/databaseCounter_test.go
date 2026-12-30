package log

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCountingDatabaseCalls(t *testing.T) {
	ctx := t.Context()

	ctx = IncDBCallCounter(ctx)
	ctx = IncDBCallCounter(ctx)
	ctx = IncDBCallCounter(ctx)

	count := TotalDBCallCount(ctx)
	assert.Equal(t, int64(3), count, "expect counter to increase three times")
}
