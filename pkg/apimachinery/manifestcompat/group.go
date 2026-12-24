package manifestcompat

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	sdkresource "github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"k8s.io/kube-openapi/pkg/spec3"
)

// GroupDefinition reads an app SDK manifest as the plugin SDK group it
// declares. It is the inverse of [AppManifest], for hosts that serve
// GroupDefinitions and still load AppManifests. Unlike the app SDK's
// pluginmanifest import, it neither checks plugin ownership of the group nor
// validates the group, so a caller keeps its own rules for what it serves.
//
// A plugin SDK kind shares its scope, capabilities and hooks across versions,
// so a kind whose versions disagree on them is refused rather than served
// with one version's properties. Folder scope is the exception: the kind is
// folder scoped when any version is, since its objects may already be in
// folders. Validation and mutation may each apply to a subset of versions,
// with the same operations for each hook. Migrate deprecated version routes
// to OpenAPI paths before calling GroupDefinition.
func GroupDefinition(m *app.ManifestData) (manifest.GroupDefinition, error) {
	if m == nil || m.IsEmpty() {
		return manifest.GroupDefinition{}, errors.New("the manifest has no data")
	}
	out := manifest.GroupDefinition{Group: m.Group, PreferredVersion: m.PreferredVersion}
	kinds := map[string]*kindVersions{}
	for _, v := range m.Versions {
		routes := v.Routes //nolint:staticcheck // SA1019: only checked, to refuse routes that were not migrated.
		if len(routes.Cluster) > 0 || len(routes.Namespaced) > 0 || len(routes.Schemas) > 0 {
			return manifest.GroupDefinition{}, fmt.Errorf("version %s still has deprecated routes; migrate them to the OpenAPI paths first", v.Name)
		}
		out.Versions = append(out.Versions, manifest.VersionDefinition{
			Name: v.Name, Rewrite: v.Rewrite, Served: v.Served,
			OpenAPI: manifest.VersionOpenAPI{
				Paths:      maps.Clone(v.OpenAPI.Paths),
				Components: manifest.OpenAPIComponents(v.OpenAPI.Components),
			},
		})
		for _, k := range v.Kinds {
			shared, entry, err := kindDefinition(m, k)
			if err != nil {
				return manifest.GroupDefinition{}, fmt.Errorf("%s/%s %s: %w", m.Group, v.Name, k.Kind, err)
			}
			kv, ok := kinds[k.Kind]
			if !ok {
				kv = &kindVersions{shared: shared, versions: map[string]manifest.VersionedKindDefinition{}}
				kinds[k.Kind] = kv
			} else if err := kv.agree(shared); err != nil {
				return manifest.GroupDefinition{}, fmt.Errorf("%s/%s %s: %w", m.Group, v.Name, k.Kind, err)
			}
			if _, duplicate := kv.versions[v.Name]; duplicate {
				return manifest.GroupDefinition{}, fmt.Errorf("%s/%s: kind %s is declared more than once", m.Group, v.Name, k.Kind)
			}
			kv.versions[v.Name] = entry
			if err := kv.addAdmission(v.Name, k.Admission); err != nil {
				return manifest.GroupDefinition{}, fmt.Errorf("%s/%s %s: %w", m.Group, v.Name, k.Kind, err)
			}
		}
	}
	if len(kinds) > 0 {
		out.Kinds = make(map[string]manifest.KindDefinition, len(kinds))
	}
	for name, kind := range kinds {
		out.Kinds[name] = kind.definition()
	}
	return out, nil
}

// kindVersions collects one kind across the versions that declare it.
type kindVersions struct {
	shared               manifest.KindDefinition
	validation, mutation admissionVersions
	versions             map[string]manifest.VersionedKindDefinition
}

// agree checks that another version declares the kind as the first one did.
// The kind is folder scoped when any version is.
func (k *kindVersions) agree(shared manifest.KindDefinition) error {
	if !reflect.DeepEqual(k.shared.FolderScoped, shared.FolderScoped) {
		folderScoped := isFolderScoped(k.shared.FolderScoped) || isFolderScoped(shared.FolderScoped)
		k.shared.FolderScoped = &folderScoped
		if k.shared.ClusterScoped != nil {
			// Folders hold only namespaced objects.
			k.shared.FolderScoped = nil
		}
	}
	shared.FolderScoped = k.shared.FolderScoped
	if !reflect.DeepEqual(k.shared, shared) {
		return errors.New("its resource, scope, capabilities and conversion must be the same in every version")
	}
	return nil
}

// isFolderScoped reads a kind's folder scope: unset means folder scoped.
func isFolderScoped(folderScoped *bool) bool {
	return folderScoped == nil || *folderScoped
}

// Admission depends on the operations present. Preserve their declared
// order for export and keep duplicates visible to validation.
func sameOperations(a, b []app.AdmissionOperation) bool {
	if slices.Equal(a, b) {
		return true
	}
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

type admissionVersions struct {
	operations []app.AdmissionOperation
	versions   []string
}

func (a *admissionVersions) add(version string, ops []app.AdmissionOperation) error {
	if len(a.operations) == 0 {
		a.operations = ops
	} else if !sameOperations(a.operations, ops) {
		return errors.New("admission operations must be the same in every version that declares the hook")
	}
	a.versions = append(a.versions, version)
	return nil
}

func (k *kindVersions) addAdmission(version string, a *app.AdmissionCapabilities) error {
	if a == nil {
		return nil
	}
	if a.SupportsAnyValidation() {
		if err := k.validation.add(version, a.Validation.Operations); err != nil {
			return fmt.Errorf("validation: %w", err)
		}
	}
	if a.SupportsAnyMutation() {
		if err := k.mutation.add(version, a.Mutation.Operations); err != nil {
			return fmt.Errorf("mutation: %w", err)
		}
	}
	return nil
}

func (a admissionVersions) hook(total int) manifest.AdmissionHook {
	h := manifest.AdmissionHook{}
	for _, op := range a.operations {
		h.Operations = append(h.Operations, manifest.AdmissionOperation(op))
	}
	plugin := manifest.HookHandler{Engine: "plugin"}
	if len(a.versions) == total {
		h.Default = &plugin
	} else {
		h.Versions = make(map[string]manifest.HookHandler, len(a.versions))
		for _, v := range a.versions {
			h.Versions[v] = plugin
		}
	}
	return h
}

func (k *kindVersions) definition() manifest.KindDefinition {
	out := k.shared
	out.Versions = k.versions
	if len(k.validation.versions) > 0 {
		out.Hooks.Validation = []manifest.AdmissionHook{k.validation.hook(len(k.versions))}
	}
	if len(k.mutation.versions) > 0 {
		out.Hooks.Mutation = new(k.mutation.hook(len(k.versions)))
	}
	return out
}

// kindDefinition splits a version's kind into what the plugin SDK shares
// across versions, without its versions or admission, and what it keeps per
// version.
func kindDefinition(m *app.ManifestData, k app.ManifestVersionKind) (manifest.KindDefinition, manifest.VersionedKindDefinition, error) {
	if k.Resource == "" {
		k.Resource = strings.ToLower(k.Plural)
	}
	shared := manifest.KindDefinition{
		Resource: k.Resource, Plural: k.Plural,
		FolderScoped: k.FolderScoped, FixedNames: slices.Clone(k.FixedNames),
		Capabilities: manifest.KindCapabilities{
			Storage: (*manifest.Storage)(k.Storage),
			Search:  (*manifest.Search)(k.Search),
		},
	}
	if k.Scope == "Cluster" {
		shared.ClusterScoped = &manifest.ClusterScopedKind{UserReadable: k.UserReadable}
	}
	if e := k.Extensions; e != nil {
		shared.Capabilities.Provisioning = (*manifest.Provisioning)(e.Provisioning)
		shared.Capabilities.UI = (*manifest.UI)(e.UI)
	}
	if embed, ok := m.Embed[k.Resource]; ok {
		shared.Capabilities.Embed = new(manifest.ResourceEmbed(embed))
	}
	if n := k.NamingStrategy; n != nil {
		shared.NamingStrategy = &manifest.NamingStrategy{Mode: n.Mode}
		if n.Owner != nil {
			owner := &manifest.OwnerNamingStrategy{AllowOrgAdmin: n.Owner.AllowOrgAdmin}
			for _, o := range n.Owner.Owners {
				owner.Owners = append(owner.Owners, sdkresource.Owner(o))
			}
			shared.NamingStrategy.Owner = owner
		}
	}
	if k.Conversion {
		shared.Hooks.Conversions = []manifest.ObjectConversion{{Engine: "plugin"}}
	}

	entry := manifest.VersionedKindDefinition{
		SelectableFields: slices.Clone(k.SelectableFields),
		Routes:           cloneRoutes(k.Routes),
	}
	if k.Schema != nil {
		schema, err := manifest.RawSchemaFromMap(k.Schema.AsOpenAPI3SchemasMap(), k.Kind)
		if err != nil {
			return shared, entry, fmt.Errorf("schema: %w", err)
		}
		entry.Schema = schema
	}
	if h := k.Health; h != nil {
		entry.Health = &manifest.Health{Endpoint: h.Endpoint}
		if h.Details != nil {
			details, err := manifest.RawSchemaFromMap(h.Details.AsOpenAPI3SchemasMap(), "HealthCheckDetails")
			if err != nil {
				return shared, entry, fmt.Errorf("health details: %w", err)
			}
			entry.Health.Details = details
		}
	}
	if q := k.Query; q != nil {
		entry.Query = &manifest.Query{Endpoint: q.Endpoint}
	}
	for _, value := range k.SecureValues {
		entry.SecureValues = append(entry.SecureValues, manifest.SecureValue(value))
	}
	for _, column := range k.AdditionalPrinterColumns {
		entry.AdditionalPrinterColumns = append(entry.AdditionalPrinterColumns, manifest.AdditionalPrinterColumn(column))
	}
	for _, field := range k.SearchFields {
		entry.SearchFields = append(entry.SearchFields, manifest.SearchField(field))
	}
	if k.Embed != nil {
		entry.Embed = &manifest.Embed{}
		for _, field := range k.Embed.Fields {
			entry.Embed.Fields = append(entry.Embed.Fields, manifest.EmbedField(field))
		}
	}
	return shared, entry, nil
}

func cloneRoutes(routes map[string]spec3.PathProps) map[string]spec3.PathProps {
	if len(routes) == 0 {
		return nil
	}
	return maps.Clone(routes)
}
