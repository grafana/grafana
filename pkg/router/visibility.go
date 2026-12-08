package router

import (
	"context"
	"fmt"

	"github.com/grafana/authlib/types"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

// view is what decides which groups a caller sees. The zero view sees every
// group that is not internal.
type view struct {
	internal  bool   // the requester is an access policy, and some groups are internal
	namespace string // "" when no namespace filter applies
}

// allNamespaceGroups is the default NamespaceGroups: every group is installed
// in every namespace.
type allNamespaceGroups struct{}

func (allNamespaceGroups) Allowed(context.Context, string, string) (bool, error) { return true, nil }

// SetGroupVisibility hides internalGroups from every caller but access
// policies, and, when namespaces is not nil, hides from a caller with a
// namespace the groups not installed there. A hidden group is not listed and
// its requests get a 404. The discovery group is never hidden. Call it before
// the router serves.
func (r *GrafanaRouter) SetGroupVisibility(internalGroups []string, namespaces NamespaceGroups) error {
	internal := make(map[string]struct{}, len(internalGroups))
	for _, group := range internalGroups {
		if group == discoveryGroup {
			return fmt.Errorf("router: the %q group cannot be internal", discoveryGroup)
		}
		internal[group] = struct{}{}
	}
	if namespaces == nil {
		namespaces = allNamespaceGroups{}
	}
	r.internalGroups = internal
	r.namespaceGroups = namespaces
	_, allInstalled := namespaces.(allNamespaceGroups)
	r.filterNamespaces = !allInstalled
	r.visibilityScoped = len(internal) > 0 || r.filterNamespaces
	return nil
}

// viewFor returns the view of the requester in ctx. A request whose path
// names a namespace (info.Namespace, which authorizeNamespace has already
// allowed) is filtered by that namespace; any other, including every
// discovery request, by the requester's own. info is nil for /openapi/v3,
// whose paths never name one.
func (r *GrafanaRouter) viewFor(ctx context.Context, info *request.RequestInfo) view {
	if !r.visibilityScoped {
		return view{}
	}
	// authenticate has set a requester; without one, the caller sees only
	// what everyone does.
	requester, err := identity.GetRequester(ctx)
	if err != nil || requester == nil {
		return view{}
	}
	v := view{internal: len(r.internalGroups) > 0 && requester.IsIdentityType(types.TypeAccessPolicy)}
	if r.filterNamespaces || r.customAPIs != nil {
		ns := requester.GetNamespace()
		if info != nil && info.Namespace != "" {
			ns = info.Namespace
		}
		if ns != "*" {
			v.namespace = ns
		}
	}
	return v
}

// visible reports whether a caller with view v may see group. When the
// namespace filter fails, the group is hidden: NamespaceGroups answers from
// its last-known-good state, so an error means it has none.
func (r *GrafanaRouter) visible(ctx context.Context, v view, group string) bool {
	if !r.visibilityScoped || group == discoveryGroup {
		return true
	}
	if _, internal := r.internalGroups[group]; internal && !v.internal {
		return false
	}
	if v.namespace == "" {
		return true
	}
	allowed, err := r.namespaceGroups.Allowed(ctx, v.namespace, group)
	if err != nil {
		r.filterFailures.warn(ctx, "router: hiding a group whose namespace filter failed", "group", group, "namespace", v.namespace, "err", err)
		return false
	}
	return allowed
}

// visibleRequest reports whether group exists for the caller. A CustomAPIs
// group exists only in its own namespace: no cluster-scoped resource paths, no
// lists across namespaces, no other namespace. Its group and version discovery
// name no namespace. info is nil for OpenAPI paths, which never name a
// namespace or resource.
func (r *GrafanaRouter) visibleRequest(ctx context.Context, info *request.RequestInfo, group string) bool {
	if group == "" {
		return true
	}
	if namespace, custom := r.customAPI(group); custom {
		if namespace == "" || !inNamespace(ctx, namespace) {
			return false
		}
		if info != nil && (info.Namespace != "" && info.Namespace != namespace || info.IsResourceRequest && info.Namespace == "") {
			return false
		}
	}
	return r.visible(ctx, r.viewFor(ctx, info), group)
}

// visibleBackends returns the backends v may see, in the same order.
func (r *GrafanaRouter) visibleBackends(ctx context.Context, v view, backends []Backend) []Backend {
	out := make([]Backend, 0, len(backends))
	for _, b := range backends {
		if r.visible(ctx, v, b.Group().Name) {
			out = append(out, b)
		}
	}
	return out
}

// Root documents depend on the namespace's current visibility. Build only the
// requested document; views without a namespace reuse the published documents.
func (r *GrafanaRouter) apiGroupListFor(ctx context.Context, v view) *cachedDoc {
	if v.namespace != "" {
		entry, visible := r.scopedViewDocs(ctx, v)
		return entry.groupList.get(func() cachedDoc { return buildAPIGroupList(ctx, visible) })
	}
	if v.internal {
		return r.internalAPIGroupList.Load()
	}
	return r.apiGroupList.Load()
}

func (r *GrafanaRouter) openAPIIndexFor(ctx context.Context, v view) *cachedDoc {
	if v.namespace != "" {
		entry, visible := r.scopedViewDocs(ctx, v)
		return entry.openAPI.get(func() cachedDoc { return buildOpenAPIV3Index(ctx, visible) })
	}
	if v.internal {
		return r.internalOpenAPIIndex.Load()
	}
	return r.openapiIndex.Load()
}

func (r *GrafanaRouter) rootBackendsFor(ctx context.Context, v view) []Backend {
	return append(r.visibleBackends(ctx, v, r.manifestDocs.Load().backends), r.customAPIBackends(ctx, v)...)
}

// indexDocsFor returns the markdown and HTML index for v. For a view with a
// namespace they are built once per set of visible groups.
func (r *GrafanaRouter) indexDocsFor(ctx context.Context, v view) (index, page *cachedDoc) {
	published := r.manifestDocs.Load()
	if v.namespace == "" {
		return published.indexDocs(v.internal)
	}
	// One snapshot and one visibility pass decide both the entry and what is
	// rendered into it. If either were read again inside the build, a reconcile
	// between the reads would leave an index of one set of groups under the key
	// of another, until that key changed.
	extra := r.customAPIBackends(ctx, v)
	visible := append(r.visibleBackends(ctx, v, published.backends), extra...)
	entry := r.viewDocs.entry(visible)
	entry.index.once.Do(func() {
		docs := r.mergeCustomAPIManifests(ctx, published, extra)
		markdown := []byte(renderManifestIndex(sortedManifestBackends(visible), docs.sources, docs.manifests))
		entry.index.index = newCachedDoc("text/markdown; charset=utf-8", markdown)
		entry.index.page = newCachedDoc("text/html; charset=utf-8", renderIndexHTML(markdown))
	})
	return &entry.index.index, &entry.index.page
}
