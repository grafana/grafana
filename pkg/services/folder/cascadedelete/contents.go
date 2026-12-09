package cascadedelete

import (
	"context"
	"fmt"
	"slices"
	"time"

	grpc_retry "github.com/grpc-ecosystem/go-grpc-middleware/retry"
	"k8s.io/apimachinery/pkg/selection"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

const (
	contentsTimeout    = 3 * time.Second
	contentsFacetLimit = 200
)

// ContentsObserver sees what a folder holds before its cascade deletes anything. It must not fail
// the cascade.
type ContentsObserver interface {
	// ObserveContents is given the group/resource pairs the cascade's handlers delete from.
	ObserveContents(ctx context.Context, namespace, folderUID string, handled []string)
}

// handledGroupResource names where a handler's kind lives in unified storage; "" for a kind
// that is not indexed there, such as alert rules in the legacy database.
func handledGroupResource(k ChildKind) string {
	switch k {
	case ChildFolder:
		return folderGVR.Group + "/" + folderGVR.Resource
	case ChildDashboard:
		return dashboardGVR.Group + "/" + dashboardGVR.Resource
	case ChildLibraryPanel:
		return libraryPanelGVR.Group + "/" + libraryPanelGVR.Resource
	default:
		return ""
	}
}

// contentsLogger logs how many resources of each kind the global search index holds directly in a
// folder, and which of those kinds no handler deletes. Types the index cannot search for this caller
// are reported as notSearched, since their contents are unknown.
type contentsLogger struct {
	searcher resourcepb.ResourceIndexClient
}

// WithContentsLogging logs a folder's contents by kind before its cascade starts. It only reads
// from the global search index, so a missing or failing index never affects the cascade.
func WithContentsLogging(searcher resourcepb.ResourceIndexClient) ControllerOption {
	return func(c *Controller) {
		c.reconciler.Contents = &contentsLogger{searcher: searcher}
	}
}

// ObserveContents searches as the identity on ctx, so it only sees what that identity can search. The
// log is a best-effort view: the index lags writes and the facet is capped at contentsFacetLimit
// kinds, so an empty notDeleted does not prove the folder holds nothing else.
func (l *contentsLogger) ObserveContents(ctx context.Context, namespace, folderUID string, handled []string) {
	logger := logging.FromContext(ctx).With("namespace", namespace, "folder", folderUID)
	ctx, cancel := context.WithTimeout(ctx, contentsTimeout)
	defer cancel()

	key := resource.GlobalSearchKey(namespace)
	resp, err := l.searcher.Search(ctx, &resourcepb.ResourceSearchRequest{
		Options: &resourcepb.ListOptions{
			Key: &resourcepb.ResourceKey{Namespace: namespace, Group: key.Group, Resource: key.Resource},
			Fields: []*resourcepb.Requirement{{
				Key:      resource.SEARCH_FIELD_FOLDER,
				Operator: string(selection.Equals),
				Values:   []string{folderUID},
			}},
		},
		Limit: 1,
		Facet: map[string]*resourcepb.ResourceSearchRequest_Facet{
			resource.SEARCH_FIELD_GROUP_RESOURCE: {Field: resource.SEARCH_FIELD_GROUP_RESOURCE, Limit: contentsFacetLimit},
		},
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		// The global index is off by default and answers Unavailable then, which the client retries with
		// backoff. This call is best-effort, so it must not hold up the cascade by retrying.
	}, grpc_retry.Disable())
	if err := resource.StatusErrorFromGRPC(err); err != nil {
		logger.Warn("Folder cascade delete: cannot list folder contents", "error", err)
		return
	}
	facet := resp.GetFacet()[resource.SEARCH_FIELD_GROUP_RESOURCE]
	if facet == nil {
		logger.Warn("Folder cascade delete: contents search returned no kind facet", "total", resp.GetTotalHits())
		return
	}

	var counts, unhandled []string
	for _, term := range facet.GetTerms() {
		// The server may list every type it searched, including those with nothing in this folder.
		if term.GetCount() <= 0 {
			continue
		}
		counts = append(counts, fmt.Sprintf("%s=%d", term.GetTerm(), term.GetCount()))
		if !slices.Contains(handled, term.GetTerm()) {
			unhandled = append(unhandled, term.GetTerm())
		}
	}
	slices.Sort(counts)
	slices.Sort(unhandled)
	// A folder larger than the search backend's facet sample is only counted in part: the counts are then
	// lower bounds and a kind outside the sample can be missing from kinds and notDeleted.
	logger.Info("Folder cascade delete: folder contents", "total", resp.GetTotalHits(), "exact", resp.GetTotalHitsExact(),
		"kinds", counts, "notDeleted", unhandled, "notSearched", resp.GetSkippedTypes())
}
