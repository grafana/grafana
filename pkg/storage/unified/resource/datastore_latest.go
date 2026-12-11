package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	kvpkg "github.com/grafana/grafana/pkg/storage/unified/resource/kv"
)

// maxLatestSaveAttempts bounds how often Save retries when a concurrent write
// moves the object's latest key between its read and its batch.
const maxLatestSaveAttempts = 5

// errLatestChanged reports that an object's latest key no longer holds the
// state a write was based on.
var errLatestChanged = errors.New("resource was modified concurrently")

// latestRecord is the value of an object's latest key: the revision every read
// of the current object resolves to. A deleted object keeps its tombstone
// until garbage collection purges it, so a recreated object still sorts after
// its previous incarnation.
type latestRecord struct {
	ResourceVersion int64      `json:"rv"`
	Action          DataAction `json:"action"`
	Folder          string     `json:"folder,omitempty"`
}

func newLatestRecord(key DataKey) latestRecord {
	return latestRecord{ResourceVersion: key.ResourceVersion, Action: key.Action, Folder: key.Folder}
}

// latestState is an object's latest record together with the bytes it was read
// as, which a compare-and-swap must match exactly.
type latestState struct {
	record latestRecord
	raw    []byte
}

// dataKey returns the history key the record points at.
func (s latestState) dataKey(key GetRequestKey) DataKey {
	return DataKey{
		Group:           key.Group,
		Resource:        key.Resource,
		Namespace:       key.Namespace,
		Name:            key.Name,
		ResourceVersion: s.record.ResourceVersion,
		Action:          s.record.Action,
		Folder:          s.record.Folder,
	}
}

func latestKey(key GetRequestKey) string {
	return kvpkg.DataLatestPrefix + strings.TrimSuffix(key.Prefix(), "/")
}

func latestListPrefix(key ListRequestKey) string {
	return kvpkg.DataLatestPrefix + key.Prefix()
}

func getRequestKey(key DataKey) GetRequestKey {
	return GetRequestKey{Group: key.Group, Resource: key.Resource, Namespace: key.Namespace, Name: key.Name}
}

// getLatest reads an object's latest key, returning ErrNotFound if it has none.
func (d *dataStore) getLatest(ctx context.Context, key GetRequestKey) (latestState, error) {
	if err := key.Validate(); err != nil {
		return latestState{}, fmt.Errorf("invalid get request key: %w", err)
	}

	reader, err := d.kv.Get(ctx, dataSection, latestKey(key))
	if err != nil {
		return latestState{}, err
	}
	raw, err := kvpkg.ReadAllAndClose(reader)
	if err != nil {
		return latestState{}, fmt.Errorf("reading latest key: %w", err)
	}
	var record latestRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return latestState{}, fmt.Errorf("decoding latest key %s: %w", latestKey(key), err)
	}
	return latestState{record: record, raw: raw}, nil
}

// latestOp returns the operation moving an object's latest key from expected,
// nil for an object without one, to record.
func latestOp(key GetRequestKey, expected *latestState, record latestRecord) (kvpkg.BatchOp, error) {
	value, err := json.Marshal(record)
	if err != nil {
		return kvpkg.BatchOp{}, err
	}
	if expected == nil {
		return kvpkg.BatchOp{Mode: kvpkg.BatchOpCreate, Key: latestKey(key), Value: value}, nil
	}
	return kvpkg.BatchOp{Mode: kvpkg.BatchOpCompareAndSwap, Key: latestKey(key), Expected: expected.raw, Value: value}, nil
}

// isLatestConflict reports whether err failed the latest key operation at the
// start of a batch because the key changed after it was read.
func isLatestConflict(err error) bool {
	var batchErr *kvpkg.BatchError
	if !errors.As(err, &batchErr) || batchErr.Index != 0 {
		return false
	}
	return errors.Is(err, kvpkg.ErrKeyAlreadyExists) ||
		errors.Is(err, kvpkg.ErrCompareAndSwapFailed) ||
		errors.Is(err, kvpkg.ErrNotFound)
}

// write appends a revision and moves its object's latest key to it atomically.
// expected is the latest state the revision was based on, nil if the object
// had none. Writes based on the same state are fenced: all but one fail with
// errLatestChanged, whatever their timing or the leases they hold.
func (d *dataStore) write(ctx context.Context, key DataKey, value []byte, expected *latestState) error {
	if err := validateDataKey(key); err != nil {
		return fmt.Errorf("invalid data key: %w", err)
	}

	ctx, span := tracer.Start(ctx, "resource.dataStore.write")
	defer span.End()

	op, err := latestOp(getRequestKey(key), expected, newLatestRecord(key))
	if err != nil {
		return err
	}
	// The latest key goes first so concurrent writers of the object queue on
	// it, and the losers fail before touching history.
	err = d.kv.Batch(ctx, dataSection, []kvpkg.BatchOp{
		op,
		{Mode: kvpkg.BatchOpCreate, Key: key.String(), Value: value},
	})
	if isLatestConflict(err) {
		return fmt.Errorf("%w: %w", errLatestChanged, err)
	}
	return err
}

// Save stores a revision, replacing any value at its key, and moves its
// object's latest key to it unless the object already has a newer revision.
// Unlike write it is not fenced against concurrent writers, which it retries.
func (d *dataStore) Save(ctx context.Context, key DataKey, value io.Reader) error {
	if err := validateDataKey(key); err != nil {
		return fmt.Errorf("invalid data key: %w", err)
	}

	ctx, span := tracer.Start(ctx, "resource.dataStore.Save")
	defer span.End()

	data, err := io.ReadAll(value)
	if err != nil {
		return err
	}

	getKey := getRequestKey(key)
	record := newLatestRecord(key)
	for range maxLatestSaveAttempts {
		var expected *latestState
		state, err := d.getLatest(ctx, getKey)
		switch {
		case errors.Is(err, ErrNotFound):
		case err != nil:
			return err
		default:
			expected = &state
		}

		var ops []kvpkg.BatchOp
		if expected == nil || (key.ResourceVersion >= expected.record.ResourceVersion && record != expected.record) {
			op, err := latestOp(getKey, expected, record)
			if err != nil {
				return err
			}
			ops = append(ops, op)
		}
		ops = append(ops, kvpkg.BatchOp{Mode: kvpkg.BatchOpPut, Key: key.String(), Value: data})

		err = d.kv.Batch(ctx, dataSection, ops)
		if len(ops) > 1 && isLatestConflict(err) {
			continue
		}
		return err
	}
	return errLatestChanged
}

// deleteLatestIf removes an object's latest key when match accepts its record.
// It leaves a key that changes concurrently, since the object has moved on.
func (d *dataStore) deleteLatestIf(ctx context.Context, key GetRequestKey, match func(latestRecord) bool) error {
	state, err := d.getLatest(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !match(state.record) {
		return nil
	}

	// A swap to the same value guards the delete.
	err = d.kv.Batch(ctx, dataSection, []kvpkg.BatchOp{
		{Mode: kvpkg.BatchOpCompareAndSwap, Key: latestKey(key), Expected: state.raw, Value: state.raw},
		{Mode: kvpkg.BatchOpDelete, Key: latestKey(key)},
	})
	if isLatestConflict(err) {
		return nil
	}
	return err
}

// deleteLatestKeys removes the latest keys of every object under key, returning
// how many it found. With dryRun set it only counts them.
func (d *dataStore) deleteLatestKeys(ctx context.Context, key ListRequestKey, dryRun bool) (int, error) {
	prefix := latestListPrefix(key)
	var keys []string
	for k, err := range pagedKeys(ctx, d.kv, dataSection, ListOptions{
		StartKey: prefix,
		EndKey:   PrefixRangeEnd(prefix),
		Sort:     SortOrderAsc,
	}, keyPageSize) {
		if err != nil {
			return 0, err
		}
		keys = append(keys, k)
	}
	if dryRun {
		return len(keys), nil
	}
	for batch := range slices.Chunk(keys, dataBatchSize) {
		if err := d.kv.BatchDelete(ctx, dataSection, batch); err != nil {
			return 0, err
		}
	}
	return len(keys), nil
}
