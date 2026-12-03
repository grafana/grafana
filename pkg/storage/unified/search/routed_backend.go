package search

import (
	"slices"
	"sync"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// The embedded backend handles startup and maintenance without depending on
// the adapter. Only eligible searches open and update a remote index.
type routedSearchBackend struct {
	resource.SearchBackend
	newRemote   func(resource.NamespacedResource) (*grpcSearchBackend, error)
	enabled     func(string) bool
	closeRemote func()

	mu      sync.Mutex
	remotes map[resource.NamespacedResource]*grpcSearchBackend
}

func (b *routedSearchBackend) RemoteBackendForSearch(key resource.NamespacedResource, req *resourcepb.ResourceSearchRequest) (resource.SearchBackend, error) {
	if key.Namespace == "" || key.Group != dashboardGroup || key.Resource != dashboardResource ||
		!supportsRemoteSearch(req) || !b.enabled(key.Namespace) {
		return nil, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if remote := b.remotes[key]; remote != nil {
		return remote, nil
	}
	remote, err := b.newRemote(key)
	if err != nil {
		return nil, err
	}
	if b.remotes == nil {
		b.remotes = make(map[resource.NamespacedResource]*grpcSearchBackend)
	}
	b.remotes[key] = remote
	return remote, nil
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
