package resource

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// The epoch and bit layout are persisted, so changing them would invalidate existing RVs.
	resourceVersionEpoch          = int64(1288834974657)
	resourceVersionNodeBits       = 10
	resourceVersionSequenceBits   = 12
	resourceVersionTimestampShift = resourceVersionNodeBits + resourceVersionSequenceBits
	resourceVersionMaxTimestamp   = int64(1<<41 - 1)
	resourceVersionMaxSequence    = int64(1<<resourceVersionSequenceBits - 1)
	resourceVersionNodeMask       = int64(1<<resourceVersionNodeBits - 1)

	resourceVersionTimestampOutOfRange = "timestamp_out_of_range"
)

type resourceVersionGenerationError struct {
	reason        string
	currentMillis int64
	lastMillis    int64
}

func (e *resourceVersionGenerationError) Error() string {
	return fmt.Sprintf("resource version generation failed: %s (current time %d, last emitted time %d)", e.reason, e.currentMillis, e.lastMillis)
}

// generatedResourceVersion describes how a resource version relates to the
// wall clock it was generated with.
type generatedResourceVersion struct {
	rv int64
	// regression is how far the wall clock was behind the last version this
	// process emitted.
	regression time.Duration
	// bumped reports the version was raised above the clock to follow the
	// version it had to exceed.
	bumped bool
}

// snowflakeResourceVersionGenerator issues Snowflake IDs that keep increasing
// whatever the wall clock does. A clock that moves backwards, or a millisecond
// that runs out of sequence numbers, continues from the last emitted
// timestamp, which the clock then catches up with.
type snowflakeResourceVersionGenerator struct {
	mu         sync.Mutex
	now        func() time.Time
	node       int64
	lastMillis int64
	sequence   int64
}

func newResourceVersionGenerator(node int64, now func() time.Time) *snowflakeResourceVersionGenerator {
	return &snowflakeResourceVersionGenerator{node: node, now: now}
}

// Share the node and sequence across backends so instances in one process cannot
// issue the same resource version.
var processResourceVersions = func() *snowflakeResourceVersionGenerator {
	var nodeBytes [2]byte
	if _, err := rand.Read(nodeBytes[:]); err != nil {
		panic(fmt.Errorf("failed to generate resource version node ID: %w", err))
	}
	node := int64(binary.BigEndian.Uint16(nodeBytes[:])) & resourceVersionNodeMask
	return newResourceVersionGenerator(node, time.Now)
}()

// Generate returns a version greater than every one it returned before and
// than after, which may be zero. Keeping this process's node bits keeps the
// version unique even when it is raised to follow after.
func (g *snowflakeResourceVersionGenerator) Generate(after int64) (generatedResourceVersion, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	// UnixMilli deliberately discards the monotonic component: persisted RVs
	// track wall time when the clock allows it.
	now := g.now().UnixMilli()
	if now < resourceVersionEpoch || now > resourceVersionEpoch+resourceVersionMaxTimestamp {
		return generatedResourceVersion{}, &resourceVersionGenerationError{reason: resourceVersionTimestampOutOfRange, currentMillis: now, lastMillis: g.lastMillis}
	}

	var generated generatedResourceVersion
	millis, sequence := now, int64(0)
	if millis <= g.lastMillis {
		generated.regression = time.Duration(g.lastMillis-now) * time.Millisecond
		millis, sequence = g.lastMillis, g.sequence+1
	}

	if afterMillis := snowflakeTimestampMillis(after); after > 0 && millis <= afterMillis {
		afterNode := (after >> resourceVersionSequenceBits) & resourceVersionNodeMask
		afterSequence := after & resourceVersionMaxSequence
		if millis < afterMillis {
			millis, sequence = afterMillis, 0
			generated.bumped = true
		}
		// In after's millisecond, a higher node sorts after it with any
		// sequence, the same node needs a higher sequence, and a lower node
		// needs the next millisecond.
		switch {
		case g.node < afterNode:
			millis, sequence = afterMillis+1, 0
			generated.bumped = true
		case g.node == afterNode && sequence <= afterSequence:
			sequence = afterSequence + 1
			generated.bumped = true
		}
	}

	if sequence > resourceVersionMaxSequence {
		millis, sequence = millis+1, 0
	}
	if millis > resourceVersionEpoch+resourceVersionMaxTimestamp {
		return generatedResourceVersion{}, &resourceVersionGenerationError{reason: resourceVersionTimestampOutOfRange, currentMillis: now, lastMillis: g.lastMillis}
	}

	g.lastMillis, g.sequence = millis, sequence
	generated.rv = (millis-resourceVersionEpoch)<<resourceVersionTimestampShift | g.node<<resourceVersionSequenceBits | sequence
	return generated, nil
}

func snowflakeTimestampMillis(rv int64) int64 {
	return (rv >> resourceVersionTimestampShift) + resourceVersionEpoch
}

// generateResourceVersion returns a version greater than after, which is the
// object's latest revision for a write and zero otherwise. Versions only have
// to be ordered per object, so a version that would fall behind after, because
// this host's clock is behind the one that wrote it, is raised past it rather
// than waiting for the clock.
func (k *kvStorageBackend) generateResourceVersion(after int64) (generatedResourceVersion, error) {
	generated, err := k.resourceVersions.Generate(after)
	if err != nil {
		var failure *resourceVersionGenerationError
		if errors.As(err, &failure) {
			k.metrics.ResourceVersionGenerationFailures.WithLabelValues(failure.reason).Inc()
		}
		return generatedResourceVersion{}, err
	}
	k.metrics.ResourceVersionClockRegression.Set(generated.regression.Seconds())
	return generated, nil
}
