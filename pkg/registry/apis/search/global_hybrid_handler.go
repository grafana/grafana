package search

import (
	"fmt"
	"maps"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"

	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

// GlobalHybridSearchDelegate receives the validated query once for an explicit
// target selection, before the local search path. Returning true owns authorization
// and the response for the whole query. A single-target delegate should decline
// multi-target queries by returning false without writing, or write an explicit
// error response and return true.
//
// The route has already read the request body. When forwarding over HTTP,
// encode the query argument into a fresh body. For a per-resource route, match
// the target to a known route or validate each URL path segment before building
// the URL. Set Resources to nil before encoding.
type GlobalHybridSearchDelegate func(http.ResponseWriter, *http.Request, searchv0.HybridSearchQuery, string) bool

// GlobalHybridSearchFor retains known API authorization policies while the
// backend checks manifest opt-in, collection enrollment, and result access.
// kinds names the results. targets only names types kinds lacks, because it
// holds the versions this process serves, and the name must not depend on that.
func (h *HybridHandler) GlobalHybridSearchFor(targets map[schema.GroupResource]schema.GroupVersionKind, kinds map[schema.GroupResource]string, auth authorizer.Authorizer, defaultResources []searchv0.HybridSearchResource, delegate GlobalHybridSearchDelegate) http.HandlerFunc {
	names := make(map[schema.GroupResource]string, len(kinds)+len(targets))
	for gr, gvk := range targets {
		names[gr] = gvk.Kind
	}
	maps.Copy(names, kinds)
	gvr := GlobalSearchGVR()
	kind := kindRef{group: gvr.Group, version: gvr.Version, resource: gvr.Resource, kinds: names}
	return h.hybridSearchFor(kind, false, func(w http.ResponseWriter, r *http.Request, q *searchv0.HybridSearchQuery, namespace string) {
		ctx := r.Context()
		explicit := len(q.Resources) > 0
		if !explicit {
			q.Resources = defaultResources
		}
		req, errs := TranslateGlobalHybridSearchQuery(q, namespace)
		if len(errs) > 0 {
			errhttp.Write(ctx, apierrors.NewInvalid(schema.GroupKind{Group: searchv0.GROUP, Kind: searchv0.KindHybridSearchQuery}, "", errs), w)
			return
		}
		if explicit && delegate != nil && delegate(w, r, *q.DeepCopy(), namespace) {
			return
		}
		user, _ := request.UserFrom(ctx)
		for _, target := range q.Resources {
			gr := schema.GroupResource{Group: target.Group, Resource: target.Resource}
			gvk, known := targets[gr]
			if !known {
				// Remote apps and pushed collections are validated by the backend.
				continue
			}
			// Match the attributes of the resource's own hybrid route after the
			// authorization chain translates POST into list.
			decision, _, err := auth.Authorize(ctx, authorizer.AttributesRecord{
				User: user, Verb: "list", Namespace: namespace,
				APIGroup: gr.Group, APIVersion: gvk.Version, Resource: gr.Resource,
				ResourceRequest: true,
				Path:            "/apis/" + gr.Group + "/" + gvk.Version + "/namespaces/" + namespace + "/" + gr.Resource + "/search/hybrid",
			})
			if err != nil {
				errhttp.Write(ctx, apierrors.NewInternalError(err), w)
				return
			}
			if decision != authorizer.DecisionAllow {
				errhttp.Write(ctx, apierrors.NewForbidden(gr, "", fmt.Errorf("not authorized to search this resource")), w)
				return
			}
		}
		h.serveHybridSearch(w, r, kind, req)
	})
}
