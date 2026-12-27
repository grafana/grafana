package definition

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/app/pluginmanifest"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"k8s.io/kube-openapi/pkg/spec3"
)

// placeholderOperationID marks an operationId that GroupFromAppManifest gives
// an operation that has none, and takes away again after converting.
const placeholderOperationID = "grafana-unnamed-route:"

// GroupFromAppManifest converts m to the v3 group it declares with app-sdk, and
// keeps four things app-sdk would change:
//
//   - A manifest that serves no version converts, to a group that serves
//     none, so a caller can tell it has nothing to route. Its preferred
//     version is dropped, which app-sdk would refuse as unserved.
//   - A kind whose resource or scope differs between versions is refused.
//     app-sdk takes the first version's, which would serve the other versions
//     at a resource their operator does not.
//   - A custom route without an operationId is still served. app-sdk refuses a
//     whole group with one, so each gets a placeholder operationId for the
//     conversion, which is then cleared.
//   - A kind version without a schema still has none, so it is served with the
//     plugin SDK's default schema. app-sdk gives it an empty one, which names
//     no kind.
func GroupFromAppManifest(m *app.ManifestData) (manifest.GroupDefinition, error) {
	if m == nil {
		return manifest.GroupDefinition{}, errors.New("the AppManifest is missing")
	}
	if err := kindsAgreeAcrossVersions(m); err != nil {
		return manifest.GroupDefinition{}, err
	}
	converted := withPlaceholderOperationIDs(*m)
	if !servesAnyVersion(converted) {
		converted.PreferredVersion = ""
	}
	group, err := pluginmanifest.GroupFromAppManifest(converted)
	if err != nil {
		return manifest.GroupDefinition{}, err
	}
	for i := range group.Versions {
		clearPlaceholderOperationIDs(group.Versions[i].OpenAPI.Paths)
	}
	for name, kind := range group.Kinds {
		for version, def := range kind.Versions {
			clearPlaceholderOperationIDs(def.Routes)
			if def.Schema != nil && len(*def.Schema) == 0 {
				def.Schema = nil
			}
			kind.Versions[version] = def
		}
		group.Kinds[name] = kind
	}
	return group, nil
}

func servesAnyVersion(m app.ManifestData) bool {
	for _, v := range m.Versions {
		if v.Served {
			return true
		}
	}
	return false
}

func kindsAgreeAcrossVersions(m *app.ManifestData) error {
	type shape struct{ resource, scope string }
	seen := map[string]shape{}
	for _, v := range m.Versions {
		for _, k := range v.Kinds {
			resource := k.Resource
			if resource == "" {
				resource = strings.ToLower(k.Plural)
			}
			got := shape{resource: resource, scope: k.Scope}
			if first, ok := seen[k.Kind]; ok && first != got {
				return fmt.Errorf("kind %q: its resource and scope must be the same in every version", k.Kind)
			}
			seen[k.Kind] = got
		}
	}
	return nil
}

// withPlaceholderOperationIDs is m with a placeholder operationId on each
// custom route operation that has none. m is not changed.
func withPlaceholderOperationIDs(m app.ManifestData) app.ManifestData {
	m.Versions = append([]app.ManifestVersion(nil), m.Versions...)
	for i := range m.Versions {
		v := &m.Versions[i]
		v.OpenAPI.Paths = withOperationIDs(v.OpenAPI.Paths)
		v.Routes.Namespaced = withOperationIDs(v.Routes.Namespaced) //nolint:staticcheck // SA1019: older manifests still declare these.
		v.Routes.Cluster = withOperationIDs(v.Routes.Cluster)       //nolint:staticcheck // SA1019: as above.
		v.Kinds = append([]app.ManifestVersionKind(nil), v.Kinds...)
		for j := range v.Kinds {
			v.Kinds[j].Routes = withOperationIDs(v.Kinds[j].Routes)
		}
	}
	return m
}

// withOperationIDs is paths with a placeholder operationId on each operation
// that has none, or paths itself when every operation has one.
func withOperationIDs(paths map[string]spec3.PathProps) map[string]spec3.PathProps {
	var out map[string]spec3.PathProps
	for path, props := range paths {
		changed := false
		for method, op := range operationSlots(&props) {
			if *op == nil || strings.TrimSpace((*op).OperationId) != "" {
				continue
			}
			named := **op
			named.OperationId = placeholderOperationID + method + " " + path
			*op = &named
			changed = true
		}
		if !changed {
			continue
		}
		if out == nil {
			out = maps.Clone(paths)
		}
		out[path] = props
	}
	if out == nil {
		return paths
	}
	return out
}

func clearPlaceholderOperationIDs(paths map[string]spec3.PathProps) {
	for _, props := range paths {
		for _, op := range operationSlots(&props) {
			if *op != nil && strings.HasPrefix((*op).OperationId, placeholderOperationID) {
				(*op).OperationId = ""
			}
		}
	}
}

func operationSlots(props *spec3.PathProps) map[string]**spec3.Operation {
	return map[string]**spec3.Operation{
		http.MethodGet: &props.Get, http.MethodPut: &props.Put, http.MethodPost: &props.Post,
		http.MethodDelete: &props.Delete, http.MethodOptions: &props.Options, http.MethodHead: &props.Head,
		http.MethodPatch: &props.Patch, http.MethodTrace: &props.Trace,
	}
}
