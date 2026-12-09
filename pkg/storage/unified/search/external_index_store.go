package search

import (
	"context"
	"encoding/json"
	"fmt"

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
}

// A nil result means this resource has no shared index state. Slots are ordered
// by fixed-width decimal suffix, so readers only need the latest state record.
func readExternalIndexState(ctx context.Context, store kv.KV, key resource.NamespacedResource) (*externalIndexState, error) {
	if err := validateNsResource(key); err != nil {
		return nil, err
	}
	prefix := kvResourcePrefix(key)
	var latest string
	for name, err := range store.Keys(ctx, kv.ExternalSearchIndexSection, kv.ListOptions{
		StartKey: prefix, EndKey: kv.PrefixRangeEnd(prefix), Sort: kv.SortOrderDesc, Limit: 1,
	}) {
		if err != nil {
			return nil, err
		}
		latest = name
		break
	}
	if latest == "" {
		return nil, nil
	}
	value, err := store.Get(ctx, kv.ExternalSearchIndexSection, latest)
	if err != nil {
		return nil, err
	}
	data, err := kv.ReadAllAndClose(value)
	if err != nil {
		return nil, err
	}
	var state externalIndexState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, err
	}
	if active := state.Active; active != nil && (active.Generation == "" || active.SchemaRevision == "") {
		return nil, fmt.Errorf("incomplete active external search index")
	}
	return &state, nil
}
