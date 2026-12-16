package search

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"sync"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginepb"
)

// The embedded backend handles local index maintenance. The external reader
// and publisher coordinate through KV rather than through local index state.
type routedSearchBackend struct {
	resource.SearchBackend
	engine      enginepb.SearchEngineClient
	registry    *resource.SearchFieldsRegistry
	postRank    PostRankAuthzConfig
	metrics     *resource.BleveIndexMetrics
	enabled     func(string) bool
	closeRemote func()

	mu      sync.Mutex
	remotes map[resource.NamespacedResource]*grpcSearchBackend
}

func (b *routedSearchBackend) RemoteBackendForSearch(ctx context.Context, store resource.KV, key resource.NamespacedResource, req *resourcepb.ResourceSearchRequest) (resource.SearchBackend, error) {
	if key.Namespace == "" || key.Group != dashboardGroup || key.Resource != dashboardResource ||
		!supportsRemoteSearch(req) || !b.enabled(key.Namespace) {
		return nil, nil
	}
	if store != nil {
		// Temporarily match selector-based LIST requests so they stay on Bleve
		// until shared external indexes can report a current collection version.
		if req.GetQuery() == "" && (len(req.GetOptions().GetFields()) > 0 || len(req.GetOptions().GetLabels()) > 0) &&
			slices.Equal(req.GetFields(), []string{resource.SEARCH_FIELD_RV, resource.SEARCH_FIELD_FOLDER}) {
			return nil, nil
		}
		state, err := readExternalIndexState(ctx, store, key)
		if err != nil {
			return nil, fmt.Errorf("read active external search index: %w", err)
		}
		if state == nil || state.Active == nil {
			return nil, resource.ErrExternalSearchIndexPending
		}
		return openPublishedGRPCSearchBackend(b.engine, key, *state.Active, b.registry, b.postRank, b.metrics)
	}
	// A backend without shared KV can still use a per-process index.
	b.mu.Lock()
	defer b.mu.Unlock()
	if remote := b.remotes[key]; remote != nil {
		return remote, nil
	}
	remote, err := b.newUnsharedBackend(key)
	if err != nil {
		return nil, err
	}
	if b.remotes == nil {
		b.remotes = make(map[resource.NamespacedResource]*grpcSearchBackend)
	}
	b.remotes[key] = remote
	return remote, nil
}

func (b *routedSearchBackend) newUnsharedBackend(key resource.NamespacedResource) (*grpcSearchBackend, error) {
	return newGRPCSearchBackend(b.engine, key, rand.Text(), b.registry, b.postRank, b.metrics)
}

func supportsRemoteSearch(req *resourcepb.ResourceSearchRequest) bool {
	if req.GetIsDeleted() || len(req.GetFederated()) > 0 || len(req.GetFacet()) > 0 {
		return false
	}
	unsupported := func(requirement *resourcepb.Requirement) bool {
		return requirement.GetOperator() == string(resource.OperatorRegex) || requirement.GetOperator() == string(resource.OperatorNotRegex)
	}
	options := req.GetOptions()
	return !slices.ContainsFunc(options.GetFields(), func(requirement *resourcepb.Requirement) bool {
		return requirement.GetKey() == resource.SEARCH_FIELD_FOLDER_TREE || unsupported(requirement)
	}) && !slices.ContainsFunc(options.GetLabels(), unsupported)
}

func (b *routedSearchBackend) Stop() {
	if b.closeRemote != nil {
		b.closeRemote()
	}
	b.SearchBackend.Stop()
}
