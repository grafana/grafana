package search

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resource/kv"
)

type publishedExternalIndex struct {
	Generation           string `json:"generation"`
	SchemaRevision       string `json:"schemaRevision"`
	BuildResourceVersion int64  `json:"buildResourceVersion"`
}

// externalIndexState is the KV value. A replacement keeps the previous Active
// until it is ready to serve. An absent Active means the first build is pending.
type externalIndexState struct {
	Active *publishedExternalIndex `json:"active,omitempty"`
	Writer *externalIndexLease     `json:"writer,omitempty"`
}

type externalIndexLease struct {
	// Keep the JSON field older writers check for ownership. A fresh token is
	// required for every claim, even when the writer reuses the active index.
	Token           string `json:"generation"`
	ExpiresAtMillis int64  `json:"expiresAtMillis"`
}

// externalIndexHead pairs the latest state with the sequence number in its KV key.
// A writer uses it to create the next record without overwriting shared state.
type externalIndexHead struct {
	sequence uint64
	state    externalIndexState
}

func readExternalIndexState(ctx context.Context, store kv.KV, key resource.NamespacedResource) (*externalIndexState, error) {
	head, err := readExternalIndexHead(ctx, store, key)
	if err != nil || head.sequence == 0 {
		return nil, err
	}
	return &head.state, nil
}

// Fixed-width decimal suffixes keep keys in sequence order. Sequence zero means no state exists yet.
func readExternalIndexHead(ctx context.Context, store kv.KV, key resource.NamespacedResource) (externalIndexHead, error) {
	if err := validateNsResource(key); err != nil {
		return externalIndexHead{}, err
	}
	prefix := kvResourcePrefix(key)
	var latest string
	for name, err := range store.Keys(ctx, kv.ExternalSearchIndexSection, kv.ListOptions{
		StartKey: prefix, EndKey: kv.PrefixRangeEnd(prefix), Sort: kv.SortOrderDesc, Limit: 1,
	}) {
		if err != nil {
			return externalIndexHead{}, err
		}
		latest = name
		break
	}
	if latest == "" {
		return externalIndexHead{}, nil
	}
	suffix := strings.TrimPrefix(latest, prefix)
	sequence, err := strconv.ParseUint(suffix, 10, 64)
	if err != nil || sequence == 0 || len(suffix) != 20 {
		return externalIndexHead{}, fmt.Errorf("invalid external search index state key %q", latest)
	}
	value, err := store.Get(ctx, kv.ExternalSearchIndexSection, latest)
	if err != nil {
		return externalIndexHead{}, err
	}
	data, err := kv.ReadAllAndClose(value)
	if err != nil {
		return externalIndexHead{}, err
	}
	var state externalIndexState
	if err := json.Unmarshal(data, &state); err != nil {
		return externalIndexHead{}, err
	}
	if err := validatePublishedExternalIndex(state.Active); err != nil {
		return externalIndexHead{}, err
	}
	if lease := state.Writer; lease != nil && (lease.Token == "" || lease.ExpiresAtMillis <= 0) {
		return externalIndexHead{}, fmt.Errorf("incomplete external search writer lease")
	}
	return externalIndexHead{sequence: sequence, state: state}, nil
}

func validatePublishedExternalIndex(active *publishedExternalIndex) error {
	if active == nil {
		return nil
	}
	if active.Generation == "" || active.SchemaRevision == "" {
		return fmt.Errorf("incomplete active external search index")
	}
	if active.BuildResourceVersion < 0 {
		return fmt.Errorf("negative build resource version for active external search index")
	}
	return nil
}

func appendExternalIndexState(ctx context.Context, store kv.KV, key resource.NamespacedResource, head externalIndexHead) error {
	if head.sequence == math.MaxUint64 {
		return fmt.Errorf("external search index state sequence overflow")
	}
	value, err := json.Marshal(head.state)
	if err != nil {
		return err
	}
	// Claim, renew and publish compete for the same next key. Deleting old
	// records could let a delayed operation recreate one after takeover.
	return store.Batch(ctx, kv.ExternalSearchIndexSection, []kv.BatchOp{{
		Mode: kv.BatchOpCreate, Key: fmt.Sprintf("%s%020d", kvResourcePrefix(key), head.sequence+1), Value: value,
	}})
}
