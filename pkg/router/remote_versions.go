package router

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The kube-aggregator overrides a group per version: an APIService names one
// group-version, so a version that the remote service doesn't serve stays with
// the local API server. The remote services replace the aggregator, but in the
// router one backend owns a group, so a remote service would take every
// version of a group from the embedded API server, including the versions it
// doesn't serve. CAP, for one, serves folder.grafana.app/v1 only, while stacks
// still call v1beta1.
//
// So the remote services loader marks its backends (remoteServiceBackend), and
// embeddedLoader joins each one with the embedded server's backend for the
// same group (versionSplitBackend): the group lists the versions of both, and
// each request goes to the backend that serves its version. Other sources still
// take every version of a group.

// remoteServiceBackend is a backend the remote services file mounts. It serves
// only the versions it lists, as the APIServices it replaces did.
type remoteServiceBackend struct{ *wrappedBackend }

// markRemoteService marks b as a remote services backend. A caller-scoped
// backend is left as it is: the marker can't forward that interface.
func markRemoteService(b Backend) Backend {
	if _, callerScoped := b.(CallerScopedDiscovery); callerScoped {
		return b
	}
	return remoteServiceBackend{&wrappedBackend{Backend: b, wrap: func(h http.Handler) http.Handler { return h }}}
}

func (remoteServiceBackend) servesOnlyItsVersions() {}

// splitVersions joins remote with the embedded server's backend for the same
// group when the embedded server serves versions that remote doesn't. It
// returns remote unchanged when remote is not a remote services backend, or
// when it serves every embedded version.
func splitVersions(remote Backend, embedded *embeddedBackend) Backend {
	if _, ok := remote.(interface{ servesOnlyItsVersions() }); !ok {
		return remote
	}
	remoteGroup := remote.Group()
	served := make(map[string]struct{}, len(remoteGroup.Versions))
	for _, v := range remoteGroup.Versions {
		served[v.Version] = struct{}{}
	}
	local := map[string]struct{}{}
	group := remoteGroup
	group.Versions = slices.Clone(remoteGroup.Versions)
	for _, v := range embedded.group.Versions {
		if _, ok := served[v.Version]; !ok {
			local[v.Version] = struct{}{}
			group.Versions = append(group.Versions, v)
		}
	}
	if len(local) == 0 {
		return remote
	}
	if group.PreferredVersion.Version == "" {
		group.PreferredVersion = embedded.group.PreferredVersion
	}
	return &versionSplitBackend{remote: remote, embedded: embedded, local: local, group: group}
}

// versionSplitBackend serves a remote service's group with the versions of it
// that only the embedded API server serves. The remote's versions come first,
// and its preferred version stays preferred.
type versionSplitBackend struct {
	remote   Backend
	embedded *embeddedBackend
	// local are the versions the embedded server serves and the remote doesn't.
	local map[string]struct{}
	group metav1.APIGroup
}

var (
	_ Backend                 = (*versionSplitBackend)(nil)
	_ DiscoveryProvider       = (*versionSplitBackend)(nil)
	_ GroupDefinitionProvider = (*versionSplitBackend)(nil)
	_ PluginStatusProvider    = (*versionSplitBackend)(nil)
)

func (b *versionSplitBackend) Group() metav1.APIGroup { return b.group }

// Source is the remote's: the group is mounted from the remote services file.
func (b *versionSplitBackend) Source() string { return b.remote.Source() }

func (b *versionSplitBackend) pluginBackend() *PluginBackend { return pluginBackendOf(b.remote) }

// processedBy is mixed only when the remote's versions are forwarded: a remote
// service can also be a plugin, whose API the router runs itself.
func (b *versionSplitBackend) processedBy() string {
	if remote := backendProcessedBy(b.remote); remote != processedByProxy {
		return remote
	}
	return processedByMixed
}

// Key changes with the remote's key. The embedded server's groups don't change
// once it has started, but its key is part of this one all the same.
func (b *versionSplitBackend) Key() string {
	return b.remote.Key() + "+" + b.embedded.Key()
}

func (b *versionSplitBackend) Load(ctx context.Context) (http.Handler, error) {
	remote, err := b.remote.Load(ctx)
	if err != nil {
		return nil, err
	}
	embedded, err := b.embedded.Load(ctx)
	if err != nil {
		return nil, err
	}
	doc, err := apiGroupDoc(b.group, b.Key())
	if err != nil {
		return nil, err
	}
	return &versionSplitHandler{
		remote: remote, embedded: embedded, local: b.local, groupDoc: doc,
		group: b.group.Name, localDiscovery: b.localVersionsDiscovery(),
	}, nil
}

// Discovery lists the remote's versions, then the embedded server's other
// versions, each with its own resources. Without the remote's discovery, it
// reports none, and the router asks the group's handler: /apis goes to the
// remote, and each version's /apis/<group>/<version> to its own backend.
func (b *versionSplitBackend) Discovery() (apidiscoveryv2.APIGroupDiscovery, bool) {
	provider, ok := b.remote.(DiscoveryProvider)
	if !ok {
		return apidiscoveryv2.APIGroupDiscovery{}, false
	}
	discovery, ok := provider.Discovery()
	if !ok {
		return apidiscoveryv2.APIGroupDiscovery{}, false
	}
	discovery.Versions = append(slices.Clone(discovery.Versions), b.localVersionsDiscovery()...)
	return discovery, true
}

// localVersionsDiscovery is the discovery of the versions only the embedded
// server serves, as it listed them at startup, in the group's order. A version
// it listed without resources is stale.
func (b *versionSplitBackend) localVersionsDiscovery() []apidiscoveryv2.APIVersionDiscovery {
	embedded, hasResources := b.embedded.Discovery()
	var versions []apidiscoveryv2.APIVersionDiscovery
	for _, v := range b.group.Versions {
		if _, ok := b.local[v.Version]; !ok {
			continue
		}
		version := apidiscoveryv2.APIVersionDiscovery{Version: v.Version, Freshness: apidiscoveryv2.DiscoveryFreshnessStale}
		if hasResources {
			if i := slices.IndexFunc(embedded.Versions, func(e apidiscoveryv2.APIVersionDiscovery) bool { return e.Version == v.Version }); i >= 0 {
				version = embedded.Versions[i]
			}
		}
		versions = append(versions, version)
	}
	return versions
}

// GroupDefinition implements [GroupDefinitionProvider] for the remote.
func (b *versionSplitBackend) GroupDefinition() (manifest.GroupDefinition, bool) {
	if p, ok := b.remote.(GroupDefinitionProvider); ok {
		return p.GroupDefinition()
	}
	return manifest.GroupDefinition{}, false
}

// PluginStatus implements [PluginStatusProvider] for the remote.
func (b *versionSplitBackend) PluginStatus() (PluginStatus, bool) {
	if p, ok := b.remote.(PluginStatusProvider); ok {
		return p.PluginStatus()
	}
	return PluginStatus{}, false
}

// apiGroupDoc is the /apis/<group> document for group.
func apiGroupDoc(group metav1.APIGroup, key string) (cachedDoc, error) {
	group.TypeMeta = metav1.TypeMeta{Kind: "APIGroup", APIVersion: "v1"}
	body, err := json.Marshal(group)
	if err != nil {
		return cachedDoc{}, fmt.Errorf("router: group %q: %w", group.Name, err)
	}
	return cachedDoc{body: body, etag: QuoteETag(hashHex(group.Name + "=" + key))}, nil
}

// versionSplitHandler sends each request for a version only the embedded
// server serves to the embedded server, and every other request to the remote.
// It answers /apis/<group> itself, since neither backend lists every version,
// and adds the embedded versions to the remote's /apis (splitDiscovery).
type versionSplitHandler struct {
	remote   http.Handler
	embedded http.Handler
	local    map[string]struct{}
	groupDoc cachedDoc

	group          string
	localDiscovery []apidiscoveryv2.APIVersionDiscovery
}

var _ RequestRouter = (*versionSplitHandler)(nil)

// HandlerFor implements [RequestRouter]. The embedded server bypasses the
// group breaker, so a failing remote never blocks the embedded versions.
func (h *versionSplitHandler) HandlerFor(req *http.Request) http.Handler {
	if req.URL.Path == APIsPrefix {
		return splitDiscovery{h}
	}
	version, groupRoot := requestedVersion(req.URL.Path)
	if groupRoot {
		return groupDocHandler{&h.groupDoc}
	}
	if _, ok := h.local[version]; ok {
		return h.embedded
	}
	return h.remote
}

// GroupHandler implements [RequestRouter]: the group is the remote's, and its
// breaker is the one the group reports.
func (h *versionSplitHandler) GroupHandler() http.Handler { return h.remote }

func (h *versionSplitHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	h.HandlerFor(req).ServeHTTP(w, req)
}

// splitDiscovery answers the group's aggregated discovery: the versions the
// remote serves as its /apis lists them, then the embedded server's others. The
// router asks for it only when the remote's resources aren't known up front,
// as for a backend nothing polls (NewAggregateBackend). Without it, the
// remote's answer would be complete without the embedded versions, which would
// drop out of discovery. Any other answer passes through unchanged, so the
// router falls back to reading each version from its own backend. It reaches
// the remote, so it keeps the group breaker.
type splitDiscovery struct{ h *versionSplitHandler }

func (d splitDiscovery) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	rec := NewCaptureWriter(maxDiscoveryDocBytes, nil)
	d.h.remote.ServeHTTP(rec, req)
	if rec.Overflowed() {
		// The remote's own status with no document, as the router's reader
		// sees an oversized one from any backend: it then reads each version
		// on its own, and the breaker doesn't count the remote's answer as a
		// failure.
		w.WriteHeader(rec.StatusCode())
		return
	}
	body := rec.Body()
	var list apidiscoveryv2.APIGroupDiscoveryList
	if rec.StatusCode() == http.StatusOK && json.Unmarshal(body, &list) == nil && list.Kind == "APIGroupDiscoveryList" {
		if i := slices.IndexFunc(list.Items, func(g apidiscoveryv2.APIGroupDiscovery) bool { return g.Name == d.h.group }); i >= 0 {
			// A version the remote serves but doesn't list is the embedded
			// server's, so its discovery is too.
			versions := slices.DeleteFunc(list.Items[i].Versions, func(v apidiscoveryv2.APIVersionDiscovery) bool {
				_, local := d.h.local[v.Version]
				return local
			})
			list.Items[i].Versions = append(versions, d.h.localDiscovery...)
			if merged, err := json.Marshal(list); err == nil {
				body = merged
			}
		}
	}
	maps.Copy(w.Header(), rec.Header())
	w.Header().Del("Content-Length")
	w.WriteHeader(rec.StatusCode())
	_, _ = w.Write(body)
}

// requestedVersion returns the version that path addresses, in /apis or
// /openapi/v3, or groupRoot for the group's own /apis/<group> document.
func requestedVersion(path string) (version string, groupRoot bool) {
	if _, version, ok := ParseOpenAPIGroupVersionPath(path); ok {
		return version, false
	}
	var buf [4]string
	parts := PathParts(path, buf[:0])
	if len(parts) < 2 || parts[0] != "apis" || parts[1] == "" {
		return "", false
	}
	if len(parts) == 2 || parts[2] == "" && len(parts) == 3 {
		return "", true
	}
	return parts[2], false
}

// groupDocHandler serves a synthesized /apis/<group> document. The router
// builds it, so it has no breaker.
type groupDocHandler struct{ doc *cachedDoc }

func (groupDocHandler) hasNoCircuitBreaker() {}

func (h groupDocHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "group discovery is read-only", http.StatusMethodNotAllowed)
		return
	}
	serveCachedDoc(w, req, h.doc)
}
