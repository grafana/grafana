package resourcepermission

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
)

const (
	// unifiedSearchPageSize is the number of index hits read per search request.
	unifiedSearchPageSize = 500
	// unifiedSearchGetParallelism bounds the object reads, so subjects with many
	// resource permissions cannot overwhelm the apiserver.
	unifiedSearchGetParallelism = 8
)

// SearchBackend lists the direct resource permissions of one subject.
type SearchBackend interface {
	// ListDirectPermissionsForSubject returns the permissions granted to the subject (user or
	// service account UID, team UID, or basic role name), without filtering them by the caller's access.
	ListDirectPermissionsForSubject(ctx context.Context, namespace, subjectUID string) ([]iamv0.PermissionSpec, error)
}

var _ SearchBackend = (*ResourcePermSqlBackend)(nil)
var _ SearchBackend = (*unifiedSearchBackend)(nil)

// unifiedSearchBackend finds a subject's resource permissions with the unified search index,
// then reads the matching objects from unified storage, because the index does not keep
// which verb each subject holds.
type unifiedSearchBackend struct {
	index   resourcepb.ResourceIndexClient
	getter  rest.Getter
	mappers *MappersRegistry
}

// NewUnifiedSearchBackend returns a SearchBackend for resource permissions stored in unified storage.
// getter must read ResourcePermissions from unified storage.
func NewUnifiedSearchBackend(index resourcepb.ResourceIndexClient, getter rest.Getter, mappers *MappersRegistry) SearchBackend {
	return &unifiedSearchBackend{index: index, getter: getter, mappers: mappers}
}

func (b *unifiedSearchBackend) ListDirectPermissionsForSubject(ctx context.Context, namespace, subjectUID string) ([]iamv0.PermissionSpec, error) {
	if subjectUID == "" {
		return nil, nil
	}
	// Like the SQL backend, read everything and let the handler filter by the caller's access.
	// Resource permissions have no RBAC mapping for the index and storage checks, so read as the service.
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(request.WithNamespace(ctx, namespace), namespace)

	names, err := b.searchNames(ctx, namespace, subjectUID)
	if err != nil {
		return nil, err
	}

	perResource := make([][]iamv0.PermissionSpec, len(names))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(unifiedSearchGetParallelism)
	for i, name := range names {
		g.Go(func() error {
			obj, err := b.getter.Get(gctx, name, &metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				// Deleted after it was indexed.
				return nil
			}
			if err != nil {
				return err
			}
			rp, ok := obj.(*iamv0.ResourcePermission)
			if !ok {
				return fmt.Errorf("expected ResourcePermission, got %T", obj)
			}
			perResource[i] = b.toPermissionSpecs(rp, subjectUID)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	result := slices.Concat(perResource...)
	if result == nil {
		result = []iamv0.PermissionSpec{}
	}
	// The SQL backend orders by scope.
	slices.SortFunc(result, func(a, b iamv0.PermissionSpec) int {
		return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Action, b.Action))
	})
	return result, nil
}

// searchNames returns the names of the resource permissions that grant anything to the subject.
func (b *unifiedSearchBackend) searchNames(ctx context.Context, namespace, subjectUID string) ([]string, error) {
	gr := iamv0.ResourcePermissionInfo.GroupResource()
	req := &resourcepb.ResourceSearchRequest{
		Options: &resourcepb.ListOptions{
			Key: &resourcepb.ResourceKey{Group: gr.Group, Resource: gr.Resource, Namespace: namespace},
			Fields: []*resourcepb.Requirement{{
				Key: builders.RESOURCE_PERMISSION_SUBJECTS, Operator: string(selection.Equals), Values: []string{subjectUID},
			}},
		},
		Fields:       []string{resource.SEARCH_FIELD_NAME},
		Limit:        unifiedSearchPageSize,
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		SortBy:       []*resourcepb.ResourceSearchRequest_Sort{{Field: resource.SEARCH_FIELD_NAME}},
	}

	var names []string
	for {
		resp, err := b.index.Search(ctx, req)
		if err != nil {
			return nil, resource.StatusErrorFromGRPC(err)
		}
		rows := resp.GetRows()
		for _, row := range rows {
			if row.GetKey() != nil {
				names = append(names, row.GetKey().GetName())
			}
		}
		if len(rows) < unifiedSearchPageSize {
			return names, nil
		}
		req.SearchAfter = rows[len(rows)-1].GetSortFields()
	}
}

// toPermissionSpecs returns the subject's permissions in rp, in the action set and scope form
// the SQL backend returns. Subjects are matched by name only, as the SQL backend does.
func (b *unifiedSearchBackend) toPermissionSpecs(rp *iamv0.ResourcePermission, subjectUID string) []iamv0.PermissionSpec {
	gr := schema.GroupResource{Group: rp.Spec.Resource.ApiGroup, Resource: rp.Spec.Resource.Resource}
	if !b.mappers.IsEnabled(gr) {
		return nil
	}
	m, ok := b.mappers.Get(gr)
	if !ok {
		return nil
	}
	var out []iamv0.PermissionSpec
	for _, p := range rp.Spec.Permissions {
		if p.Name != subjectUID {
			continue
		}
		action, err := m.ActionSet(p.Verb)
		if err != nil {
			continue
		}
		out = append(out, iamv0.PermissionSpec{
			Action: action,
			Scope:  gr.Resource + ":uid:" + rp.Spec.Resource.Name,
		})
	}
	return out
}
