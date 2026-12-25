package app

import (
	"context"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"

	v1 "github.com/grafana/grafana/apps/preferences/pkg/apis/preferences/v1"
)

// preferencesLister lists preferences as the caller. The host limits the list to
// the objects the caller owns, most specific first: their own, their teams' and
// the namespace's.
type preferencesLister interface {
	ListAll(ctx context.Context, namespace string, opts resource.ListOptions) (*v1.PreferencesList, error)
}

type mergedRoute struct {
	config *Config
	lister preferencesLister
}

func (r *mergedRoute) handler() http.Handler {
	mux := http.NewServeMux()
	v1.RegisterRoutes(mux, r)
	return mux
}

func (r *mergedRoute) MergedPreferences(ctx context.Context, ns string, _ v1.MergedPreferencesRequest) (*v1.Preferences, error) {
	if r.lister == nil {
		return nil, apierrors.NewServiceUnavailable("no connection to the API server is configured")
	}
	list, err := r.lister.ListAll(ctx, ns, resource.ListOptions{})
	if err != nil {
		return nil, err
	}
	return r.config.Merge(list.Items)
}
