package iam

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/registry/apis/iam/user"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

const (
	authInfoUserRefSelector = "spec.userRef.name"

	authInfoUserField        = "user"
	authInfoAuthModuleField  = "authModule"
	authInfoLinkCreatedField = "authLinkCreated"

	authLabelsBatchSize = 500
	authLabelsPageSize  = 1000
)

// standaloneAuthLabelsSelector reads from the legacy user_auth table or the AuthInfo resource,
// following the AuthInfo dual-writer mode. It uses legacy when the AuthInfo API is disabled.
type standaloneAuthLabelsSelector struct {
	selector *dualwrite.Selector[user.AuthLabelProvider]
	legacy   user.AuthLabelProvider
	enabled  func() bool
}

func (s standaloneAuthLabelsSelector) GetAuthModules(ctx context.Context, namespace string, hits []iamv0.GetSearchUsersUserHit) (map[string]string, error) {
	provider := s.legacy
	if s.enabled() {
		var err error
		if provider, err = s.selector.Resolve(ctx); err != nil {
			return nil, err
		}
	}
	return provider.GetAuthModules(ctx, namespace, hits)
}

// unifiedAuthLabels reads auth labels from the AuthInfo resource with one index search per batch
// of users. Without an index, or on an older search server, it lists the storage per user.
type unifiedAuthLabels struct {
	storage  func() rest.Storage
	index    resourcepb.ResourceIndexClient
	pageSize int64
}

type authLink struct {
	module  string
	created int64
}

func (l *authLink) offer(module string, created int64) {
	if module != "" && created >= l.created {
		l.module, l.created = module, created
	}
}

func (u unifiedAuthLabels) GetAuthModules(ctx context.Context, namespace string, hits []iamv0.GetSearchUsersUserHit) (map[string]string, error) {
	if namespace == "" {
		return nil, errors.New("namespace is required")
	}
	uids := make([]string, 0, len(hits))
	seen := make(map[string]struct{}, len(hits))
	for _, hit := range hits {
		if _, ok := seen[hit.Name]; ok || hit.Name == "" {
			continue
		}
		seen[hit.Name] = struct{}{}
		uids = append(uids, hit.Name)
	}
	result := make(map[string]string, len(uids))
	if len(uids) == 0 {
		return result, nil
	}
	// The caller may lack AuthInfo permissions.
	svcCtx := request.WithNamespace(identity.WithServiceIdentityForSingleNamespaceContext(ctx, namespace), namespace)

	if u.index != nil {
		links, supported, err := u.searchLinks(svcCtx, namespace, uids)
		if err != nil {
			return nil, err
		}
		if supported {
			for uid, link := range links {
				if link.module != "" {
					result[uid] = link.module
				}
			}
			return result, nil
		}
	}
	return u.listLinks(svcCtx, uids, result)
}

// searchLinks returns the newest link per user. supported is false when the server or an indexed document lacks the creation-time field.
func (u unifiedAuthLabels) searchLinks(ctx context.Context, namespace string, uids []string) (links map[string]*authLink, supported bool, err error) {
	gr := iamv0.AuthInfoResourceInfo.GroupResource()
	pageSize := cmp.Or(u.pageSize, authLabelsPageSize)
	links = make(map[string]*authLink, len(uids))
	for start := 0; start < len(uids); start += authLabelsBatchSize {
		batch := uids[start:min(start+authLabelsBatchSize, len(uids))]
		var searchAfter []string
		for {
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			resp, err := u.index.Search(ctx, &resourcepb.ResourceSearchRequest{
				Options: &resourcepb.ListOptions{
					Key: &resourcepb.ResourceKey{Group: gr.Group, Resource: gr.Resource, Namespace: namespace},
					Fields: []*resourcepb.Requirement{
						{Key: authInfoUserField, Operator: string(selection.In), Values: batch},
					},
				},
				Fields:       []string{authInfoUserField, authInfoAuthModuleField, authInfoLinkCreatedField},
				ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
				Limit:        pageSize,
				// search_after needs a stable order.
				SortBy:      []*resourcepb.ResourceSearchRequest_Sort{{Field: resource.SEARCH_FIELD_NAME}},
				SearchAfter: searchAfter,
			})
			if err != nil {
				err = resource.StatusErrorFromGRPC(err)
				if isUnknownLinkCreatedField(err) {
					return nil, false, nil
				}
				return nil, false, err
			}
			if !hasSearchField(resp.GetFields(), authInfoLinkCreatedField) {
				return nil, false, nil
			}
			for i, row := range resp.GetRows() {
				values, err := resource.DecodeSearchValues(resp.GetFields(), row)
				if err != nil {
					return nil, false, fmt.Errorf("decoding authinfo search row %d: %w", i, err)
				}
				uid, _ := values[authInfoUserField].(string)
				module, _ := values[authInfoAuthModuleField].(string)
				created, ok := values[authInfoLinkCreatedField].(int64)
				if !ok {
					// Documents indexed before the field existed lack it, and the stored time can
					// differ from spec.created, so list from storage instead.
					return nil, false, nil
				}
				if uid == "" {
					continue
				}
				if links[uid] == nil {
					links[uid] = &authLink{}
				}
				links[uid].offer(module, created)
			}
			rows := resp.GetRows()
			// Authorization can shrink a page, so a short page only ends the search with an exact total.
			if len(rows) == 0 || (int64(len(rows)) < pageSize && resp.GetTotalHitsExact()) {
				break
			}
			searchAfter = rows[len(rows)-1].GetSortFields()
			if len(searchAfter) == 0 {
				return nil, false, errors.New("authinfo search returned no sort values to continue from")
			}
		}
	}
	return links, true, nil
}

func (u unifiedAuthLabels) listLinks(ctx context.Context, uids []string, result map[string]string) (map[string]string, error) {
	lister, ok := u.storage().(rest.Lister)
	if !ok {
		return nil, errors.New("authinfo storage is not available")
	}
	for _, uid := range uids {
		var (
			link authLink
			next string
		)
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			list, err := lister.List(ctx, &internalversion.ListOptions{
				FieldSelector: fields.OneTermEqualSelector(authInfoUserRefSelector, uid),
				Continue:      next,
			})
			if err != nil {
				return nil, fmt.Errorf("list auth infos for user %s: %w", uid, err)
			}
			err = meta.EachListItem(list, func(item runtime.Object) error {
				info, ok := item.(*iamv0.AuthInfo)
				if !ok {
					return fmt.Errorf("unexpected authinfo type %T", item)
				}
				created := info.CreationTimestamp.UnixMilli()
				if info.Spec.Created != nil {
					created = *info.Spec.Created
				}
				link.offer(info.Spec.AuthModule, created)
				return nil
			})
			if err != nil {
				return nil, err
			}
			listMeta, err := meta.ListAccessor(list)
			if err != nil {
				return nil, err
			}
			// The store pages by size.
			if next = listMeta.GetContinue(); next == "" {
				break
			}
		}
		if link.module != "" {
			result[uid] = link.module
		}
	}
	return result, nil
}

// isUnknownLinkCreatedField matches the 400 an older search server returns for the new field.
func isUnknownLinkCreatedField(err error) bool {
	return apierrors.IsBadRequest(err) &&
		strings.Contains(err.Error(), fmt.Sprintf("unknown response field %q", authInfoLinkCreatedField))
}

func hasSearchField(fields []*resourcepb.ResourceSearchField, name string) bool {
	for _, f := range fields {
		if f.GetName() == name {
			return true
		}
	}
	return false
}
