package frontendlogging

import "sync"

// KeyVal stores payload fields in insertion order.
// Its methods are safe for concurrent use. A KeyVal must not be copied after first use.
type KeyVal struct {
	mu      sync.RWMutex
	entries map[any]*keyValPair
	first   *keyValPair
	last    *keyValPair
}

type keyValPair struct {
	Key   any
	Value any
	next  *keyValPair
}

// NewKeyVal creates an empty KeyVal.
func NewKeyVal() *KeyVal {
	return &KeyVal{entries: make(map[any]*keyValPair)}
}

// Set stores a value and returns the previous value and whether the key existed.
// Updating an existing key preserves its position.
func (kv *KeyVal) Set(key, value any) (any, bool) {
	kv.mu.Lock()
	defer kv.mu.Unlock()

	if pair := kv.entries[key]; pair != nil {
		previous := pair.Value
		pair.Value = value
		return previous, true
	}

	pair := &keyValPair{Key: key, Value: value}
	if kv.last == nil {
		kv.first = pair
	} else {
		kv.last.next = pair
	}
	kv.last = pair
	kv.entries[key] = pair
	return nil, false
}

// Oldest returns the first pair of a shallow snapshot in insertion order,
// or nil if the map is empty.
func (kv *KeyVal) Oldest() *keyValPair {
	kv.mu.RLock()
	defer kv.mu.RUnlock()

	if kv.first == nil {
		return nil
	}

	snapshot := make([]keyValPair, len(kv.entries))
	for i, pair := 0, kv.first; pair != nil; i, pair = i+1, pair.next {
		snapshot[i].Key = pair.Key
		snapshot[i].Value = pair.Value
		if i > 0 {
			snapshot[i-1].next = &snapshot[i]
		}
	}
	return &snapshot[0]
}

// Next returns the next pair in insertion order, or nil at the end.
func (p *keyValPair) Next() *keyValPair {
	return p.next
}
