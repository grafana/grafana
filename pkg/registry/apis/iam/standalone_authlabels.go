package iam

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/registry/apis/iam/user"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
)

const authInfoUserRefSelector = "spec.userRef.name"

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

// unifiedAuthLabels reads auth labels from the AuthInfo resource, listing the storage per user.
type unifiedAuthLabels struct {
	storage func() rest.Storage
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

	return u.listLinks(svcCtx, uids, result)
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
