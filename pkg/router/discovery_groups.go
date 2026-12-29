package router

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strings"
	"sync"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana-plugin-sdk-go/v3/apis/apps/v1alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/util/errhttp"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// definitionDiscoveryGroups is where each served group is published as the
// GroupDefinition its backend serves, and below it each of the group's kinds as
// a KindDefinition. They are JSON as in a plugin manifest's apis, not
// Kubernetes objects, so the discovery group's resource list leaves them out.
// Hooks are left out of both.
// The path without a group is not served: a list would need a summary of its
// own, not every definition.
const definitionDiscoveryGroups = manifestDiscoveryPrefix + "/groups/"

var groupsResource = schema.GroupResource{Group: discoveryGroup, Resource: "groups"}

// definitionPath is a request for a group's definition, or for one of its kinds.
type definitionPath struct {
	group string
	kind  string // empty for the whole group
}

func parseDefinitionPath(path string) (definitionPath, bool) {
	rest, ok := strings.CutPrefix(path, definitionDiscoveryGroups)
	if !ok {
		return definitionPath{}, false
	}
	group, kind, hasKind := strings.Cut(rest, "/")
	if group == "" || hasKind && (kind == "" || strings.Contains(kind, "/")) {
		return definitionPath{}, false
	}
	return definitionPath{group: group, kind: kind}, true
}

func (p definitionPath) String() string {
	if p.kind == "" {
		return p.group
	}
	return p.group + "/" + p.kind
}

// definitionDocs holds one group's documents.
type definitionDocs struct {
	group cachedDoc
	kinds map[string]*cachedDoc
}

// lazyDefinitionDocs returns each backend's documents by group. A group's are
// rendered on its first request, since most are never asked for. sources holds
// each group's published manifest.
func lazyDefinitionDocs(ctx context.Context, backends []Backend, sources map[string]*app.ManifestData) map[string]func() *definitionDocs {
	out := make(map[string]func() *definitionDocs, len(backends))
	for _, b := range backends {
		name := b.Group().Name
		out[name] = sync.OnceValue(func() *definitionDocs { return newDefinitionDocs(ctx, b, sources[name]) })
	}
	return out
}

// newDefinitionDocs renders the group b serves. A backend that does not say
// what it serves has the group of its published manifest, the compiled-in one.
// It is nil when there is neither, or the group does not convert.
func newDefinitionDocs(ctx context.Context, b Backend, published *app.ManifestData) *definitionDocs {
	group, ok := backendGroupDefinition(b)
	if !ok {
		if published == nil {
			return nil
		}
		var err error
		if group, err = definition.GroupFromAppManifest(published); err != nil {
			logging.FromContext(ctx).Warn("router: not publishing group definition", "group", b.Group().Name, "err", err)
			return nil
		}
	}
	docs, err := renderDefinitionDocs(group)
	if err != nil {
		logging.FromContext(ctx).Warn("router: not publishing group definition", "group", b.Group().Name, "err", err)
		return nil
	}
	return docs
}

func renderDefinitionDocs(def manifest.GroupDefinition) (*definitionDocs, error) {
	// The conversion may share or change what it is given.
	def = def.DeepCopy()
	// Hook scripts can be large, and API clients have no use for hooks.
	for name, kind := range def.Kinds {
		kind.Hooks = manifest.KindHooks{}
		def.Kinds[name] = kind
	}
	group, err := v1alpha1.GroupDefinitionFromManifest(def)
	if err != nil {
		return nil, err
	}
	for name, kind := range group.Kinds {
		// The SDK adds the deprecated plural for older readers of plugin
		// manifests, which these documents have none of.
		kind.Plural = nil //nolint:staticcheck
		group.Kinds[name] = kind
	}
	render := func(value any) (cachedDoc, error) {
		// The ETag is a hash of the body, so the body must not depend on map order.
		body, err := json.Marshal(value, json.Deterministic(true))
		if err != nil {
			return cachedDoc{}, err
		}
		return newCachedDoc("application/json", body), nil
	}
	docs := &definitionDocs{kinds: make(map[string]*cachedDoc, len(group.Kinds))}
	if docs.group, err = render(group); err != nil {
		return nil, err
	}
	for name, kind := range group.Kinds {
		doc, err := render(kind)
		if err != nil {
			return nil, err
		}
		docs.kinds[name] = &doc
	}
	return docs, nil
}

// definitionDoc returns the document at p, or nil when there is none that v
// may see. The caller has checked that v may see the group itself.
func (r *GrafanaRouter) definitionDoc(ctx context.Context, v view, p definitionPath) *cachedDoc {
	var docs *definitionDocs
	if published, ok := r.manifestDocs.Load().definitions[p.group]; ok {
		docs = published()
	} else if _, custom := r.customAPI(p.group); custom {
		for _, b := range r.customAPIBackends(ctx, v) {
			if b.Group().Name == p.group {
				docs = newDefinitionDocs(ctx, b, nil)
				break
			}
		}
	}
	switch {
	case docs == nil:
		return nil
	case p.kind == "":
		return &docs.group
	default:
		return docs.kinds[p.kind]
	}
}

// serveDefinition serves the document at p. A hidden group, a missing group and
// a missing kind get the same 404.
func (r *GrafanaRouter) serveDefinition(w http.ResponseWriter, req *http.Request, v view, p definitionPath, hidden bool) {
	var doc *cachedDoc
	if !hidden {
		doc = r.definitionDoc(req.Context(), v, p)
	}
	if doc == nil {
		_ = errhttp.Write(req.Context(), apierrors.NewNotFound(groupsResource, p.String()), w)
		return
	}
	serveCachedDoc(w, req, doc)
}
