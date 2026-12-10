package user

import (
	"context"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/setting"
)

type SearchBackend interface {
	Search(context.Context, SearchQuery) (*iamv0.GetSearchUsersResponse, error)
}

type SearchQuery struct {
	Namespace string
	Query     string
	Limit     int64
	Page      int64
	Offset    int64
	Sort      []string

	// Pointers distinguish a uniqueness lookup for an empty value from no filter.
	Email *string
	Login *string
}

// HiddenUsersFunc returns the hidden logins for the request's tenant, like
// ReadHiddenUsers does for the user resource.
type HiddenUsersFunc func(ctx context.Context) (map[string]struct{}, error)

// hiddenUsersFor returns the hidden logins a search must exclude. Like the user
// resource, service identities bypass the filter. When resolve is nil the static
// config is used.
func hiddenUsersFor(ctx context.Context, resolve HiddenUsersFunc, cfg *setting.Cfg) (map[string]struct{}, error) {
	if identity.IsServiceIdentity(ctx) {
		return nil, nil
	}
	if resolve != nil {
		return resolve(ctx)
	}
	if cfg == nil {
		return nil, nil
	}
	return cfg.HiddenUsers, nil
}
