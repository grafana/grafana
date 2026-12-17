package resource

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/snowflake"
	"github.com/stretchr/testify/require"
)

func requireGeneratedResourceVersion(t *testing.T, g *snowflakeResourceVersionGenerator) int64 {
	t.Helper()
	return requireGeneratedAfter(t, g, 0).rv
}

func requireGeneratedAfter(t *testing.T, g *snowflakeResourceVersionGenerator, after int64) generatedResourceVersion {
	t.Helper()
	generated, err := g.Generate(after)
	require.NoError(t, err)
	require.Greater(t, generated.rv, after)
	return generated
}

func requireResourceVersionFailure(t *testing.T, g *snowflakeResourceVersionGenerator, reason string) {
	t.Helper()
	generated, err := g.Generate(0)
	require.Zero(t, generated)
	var failure *resourceVersionGenerationError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, reason, failure.reason)
}

func TestProcessResourceVersionGeneratorNodeID(t *testing.T) {
	g := processResourceVersions
	require.GreaterOrEqual(t, g.node, int64(0))
	require.Less(t, g.node, int64(1<<resourceVersionNodeBits))
}

func TestResourceVersionGeneratorWallTime(t *testing.T) {
	now := time.Now()
	g := newResourceVersionGenerator(42, func() time.Time { return now })
	first := requireGeneratedResourceVersion(t, g)
	require.Equal(t, now.UnixMilli(), snowflake.ID(first).Time())
	require.EqualValues(t, 42, snowflake.ID(first).Node())
	require.Zero(t, snowflake.ID(first).Step())
	previous := first
	for range 100 {
		rv := requireGeneratedResourceVersion(t, g)
		require.Greater(t, rv, previous)
		require.Equal(t, now.UnixMilli(), snowflake.ID(rv).Time())
		previous = rv
	}
	now = now.Add(38 * time.Second)
	jumped := requireGeneratedResourceVersion(t, g)
	require.EqualValues(t, 38000, snowflake.ID(jumped).Time()-snowflake.ID(first).Time())
	require.Greater(t, jumped, previous)
	require.Zero(t, snowflake.ID(jumped).Step())
}

func TestResourceVersionGeneratorClockRegression(t *testing.T) {
	now := time.Now()
	g := newResourceVersionGenerator(1, func() time.Time { return now })
	first := requireGeneratedResourceVersion(t, g)
	now = now.Add(-38 * time.Second)

	// The versions continue from the last emitted timestamp instead of failing.
	second := requireGeneratedAfter(t, g, 0)
	require.Equal(t, first+1, second.rv)
	require.Equal(t, 38*time.Second, second.regression)
	third := requireGeneratedAfter(t, g, 0)
	require.Equal(t, first+2, third.rv)

	now = now.Add(38*time.Second + time.Millisecond)
	caughtUp := requireGeneratedAfter(t, g, 0)
	require.Zero(t, caughtUp.regression)
	require.Equal(t, now.UnixMilli(), snowflake.ID(caughtUp.rv).Time())
	require.Zero(t, snowflake.ID(caughtUp.rv).Step())
}

func TestResourceVersionGeneratorSequenceExhaustion(t *testing.T) {
	now := time.Now()
	g := newResourceVersionGenerator(1, func() time.Time { return now })
	var previous int64
	for range 4096 {
		rv := requireGeneratedResourceVersion(t, g)
		require.Greater(t, rv, previous)
		previous = rv
	}
	require.EqualValues(t, 4095, snowflake.ID(previous).Step())

	// The next millisecond is taken without waiting for the clock to reach it.
	rv := requireGeneratedResourceVersion(t, g)
	require.Greater(t, rv, previous)
	require.Equal(t, now.UnixMilli()+1, snowflake.ID(rv).Time())
	require.Zero(t, snowflake.ID(rv).Step())
}

func TestResourceVersionGeneratorFollowsAfter(t *testing.T) {
	now := time.Now()
	ahead := now.Add(5 * time.Second)
	for _, tc := range []struct {
		name       string
		afterNode  int64
		afterTime  time.Time
		wantTime   time.Time
		wantBumped bool
	}{
		{name: "clock ahead of after", afterNode: 43, afterTime: now.Add(-time.Second), wantTime: now},
		{name: "after ahead of the clock from a lower node", afterNode: 41, afterTime: ahead, wantTime: ahead, wantBumped: true},
		{name: "after ahead of the clock from a higher node", afterNode: 43, afterTime: ahead, wantTime: ahead.Add(time.Millisecond), wantBumped: true},
		{name: "after ahead of the clock from the same node", afterNode: 42, afterTime: ahead, wantTime: ahead, wantBumped: true},
		{name: "same millisecond from a higher node", afterNode: 43, afterTime: now, wantTime: now.Add(time.Millisecond), wantBumped: true},
		{name: "same millisecond from a lower node", afterNode: 41, afterTime: now, wantTime: now},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := newResourceVersionGenerator(tc.afterNode, func() time.Time { return tc.afterTime })
			for range 3 {
				requireGeneratedResourceVersion(t, other)
			}
			after := requireGeneratedResourceVersion(t, other)

			g := newResourceVersionGenerator(42, func() time.Time { return now })
			generated := requireGeneratedAfter(t, g, after)
			require.Equal(t, tc.wantBumped, generated.bumped)
			require.Equal(t, tc.wantTime.UnixMilli(), snowflake.ID(generated.rv).Time())
			require.EqualValues(t, 42, snowflake.ID(generated.rv).Node(), "a raised version keeps this node's bits")

			// Later versions keep increasing from the raised one.
			require.Greater(t, requireGeneratedResourceVersion(t, g), generated.rv)
		})
	}
}

func TestResourceVersionGeneratorFollowsAfterAtSequenceCapacity(t *testing.T) {
	now := time.Now()
	after := (now.UnixMilli()-resourceVersionEpoch)<<resourceVersionTimestampShift | 42<<resourceVersionSequenceBits | resourceVersionMaxSequence
	g := newResourceVersionGenerator(42, func() time.Time { return now })
	generated := requireGeneratedAfter(t, g, after)
	require.Equal(t, now.UnixMilli()+1, snowflake.ID(generated.rv).Time())
	require.Zero(t, snowflake.ID(generated.rv).Step())
}

func TestResourceVersionGeneratorTimestampRange(t *testing.T) {
	for _, millis := range []int64{snowflake.Epoch - 1, snowflake.Epoch + resourceVersionMaxTimestamp + 1} {
		t.Run(time.UnixMilli(millis).String(), func(t *testing.T) {
			now := time.UnixMilli(millis)
			g := newResourceVersionGenerator(1023, func() time.Time { return now })
			requireResourceVersionFailure(t, g, resourceVersionTimestampOutOfRange)
			require.Zero(t, g.lastMillis)
			require.Zero(t, g.sequence)
		})
	}
	for _, millis := range []int64{snowflake.Epoch, snowflake.Epoch + resourceVersionMaxTimestamp} {
		now := time.UnixMilli(millis)
		g := newResourceVersionGenerator(1023, func() time.Time { return now })
		rv := requireGeneratedResourceVersion(t, g)
		require.Greater(t, rv, int64(0))
		require.Equal(t, millis, snowflake.ID(rv).Time())
	}
}

func TestResourceVersionGeneratorConcurrent(t *testing.T) {
	now := time.Now()
	g := newResourceVersionGenerator(1, func() time.Time { return now })
	const workers, perWorker = 32, 256
	ids := make([]int64, workers*perWorker)
	errs := make([]error, workers*perWorker)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := range perWorker {
				index := worker*perWorker + i
				var generated generatedResourceVersion
				generated, errs[index] = g.Generate(0)
				ids[index] = generated.rv
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	slices.Sort(ids)
	for i, rv := range ids {
		require.Equal(t, now.UnixMilli()+int64(i/4096), snowflake.ID(rv).Time())
		require.EqualValues(t, i%4096, snowflake.ID(rv).Step())
		if i > 0 {
			require.Greater(t, rv, ids[i-1])
		}
	}
}

func TestResourceVersionTimestampCompatibility(t *testing.T) {
	require.Equal(t, snowflake.Epoch, resourceVersionEpoch)
	require.EqualValues(t, snowflake.NodeBits, resourceVersionNodeBits)
	require.EqualValues(t, snowflake.StepBits, resourceVersionSequenceBits)
	for _, rv := range []int64{0, 1, -1, 1<<63 - 1, -1 << 63, snowflakeFromTime(time.Now())} {
		require.Equal(t, snowflake.ID(rv).Time(), snowflakeTimestampMillis(rv))
	}
}

func TestResourceVersionGeneratorCompatibility(t *testing.T) {
	old, err := snowflake.NewNode(42)
	require.NoError(t, err)
	oldRV := old.Generate().Int64()
	now := time.UnixMilli(snowflake.ID(oldRV).Time())
	g := newResourceVersionGenerator(42, func() time.Time { return now })
	g.sequence = snowflake.ID(oldRV).Step()
	g.lastMillis = now.UnixMilli()
	newRV := requireGeneratedResourceVersion(t, g)
	require.Equal(t, oldRV+1, newRV)
	now = now.Add(38 * time.Second)
	laterRV := requireGeneratedResourceVersion(t, g)
	ids := []int64{laterRV, newRV, oldRV}
	slices.Sort(ids)
	require.Equal(t, []int64{oldRV, newRV, laterRV}, ids)
	require.Equal(t, snowflake.ID(oldRV).Time(), snowflake.ID(newRV).Time())
	require.Equal(t, now.UnixMilli(), snowflake.ID(laterRV).Time())
}
