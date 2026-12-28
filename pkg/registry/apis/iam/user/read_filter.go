package user

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/grafana/authlib/authz"
	authlib "github.com/grafana/authlib/types"
	"go.opentelemetry.io/otel/trace"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/iam/common"
)

// maxReadableScanned bounds how many matches are read to fill one page.
const maxReadableScanned = 10000

var errTooManyMatches = apierrors.NewBadRequest("too many matches to page through for this caller, narrow the query")

// readFilteredBackend drops the hits the caller cannot list, like the user list does,
// for backends that cannot apply per-user permissions themselves.
type readFilteredBackend struct {
	backend SearchBackend
	access  authlib.AccessClient
	tracer  trace.Tracer
}

func newReadFilteredBackend(backend SearchBackend, access authlib.AccessClient, tracer trace.Tracer) SearchBackend {
	return &readFilteredBackend{backend: backend, access: access, tracer: tracer}
}

// Search fills the page with readable users, reading more matches when some are dropped,
// and fails if that takes more than maxReadableScanned matches. TotalHits counts only
// readable users: exact once the last match was read, otherwise one past the page. If
// the scan limit stops that lookahead, the total ends at the page.
func (b *readFilteredBackend) Search(ctx context.Context, query SearchQuery) (*iamv0.GetSearchUsersResponse, error) {
	if b.access == nil {
		return nil, errors.New("no access client to filter user search results")
	}

	offset := max(query.Offset, 0)
	limit := query.Limit
	if limit < 1 {
		limit = common.DefaultListLimit
	}
	// Subtracting avoids overflow on huge offsets.
	if offset > maxReadableScanned-limit {
		return nil, errTooManyMatches
	}
	need := offset + limit // readable users that fill the page
	want := need + 1       // plus one to see if a next page exists

	scan := query
	scan.Limit = min(common.MaxListLimit, max(limit, 100))
	var first *iamv0.GetSearchUsersResponse
	var readable []iamv0.GetSearchUsersUserHit
	exhausted := false
	for scanned := int64(0); int64(len(readable)) < want; scanned += scan.Limit {
		if scanned >= maxReadableScanned {
			if int64(len(readable)) >= need {
				break // page is full, only the lookahead is given up
			}
			return nil, errTooManyMatches
		}
		scan.Offset = scanned
		res, err := b.backend.Search(ctx, scan)
		if err != nil {
			return nil, err
		}
		if first == nil {
			first = res
		}
		keep, err := b.readableHits(ctx, query.Namespace, res.Hits)
		if err != nil {
			return nil, err
		}
		readable = append(readable, keep...)
		if len(res.Hits) == 0 || scanned+int64(len(res.Hits)) >= res.TotalHits {
			exhausted = true
			break
		}
	}

	start := min(offset, int64(len(readable)))
	end := min(start+limit, int64(len(readable)))
	first.TotalHits = int64(len(readable))
	if !exhausted {
		first.TotalHits = min(first.TotalHits, want)
	}
	first.Hits = readable[start:end]
	return first, nil
}

// readableHits returns the hits the caller can list, in their original order.
func (b *readFilteredBackend) readableHits(ctx context.Context, namespace string, hits []iamv0.GetSearchUsersUserHit) ([]iamv0.GetSearchUsersUserHit, error) {
	gr := iamv0.UserResourceInfo.GroupResource()
	extractFn := func(hit iamv0.GetSearchUsersUserHit) authz.BatchCheckItem {
		return authz.BatchCheckItem{
			Verb:      utils.VerbList,
			Group:     gr.Group,
			Resource:  gr.Resource,
			Namespace: namespace,
			Name:      hit.Name,
		}
	}

	kept := make([]iamv0.GetSearchUsersUserHit, 0, len(hits))
	for hit, err := range authz.FilterAuthorized(ctx, b.access, slices.Values(hits), extractFn,
		authz.WithTracer(b.tracer), authz.WithSizeHint(len(hits))) {
		if err != nil {
			return nil, fmt.Errorf("access control check failed: %w", err)
		}
		kept = append(kept, hit)
	}
	return kept, nil
}
