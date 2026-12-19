package test

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anishathalye/porcupine"
	"pgregory.net/rapid"

	kvpkg "github.com/grafana/grafana/pkg/storage/unified/resource/kv"
)

const (
	// A pool smaller than the sequential test's makes clients collide often.
	concurrentPoolSize = 4
	concurrentClients  = 3
	// Each overlapping operation multiplies the orders the checker may need to
	// try, so programs stay short.
	concurrentMaxOps   = 12
	concurrentMaxBatch = 6
	// The search is NP-complete. A timeout fails the example rather than
	// passing it, so a history too large to check is noticed.
	concurrentCheckTimeout = 30 * time.Second
)

// valueRef names the write that produced a value. The zero value means the
// key is absent.
type valueRef struct {
	client, seq int32
}

func (r valueRef) String() string {
	if r == (valueRef{}) {
		return "absent"
	}
	return fmt.Sprintf("c%d.%d", r.client, r.seq)
}

// concurrentValue is a unique value. Its bytes start with its ref, so a read
// identifies the write it observed, and the rest follows propertyValue's
// pattern, so a value mixing parts of two writes fails the comparison.
type concurrentValue struct {
	ref valueRef
	propertyValue
}

func (v concurrentValue) header() string {
	return v.ref.String() + "|"
}

func (v concurrentValue) bytes() []byte {
	header := v.header()
	body := propertyValue{size: max(v.size, len(header)) - len(header), fill: v.fill}
	return append([]byte(header), body.bytes()...)
}

type concurrentBatchOp struct {
	mode  kvpkg.BatchOpMode
	key   int
	value concurrentValue
	// A compare and swap expects the value its client last saw at the key,
	// which other clients may have replaced since. With no value seen, it
	// expects fallback, which no client writes, so the swap must fail.
	// expected is resolved when the batch runs. A guarded swap writes the
	// expected value back, so with the delete that follows it, it deletes
	// the key only if it still holds that value.
	expected valueRef
	fallback concurrentValue
	guarded  bool
	// survivors are the values that overlapping writes put at a delete's
	// key. See markLooseDeletes.
	survivors []valueRef
}

// concurrentOp is one KV call. Keys are indexes into the example's pool, and
// list bounds are pool keys without the example's prefix. BatchDelete is
// recorded as one delete per key because the contract does not promise that
// it is atomic. Keys and BatchGet are expected to read a single snapshot.
type concurrentOp struct {
	kind    string
	section string
	key     int
	value   concurrentValue
	keys    []int
	list    kvpkg.ListOptions
	batch   []concurrentBatchOp
	// survivors are the values that overlapping writes put at a delete's
	// key. See markLooseDeletes.
	survivors []valueRef
}

type keyRef struct {
	key int
	ref valueRef
}

// concurrentResult is what a call returned. An unknown result means the call
// failed in a way the contract doesn't describe, so it may or may not have
// taken effect.
type concurrentResult struct {
	unknown bool
	err     string
	// get
	found valueRef
	// keys: the pool indexes returned, in order.
	listed []int
	// batchGet: the pairs returned, in order.
	pairs []keyRef
	// batch: the index and sentinel of the rejected operation, or -1.
	batchIndex int
	batchErr   error
}

// concurrentState holds the ref stored at each pool key of one section.
type concurrentState [concurrentPoolSize]valueRef

// RunKVConcurrentPropertyTest runs several generated client programs at the
// same time against the same small key pool. Each client records when every
// call started and returned and what it returned. porcupine then searches for
// a single order of all calls that respects real time and that the sequential
// model accepts. If none exists, the store returned results that no
// linearizable store could have, such as a lost write, a value mixing two
// writes, a partially applied batch, or a wrong error.
//
// Keys and BatchGet must each observe a single point in that order, and so
// must each batch, which takes effect entirely or not at all. The one
// exception is that a delete may leave in place a value that an overlapping
// write put at its key. At read committed, SQL databases don't lock a row a delete
// finds missing, so a concurrent insert can survive the delete even though no
// order of the two calls explains it.
//
// Calls that fail with errors outside the contract are treated as possibly
// applied.
func RunKVConcurrentPropertyTest(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	runTestKVConcurrentProperties(t, kv, cmp.Or(nsPrefix, "kvtest"))
}

func runTestKVConcurrentProperties(t *testing.T, kv kvpkg.KV, nsPrefix string) {
	// The model starts from an empty keyspace, and callers often pass a fixed
	// prefix, so each run gets a unique one in case a persistent store still
	// holds keys from an earlier run.
	nsPrefix += "-concurrent-property-" + GenerateRandomKVPrefix()
	example := 0
	reporter := &concurrentReporter{t: t}
	var stats concurrentStats
	rapid.Check(t, func(rt *rapid.T) {
		example++
		prefix := fmt.Sprintf("%s/%d/", nsPrefix, example)
		pool := rapid.Permutation(drawPropertyPool(rt)).Draw(rt, "pool")[:concurrentPoolSize]
		programs := make([][]concurrentOp, concurrentClients)
		for c := range programs {
			programs[c] = drawConcurrentProgram(rt, pool, int32(c+1))
		}
		history, violations := runConcurrentExample(rt, kv, prefix, pool, programs)
		stats.add(history)
		checkConcurrentHistory(rt, reporter, pool, history, violations)
	})
	// A backend that serializes clients or fails most calls would pass while
	// checking little, so report how much concurrency the run produced.
	t.Logf("%d calls, %d overlapped a call from another client, %d had unknown results; "+
		"of %d batches with a compare and swap, %d applied and %d failed a comparison",
		stats.calls, stats.overlapping, stats.unknown, stats.swaps, stats.swapsApplied, stats.swapsFailed)
}

type concurrentStats struct {
	calls, overlapping, unknown      int
	swaps, swapsApplied, swapsFailed int
}

func (s *concurrentStats) add(history []porcupine.Operation) {
	for i, a := range history {
		s.calls++
		out := a.Output.(concurrentResult)
		if out.unknown {
			s.unknown++
		}
		if in := a.Input.(concurrentOp); slices.ContainsFunc(in.batch, func(b concurrentBatchOp) bool { return b.mode == kvpkg.BatchOpCompareAndSwap }) {
			s.swaps++
			switch {
			case out.unknown:
			case out.batchIndex < 0:
				s.swapsApplied++
			case errors.Is(out.batchErr, kvpkg.ErrCompareAndSwapFailed):
				s.swapsFailed++
			}
		}
		for j, b := range history {
			if i != j && a.ClientId != b.ClientId && a.Call < b.Return && b.Call < a.Return {
				s.overlapping++
				break
			}
		}
	}
}

func drawConcurrentProgram(t *rapid.T, pool []string, client int32) []concurrentOp {
	valueSize := propertyValueSize()
	key := rapid.IntRange(0, concurrentPoolSize-1)
	section := rapid.SampledFrom(propertySections)
	var seq, fallbackSeq int32
	nextValue := func(t *rapid.T) concurrentValue {
		seq++
		return concurrentValue{ref: valueRef{client: client, seq: seq}, propertyValue: drawPropertyValue(t, valueSize)}
	}
	// Fallback refs have negative sequence numbers so they never name a write.
	nextFallback := func(t *rapid.T) concurrentValue {
		fallbackSeq--
		return concurrentValue{ref: valueRef{client: client, seq: fallbackSeq}, propertyValue: drawPropertyValue(t, valueSize)}
	}
	command := rapid.Custom(func(t *rapid.T) []concurrentOp {
		kind := rapid.SampledFrom([]string{"save", "delete", "get", "keys", "batchGet", "batchDelete", "batch", "swap"}).Draw(t, "kind")
		op := concurrentOp{kind: kind, section: section.Draw(t, "section")}
		switch kind {
		case "save":
			op.key = key.Draw(t, "key")
			op.value = nextValue(t)
		case "delete", "get":
			op.key = key.Draw(t, "key")
		case "keys":
			// -1 selects the edge of the example's prefix.
			bound := rapid.IntRange(-1, concurrentPoolSize-1)
			op.list = kvpkg.ListOptions{
				Sort:  rapid.SampledFrom([]kvpkg.SortOrder{kvpkg.SortOrderAsc, kvpkg.SortOrderDesc}).Draw(t, "sort"),
				Limit: int64(rapid.SampledFrom([]int{0, 1, 2, concurrentPoolSize + 1}).Draw(t, "limit")),
			}
			if b := bound.Draw(t, "start"); b >= 0 {
				op.list.StartKey = pool[b]
			}
			if b := bound.Draw(t, "end"); b >= 0 {
				op.list.EndKey = pool[b]
			}
		case "batchGet", "batchDelete":
			op.keys = rapid.SliceOfN(key, 0, concurrentPoolSize+2).Draw(t, "keys")
		case "batch", "swap":
			// The mode after the last one stands for a guarded delete. A swap
			// is a batch of one compare and swap or guarded delete: in longer
			// batches an earlier operation often fails before the comparison.
			guardedDelete := int(kvpkg.BatchOpCompareAndSwap) + 1
			n, minMode := rapid.IntRange(0, concurrentMaxBatch).Draw(t, "batchLen"), int(kvpkg.BatchOpPut)
			if kind == "swap" {
				op.kind, n, minMode = "batch", 1, int(kvpkg.BatchOpCompareAndSwap)
			}
			swapKey := key.Draw(t, "key")
			for range n {
				mode := rapid.IntRange(minMode, guardedDelete).Draw(t, "mode")
				b := concurrentBatchOp{mode: kvpkg.BatchOpMode(mode), key: key.Draw(t, "key")}
				if kind == "swap" {
					b.key = swapKey
				}
				switch {
				case mode == guardedDelete:
					b.mode, b.guarded, b.fallback = kvpkg.BatchOpCompareAndSwap, true, nextFallback(t)
					op.batch = append(op.batch, b, concurrentBatchOp{mode: kvpkg.BatchOpDelete, key: b.key})
					continue
				case b.mode == kvpkg.BatchOpCompareAndSwap:
					b.value, b.fallback = nextValue(t), nextFallback(t)
				case b.mode != kvpkg.BatchOpDelete:
					b.value = nextValue(t)
				}
				op.batch = append(op.batch, b)
			}
			if kind == "swap" {
				// Read first, as a caller of compare and swap would, so the
				// swap usually expects a value that was current just before.
				return []concurrentOp{{kind: "get", section: op.section, key: swapKey}, op}
			}
		}
		return []concurrentOp{op}
	})
	var ops []concurrentOp
	for _, commands := range rapid.SliceOfN(command, 1, concurrentMaxOps).Draw(t, "commands") {
		ops = append(ops, commands...)
	}
	return ops
}

// runConcurrentExample runs each program in its own goroutine and returns the
// recorded history. Reads whose bytes match no write are returned as
// violations, since no order of calls can explain them.
func runConcurrentExample(t *rapid.T, kv kvpkg.KV, prefix string, pool []string, programs [][]concurrentOp) ([]porcupine.Operation, []string) {
	ctx := t.Context()
	written := make(map[valueRef][]byte)
	for _, program := range programs {
		for _, op := range program {
			if op.kind == "save" {
				written[op.value.ref] = op.value.bytes()
			}
			for _, b := range op.batch {
				if b.mode != kvpkg.BatchOpDelete && !b.guarded {
					written[b.value.ref] = b.value.bytes()
				}
				if b.mode == kvpkg.BatchOpCompareAndSwap {
					written[b.fallback.ref] = b.fallback.bytes()
				}
			}
		}
	}

	var (
		mu         sync.Mutex
		history    []porcupine.Operation
		violations []string
		wg         sync.WaitGroup
	)
	start := make(chan struct{})
	epoch := time.Now()
	now := func() int64 { return int64(time.Since(epoch)) }

	for c, program := range programs {
		wg.Go(func() {
			var local []porcupine.Operation
			var last *concurrentResult
			record := func(input concurrentOp, call int64, result concurrentResult) {
				last = &result
				ret := now()
				if result.unknown {
					// The call may take effect at any point after it started,
					// including never, which ordering it last stands for.
					ret = math.MaxInt64
				}
				local = append(local, porcupine.Operation{ClientId: c, Input: input, Call: call, Output: result, Return: ret})
			}
			seen := make(seenValues)
			<-start
			for _, op := range program {
				if op.kind == "batch" {
					op.batch = seen.resolve(op.section, op.batch)
				}
				call := now()
				last = nil
				// A read that returns something no write produced can't be
				// explained by any order, so it is reported directly.
				observe := func(result concurrentResult, violation string) {
					if violation == "" {
						record(op, call, result)
						return
					}
					mu.Lock()
					violations = append(violations, fmt.Sprintf("client %d: %s in %s: %s", c+1, op.kind, op.section, violation))
					mu.Unlock()
				}
				switch op.kind {
				case "get":
					observe(concurrentGet(t, kv, op.section, prefix+pool[op.key], written))
				case "keys":
					observe(concurrentKeys(t, kv, op.section, prefix, pool, op.list))
				case "batchGet":
					observe(concurrentBatchGet(t, kv, op.section, prefix, pool, op.keys, written))
				case "save":
					observe(concurrentSave(kv, t, op.section, prefix+pool[op.key], op.value.bytes()))
				case "delete":
					record(op, call, unknownIf(kv.Delete(ctx, op.section, prefix+pool[op.key])))
				case "batchDelete":
					keys := make([]string, len(op.keys))
					for i, k := range op.keys {
						keys[i] = prefix + pool[k]
					}
					result := unknownIf(kv.BatchDelete(ctx, op.section, keys))
					for _, k := range op.keys {
						record(concurrentOp{kind: "delete", section: op.section, key: k}, call, result)
					}
				case "batch":
					record(op, call, concurrentBatch(kv, t, op.section, prefix, pool, op.batch, written))
				}
				if last != nil {
					seen.update(op, *last)
				}
			}
			mu.Lock()
			history = append(history, local...)
			mu.Unlock()
		})
	}
	close(start)
	wg.Wait()

	// A lost write or a partly applied batch goes unnoticed unless a read
	// observes it, so read the whole pool once all clients are done.
	all := make([]int, concurrentPoolSize)
	for i := range all {
		all[i] = i
	}
	for _, section := range propertySections {
		op := concurrentOp{kind: "batchGet", section: section, keys: all}
		call := now()
		result, violation := concurrentBatchGet(t, kv, section, prefix, pool, all, written)
		if violation != "" {
			violations = append(violations, fmt.Sprintf("final read in %s: %s", section, violation))
			continue
		}
		history = append(history, porcupine.Operation{ClientId: len(programs), Input: op, Call: call, Output: result, Return: now()})
	}
	return history, violations
}

type seenKey struct {
	section string
	key     int
}

// seenValues is what one client last saw at each key: written itself, or
// read with Get or BatchGet. The zero ref means it saw the key absent.
type seenValues map[seenKey]valueRef

// resolve sets the expected value of each compare and swap to what the
// client saw, as updated by the operations before it in the batch.
func (s seenValues) resolve(section string, batch []concurrentBatchOp) []concurrentBatchOp {
	batch = slices.Clone(batch)
	local := maps.Clone(s)
	for i := range batch {
		b := &batch[i]
		k := seenKey{section, b.key}
		if b.mode == kvpkg.BatchOpCompareAndSwap {
			b.expected = b.fallback.ref
			if ref := local[k]; ref != (valueRef{}) {
				b.expected = ref
			}
			if b.guarded {
				b.value = concurrentValue{ref: b.expected}
			}
		}
		if b.mode == kvpkg.BatchOpDelete {
			local[k] = valueRef{}
		} else {
			local[k] = b.value.ref
		}
	}
	return batch
}

// update records what op showed the client. After an unknown result the
// client no longer knows what the keys it wrote hold.
func (s seenValues) update(op concurrentOp, result concurrentResult) {
	set := func(key int, ref valueRef) {
		if result.unknown {
			delete(s, seenKey{op.section, key})
		} else {
			s[seenKey{op.section, key}] = ref
		}
	}
	switch op.kind {
	case "get":
		if !result.unknown {
			set(op.key, result.found)
		}
	case "save":
		set(op.key, op.value.ref)
	case "delete":
		set(op.key, valueRef{})
	case "batchDelete":
		for _, k := range op.keys {
			set(k, valueRef{})
		}
	case "batchGet":
		if result.unknown {
			return
		}
		for _, k := range op.keys {
			s[seenKey{op.section, k}] = valueRef{}
		}
		for _, p := range result.pairs {
			s[seenKey{op.section, p.key}] = p.ref
		}
	case "batch":
		if !result.unknown && result.batchIndex >= 0 {
			return
		}
		for _, b := range op.batch {
			if b.mode == kvpkg.BatchOpDelete {
				set(b.key, valueRef{})
			} else {
				set(b.key, b.value.ref)
			}
		}
	}
}

func unknownIf(err error) concurrentResult {
	if err != nil {
		return concurrentResult{unknown: true, err: err.Error()}
	}
	return concurrentResult{}
}

func concurrentGet(t propertyT, kv kvpkg.KV, section, key string, written map[valueRef][]byte) (concurrentResult, string) {
	reader, err := kv.Get(t.Context(), section, key)
	if errors.Is(err, kvpkg.ErrNotFound) {
		if reader != nil {
			_ = reader.Close()
		}
		return concurrentResult{}, ""
	}
	if err != nil {
		return unknownIf(err), ""
	}
	got, err := kvpkg.ReadAllAndClose(reader)
	if err != nil {
		return unknownIf(err), ""
	}
	ref, violation := decodeConcurrentValue(got, written)
	if violation != "" {
		return concurrentResult{}, fmt.Sprintf("%s: %s", key, violation)
	}
	return concurrentResult{found: ref}, ""
}

// decodeConcurrentValue returns the write a value came from, or a violation
// if the bytes don't match any write exactly.
func decodeConcurrentValue(got []byte, written map[valueRef][]byte) (valueRef, string) {
	header, _, ok := strings.Cut(string(got[:min(len(got), 32)]), "|")
	var ref valueRef
	if !ok {
		return ref, fmt.Sprintf("value of %d bytes has no header", len(got))
	}
	if _, err := fmt.Sscanf(header, "c%d.%d", &ref.client, &ref.seq); err != nil {
		return ref, fmt.Sprintf("value of %d bytes has malformed header %q", len(got), header)
	}
	want, ok := written[ref]
	if !ok {
		return ref, fmt.Sprintf("value names %s, which no client wrote", ref)
	}
	if !slices.Equal(want, got) {
		return ref, fmt.Sprintf("value names %s but differs from it (expected %d bytes, got %d)", ref, len(want), len(got))
	}
	return ref, ""
}

// poolIndex maps a returned key back to the pool. A key outside the pool is
// a violation, since no client wrote it.
func poolIndex(prefix string, pool []string, key string) (int, string) {
	if suffix, ok := strings.CutPrefix(key, prefix); ok {
		if i := slices.Index(pool, suffix); i >= 0 {
			return i, ""
		}
	}
	return -1, fmt.Sprintf("returned key %q, which no client wrote", key)
}

func concurrentKeys(t propertyT, kv kvpkg.KV, section, prefix string, pool []string, opts kvpkg.ListOptions) (concurrentResult, string) {
	opts.StartKey = prefix + opts.StartKey
	if opts.EndKey == "" {
		opts.EndKey = kvpkg.PrefixRangeEnd(prefix)
	} else {
		opts.EndKey = prefix + opts.EndKey
	}
	result := concurrentResult{listed: []int{}}
	for key, err := range kv.Keys(t.Context(), section, opts) {
		if err != nil {
			return unknownIf(err), ""
		}
		i, violation := poolIndex(prefix, pool, key)
		if violation != "" {
			return concurrentResult{}, violation
		}
		result.listed = append(result.listed, i)
	}
	return result, ""
}

func concurrentBatchGet(t propertyT, kv kvpkg.KV, section, prefix string, pool []string, keys []int, written map[valueRef][]byte) (concurrentResult, string) {
	paths := make([]string, len(keys))
	for i, k := range keys {
		paths[i] = prefix + pool[k]
	}
	result := concurrentResult{pairs: []keyRef{}}
	for pair, err := range kv.BatchGet(t.Context(), section, paths) {
		if err != nil {
			return unknownIf(err), ""
		}
		i, violation := poolIndex(prefix, pool, pair.Key)
		if violation != "" {
			_ = pair.Value.Close()
			return concurrentResult{}, violation
		}
		got, err := kvpkg.ReadAllAndClose(pair.Value)
		if err != nil {
			return unknownIf(err), ""
		}
		ref, violation := decodeConcurrentValue(got, written)
		if violation != "" {
			return concurrentResult{}, fmt.Sprintf("%s: %s", pair.Key, violation)
		}
		result.pairs = append(result.pairs, keyRef{key: i, ref: ref})
	}
	return result, ""
}

// expectedKeys lists the pool indexes the model holds in the range, in the
// requested order and up to the limit.
func expectedKeys(pool []string, state concurrentState, opts kvpkg.ListOptions) []int {
	listed := []int{}
	for i, ref := range state {
		if ref != (valueRef{}) && pool[i] >= opts.StartKey && (opts.EndKey == "" || pool[i] < opts.EndKey) {
			listed = append(listed, i)
		}
	}
	slices.SortFunc(listed, func(a, b int) int { return strings.Compare(pool[a], pool[b]) })
	if opts.Sort == kvpkg.SortOrderDesc {
		slices.Reverse(listed)
	}
	if opts.Limit > 0 && opts.Limit < int64(len(listed)) {
		listed = listed[:opts.Limit]
	}
	return listed
}

func expectedPairs(state concurrentState, keys []int) []keyRef {
	pairs := []keyRef{}
	for _, k := range keys {
		if state[k] != (valueRef{}) {
			pairs = append(pairs, keyRef{key: k, ref: state[k]})
		}
	}
	return pairs
}

// concurrentSave returns a violation if the writer accepts fewer bytes than
// it was given without an error, which io.Writer does not allow.
func concurrentSave(kv kvpkg.KV, t propertyT, section, key string, value []byte) (concurrentResult, string) {
	writer, err := kv.Save(t.Context(), section, key)
	if err != nil {
		return unknownIf(err), ""
	}
	n, err := writer.Write(value)
	err = errors.Join(err, writer.Close())
	if n < len(value) && err == nil {
		return concurrentResult{}, fmt.Sprintf("%s: wrote %d of %d bytes without an error", key, n, len(value))
	}
	return unknownIf(err), ""
}

func concurrentBatch(kv kvpkg.KV, t propertyT, section, prefix string, pool []string, batch []concurrentBatchOp, written map[valueRef][]byte) concurrentResult {
	ops := make([]kvpkg.BatchOp, len(batch))
	for i, b := range batch {
		ops[i] = kvpkg.BatchOp{Mode: b.mode, Key: prefix + pool[b.key]}
		if b.mode != kvpkg.BatchOpDelete {
			ops[i].Value = written[b.value.ref]
		}
		if b.mode == kvpkg.BatchOpCompareAndSwap {
			ops[i].Expected = written[b.expected]
		}
	}
	err := kv.Batch(t.Context(), section, ops)
	if err == nil {
		return concurrentResult{batchIndex: -1}
	}
	var batchErr *kvpkg.BatchError
	if errors.As(err, &batchErr) {
		for _, sentinel := range []error{kvpkg.ErrKeyAlreadyExists, kvpkg.ErrNotFound, kvpkg.ErrCompareAndSwapFailed, kvpkg.ErrEmptyValue} {
			if errors.Is(batchErr, sentinel) {
				return concurrentResult{batchIndex: batchErr.Index, batchErr: sentinel, err: err.Error()}
			}
		}
	}
	return unknownIf(err)
}

type batchOutcome struct {
	state concurrentState
	index int
	err   error
}

// applyConcurrentBatch mirrors applyPropertyBatch on refs. It returns every
// possible outcome: the state after the batch, or the original state with
// the index and sentinel of the first rejected operation. There is more than
// one when the batch has deletes that may have no effect. A delete is strict
// once an earlier operation in the batch wrote or compared its key, because
// that operation found or created the row and the batch holds its lock.
func applyConcurrentBatch(state concurrentState, batch []concurrentBatchOp) []batchOutcome {
	var outcomes []batchOutcome
	var apply func(next concurrentState, held [concurrentPoolSize]bool, i int)
	apply = func(next concurrentState, held [concurrentPoolSize]bool, i int) {
		for ; i < len(batch); i++ {
			b := batch[i]
			exists := next[b.key] != valueRef{}
			switch {
			case b.mode == kvpkg.BatchOpCreate && exists:
				outcomes = append(outcomes, batchOutcome{state, i, kvpkg.ErrKeyAlreadyExists})
				return
			case (b.mode == kvpkg.BatchOpUpdate || b.mode == kvpkg.BatchOpCompareAndSwap) && !exists:
				outcomes = append(outcomes, batchOutcome{state, i, kvpkg.ErrNotFound})
				return
			case b.mode == kvpkg.BatchOpCompareAndSwap && next[b.key] != b.expected:
				outcomes = append(outcomes, batchOutcome{state, i, kvpkg.ErrCompareAndSwapFailed})
				return
			case b.mode == kvpkg.BatchOpDelete:
				if slices.Contains(b.survivors, next[b.key]) && !held[b.key] {
					apply(next, held, i+1)
				}
				next[b.key] = valueRef{}
			default:
				next[b.key] = b.value.ref
				held[b.key] = true
			}
		}
		outcomes = append(outcomes, batchOutcome{next, -1, nil})
	}
	apply(state, [concurrentPoolSize]bool{}, 0)
	return outcomes
}

// markLooseDeletes sets the survivors of every delete: the values that calls
// from other clients overlapping it write to the same key in the same
// section. The delete may leave such a value in place, because it found the
// key missing or the row replaced. A value the key held before can't
// survive, since the delete found and locked its row. A batch that was
// rejected wrote nothing, so it doesn't count, and a value a batch overwrites
// or deletes before it commits is never visible, so it can't survive either.
func markLooseDeletes(history []porcupine.Operation) []porcupine.Operation {
	type write struct {
		client    int
		call, ret int64
		section   string
		key       int
		ref       valueRef
	}
	var writes []write
	for _, op := range history {
		in := op.Input.(concurrentOp)
		if in.kind == "save" {
			writes = append(writes, write{op.ClientId, op.Call, op.Return, in.section, in.key, in.value.ref})
		}
		if out := op.Output.(concurrentResult); !out.unknown && out.batchIndex >= 0 {
			continue
		}
		// Other clients only see the value a batch leaves at each key when it
		// commits, so only the last operation on each key counts.
		last := make(map[int]concurrentBatchOp)
		for _, b := range in.batch {
			last[b.key] = b
		}
		for key, b := range last {
			if b.mode != kvpkg.BatchOpDelete {
				writes = append(writes, write{op.ClientId, op.Call, op.Return, in.section, key, b.value.ref})
			}
		}
	}
	survivors := func(op porcupine.Operation, section string, key int) []valueRef {
		var refs []valueRef
		for _, w := range writes {
			if w.client != op.ClientId && w.section == section && w.key == key && w.call < op.Return && op.Call < w.ret {
				refs = append(refs, w.ref)
			}
		}
		return refs
	}
	history = slices.Clone(history)
	for i, op := range history {
		in := op.Input.(concurrentOp)
		switch in.kind {
		case "delete":
			in.survivors = survivors(op, in.section, in.key)
		case "batch":
			in.batch = slices.Clone(in.batch)
			for j, b := range in.batch {
				if b.mode == kvpkg.BatchOpDelete {
					in.batch[j].survivors = survivors(op, in.section, b.key)
				}
			}
		}
		history[i].Input = in
	}
	return history
}

func concurrentModel(pool []string) porcupine.Model {
	model := porcupine.NondeterministicModel{
		// Sections are independent, so each is checked on its own.
		Partition: func(history []porcupine.Operation) [][]porcupine.Operation {
			bySection := make(map[string][]porcupine.Operation)
			for _, op := range history {
				section := op.Input.(concurrentOp).section
				bySection[section] = append(bySection[section], op)
			}
			partitions := make([][]porcupine.Operation, 0, len(bySection))
			for _, section := range propertySections {
				if ops := bySection[section]; len(ops) > 0 {
					partitions = append(partitions, ops)
				}
			}
			return partitions
		},
		Init: func() []any { return []any{concurrentState{}} },
		Step: func(state, input, output any) []any {
			s := state.(concurrentState)
			in := input.(concurrentOp)
			out := output.(concurrentResult)
			ifOK := func(ok bool) []any {
				if ok {
					return []any{s}
				}
				return nil
			}
			switch in.kind {
			case "get":
				return ifOK(out.unknown || s[in.key] == out.found)
			case "keys":
				return ifOK(out.unknown || slices.Equal(expectedKeys(pool, s, in.list), out.listed))
			case "batchGet":
				return ifOK(out.unknown || slices.Equal(expectedPairs(s, in.keys), out.pairs))
			case "save":
				s[in.key] = in.value.ref
				return []any{s}
			case "delete":
				states := []any{}
				if slices.Contains(in.survivors, s[in.key]) {
					states = append(states, s)
				}
				s[in.key] = valueRef{}
				return append(states, s)
			case "batch":
				var states []any
				for _, o := range applyConcurrentBatch(s, in.batch) {
					if (out.unknown || (o.index == out.batchIndex && errors.Is(o.err, out.batchErr))) && !slices.Contains(states, any(o.state)) {
						states = append(states, o.state)
					}
				}
				return states
			}
			return nil
		},
		DescribeOperation: func(input, output any) string {
			return describeConcurrentOp(pool, input.(concurrentOp), output.(concurrentResult))
		},
		DescribeState: func(state any) string {
			s := state.(concurrentState)
			parts := make([]string, len(s))
			for i, ref := range s {
				parts[i] = fmt.Sprintf("%s=%s", pool[i], ref)
			}
			return strings.Join(parts, " ")
		},
	}
	return model.ToModel()
}

func describeConcurrentOp(pool []string, in concurrentOp, out concurrentResult) string {
	var call string
	switch in.kind {
	case "get":
		call = fmt.Sprintf("get(%s)", pool[in.key])
	case "save":
		call = fmt.Sprintf("save(%s, %s)", pool[in.key], in.value.ref)
	case "delete":
		call = fmt.Sprintf("delete(%s)", pool[in.key])
		if len(in.survivors) > 0 {
			call += fmt.Sprintf(" (may keep %v)", in.survivors)
		}
	case "keys":
		order := "asc"
		if in.list.Sort == kvpkg.SortOrderDesc {
			order = "desc"
		}
		call = fmt.Sprintf("keys[%q, %q) %s limit %d", in.list.StartKey, in.list.EndKey, order, in.list.Limit)
	case "batchGet":
		names := make([]string, len(in.keys))
		for i, k := range in.keys {
			names[i] = pool[k]
		}
		call = fmt.Sprintf("batchGet(%s)", strings.Join(names, ", "))
	case "batch":
		parts := make([]string, len(in.batch))
		for i, b := range in.batch {
			mode := [...]string{"put", "create", "update", "delete", "cas"}[b.mode]
			switch b.mode {
			case kvpkg.BatchOpDelete:
				parts[i] = fmt.Sprintf("%s %s", mode, pool[b.key])
				if len(b.survivors) > 0 {
					parts[i] += fmt.Sprintf(" (may keep %v)", b.survivors)
				}
			case kvpkg.BatchOpCompareAndSwap:
				parts[i] = fmt.Sprintf("%s %s=%s if %s", mode, pool[b.key], b.value.ref, b.expected)
			default:
				parts[i] = fmt.Sprintf("%s %s=%s", mode, pool[b.key], b.value.ref)
			}
		}
		call = fmt.Sprintf("batch[%s]", strings.Join(parts, ", "))
	}
	var result string
	switch {
	case out.unknown:
		result = "unknown: " + out.err
	case in.kind == "get":
		result = out.found.String()
	case in.kind == "keys":
		names := make([]string, len(out.listed))
		for i, k := range out.listed {
			names[i] = pool[k]
		}
		result = "[" + strings.Join(names, ", ") + "]"
	case in.kind == "batchGet":
		parts := make([]string, len(out.pairs))
		for i, p := range out.pairs {
			parts[i] = fmt.Sprintf("%s=%s", pool[p.key], p.ref)
		}
		result = "[" + strings.Join(parts, ", ") + "]"
	case in.kind == "batch" && out.batchIndex >= 0:
		result = fmt.Sprintf("op %d: %v", out.batchIndex, out.batchErr)
	default:
		result = "ok"
	}
	return fmt.Sprintf("%s %s -> %s", in.section, call, result)
}

// concurrentReporter logs the first failing history to the enclosing test.
// Interleavings rarely repeat, so rapid's reruns usually pass and it reports
// a flaky test with the output of a passing rerun. Logging to the outer test
// keeps the failure that was actually observed.
type concurrentReporter struct {
	t        *testing.T
	reported bool
}

func (r *concurrentReporter) failf(rt *rapid.T, model porcupine.Model, history []porcupine.Operation, info *porcupine.LinearizationInfo, format string, args ...any) {
	if !r.reported {
		r.reported = true
		r.t.Logf(format, args...)
		sorted := slices.Clone(history)
		slices.SortFunc(sorted, func(a, b porcupine.Operation) int { return cmp.Compare(a.Call, b.Call) })
		for _, op := range sorted {
			end := "never"
			if op.Return != math.MaxInt64 {
				end = time.Duration(op.Return).String()
			}
			r.t.Logf("client %d [%v, %s]: %s", op.ClientId+1, time.Duration(op.Call), end, model.DescribeOperation(op.Input, op.Output))
		}
		if info != nil {
			path := filepath.Join(r.t.ArtifactDir(), "linearizability.html")
			if err := porcupine.VisualizePath(model, *info, path); err != nil {
				r.t.Logf("writing visualization: %v", err)
			} else {
				r.t.Logf("visualization written to %s (kept with -artifacts)", path)
			}
		}
	}
	rt.Fatalf(format, args...)
}

func checkConcurrentHistory(rt *rapid.T, reporter *concurrentReporter, pool []string, history []porcupine.Operation, violations []string) {
	model := concurrentModel(pool)
	if len(violations) > 0 {
		reporter.failf(rt, model, history, nil, "reads returned values that no write produced:\n%s", strings.Join(violations, "\n"))
	}
	unknown := 0
	for _, op := range history {
		if op.Output.(concurrentResult).unknown {
			unknown++
			rt.Logf("client %d: %s", op.ClientId+1, model.DescribeOperation(op.Input, op.Output))
		}
	}
	// If most results are unknown, almost any history is accepted and the
	// check proves little.
	if 2*unknown > len(history) {
		reporter.failf(rt, model, history, nil, "%d of %d calls failed with errors outside the KV contract", unknown, len(history))
	}

	history = markLooseDeletes(history)
	result, info := porcupine.CheckOperationsVerbose(model, history, concurrentCheckTimeout)
	switch result {
	case porcupine.Ok:
	case porcupine.Unknown:
		reporter.failf(rt, model, history, nil, "checking %d calls timed out after %v", len(history), concurrentCheckTimeout)
	default:
		reporter.failf(rt, model, history, &info, "no order of the recorded calls is consistent with the KV contract")
	}
}
