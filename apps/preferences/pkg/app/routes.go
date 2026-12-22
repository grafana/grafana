package app

import (
	"context"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"

	v1 "github.com/grafana/grafana/apps/preferences/pkg/apis/preferences/v1"
	v1alpha1 "github.com/grafana/grafana/apps/preferences/pkg/apis/preferences/v1alpha1"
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
	v1alpha1.RegisterRoutes(mux, alphaRoute{r})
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

type alphaRoute struct{ *mergedRoute }

func (r alphaRoute) MergedPreferences(ctx context.Context, ns string, _ v1alpha1.MergedPreferencesRequest) (*v1alpha1.Preferences, error) {
	p, err := r.mergedRoute.MergedPreferences(ctx, ns, v1.MergedPreferencesRequest{})
	if err != nil {
		return nil, err
	}
	// Both merged routes have always returned the canonical v1 object.
	s := p.Spec
	return &v1alpha1.Preferences{TypeMeta: p.TypeMeta, ObjectMeta: p.ObjectMeta, Spec: v1alpha1.PreferencesSpec{
		HomeURL: s.HomeURL, HomeDashboardUID: s.HomeDashboardUID, Timezone: s.Timezone, WeekStart: s.WeekStart, Theme: s.Theme, Language: s.Language,
		QueryHistory: (*v1alpha1.PreferencesQueryHistoryPreference)(s.QueryHistory), Navbar: (*v1alpha1.PreferencesNavbarPreference)(s.Navbar),
	}}, nil
}
