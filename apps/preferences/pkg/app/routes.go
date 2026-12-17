package app

import (
	"context"
	"encoding/json"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"

	v1 "github.com/grafana/grafana/apps/preferences/pkg/v3apis/preferences/v1"
)

// mergedPattern is the route that answers with the caller's preferences,
// merged, in each version the manifest declares it. merged is a fixed name of
// the kind, so no object is stored under it.
const mergedPattern = "GET /apis/" + v1.APIGroup + "/{version}/namespaces/{namespace}/preferences/merged"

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
	mux.HandleFunc(mergedPattern, r.get)
	return mux
}

func (r *mergedRoute) get(w http.ResponseWriter, req *http.Request) {
	if r.lister == nil {
		writeError(w, apierrors.NewServiceUnavailable("no connection to the API server is configured"))
		return
	}
	list, err := r.lister.ListAll(req.Context(), req.PathValue("namespace"), resource.ListOptions{})
	if err != nil {
		writeError(w, err)
		return
	}
	merged, err := r.config.Merge(list.Items)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(merged)
}

func writeError(w http.ResponseWriter, err error) {
	status := apierrors.NewInternalError(err).Status()
	if apiStatus, ok := err.(apierrors.APIStatus); ok { //nolint:errorlint // the status error is the error itself
		status = apiStatus.Status()
	}
	status.TypeMeta = metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(int(status.Code))
	_ = json.NewEncoder(w).Encode(status)
}
