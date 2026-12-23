// Package manifestcompat maps plugin SDK groups to the app SDK model still used by Grafana.
package manifestcompat

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
)

// AppManifest expands shared kind properties into each version. Keep OpenAPI
// operations intact so proxy body templates retain their original numbers.
func AppManifest(group manifest.GroupDefinition) (*app.ManifestData, error) {
	if group.IsEmpty() {
		return nil, errors.New("the manifest has no data")
	}
	out := &app.ManifestData{Group: group.Group, PreferredVersion: group.PreferredVersion}
	for _, v := range group.Versions {
		if v.Rewrite != "" {
			// The host serves an identical version from the version it names.
			out.Versions = append(out.Versions, app.ManifestVersion{Name: v.Name, Rewrite: v.Rewrite})
			continue
		}
		paths, err := v.ResolvedPaths(group.Kinds)
		if err != nil {
			return nil, err
		}
		version := app.ManifestVersion{
			Name: v.Name, Served: v.Served,
			OpenAPI: app.ManifestVersionOpenAPI{Paths: paths, Components: app.ManifestVersionOpenAPIComponents(v.OpenAPI.Components)},
		}
		for _, name := range group.KindNamesForVersion(v.Name) {
			k := group.Kinds[name]
			kind, err := versionKind(name, v.Name, k)
			if err != nil {
				return nil, fmt.Errorf("%s/%s %s: %w", group.Group, v.Name, name, err)
			}
			if embed := k.Capabilities.Embed; embed != nil {
				if out.Embed == nil {
					out.Embed = map[string]app.ManifestResourceEmbed{}
				}
				out.Embed[k.Resource] = app.ManifestResourceEmbed(*embed)
			}
			version.Kinds = append(version.Kinds, kind)
		}
		out.Versions = append(out.Versions, version)
	}
	return out, nil
}

// VersionKind is one version of a kind as AppManifest declares it.
func VersionKind(name, version string, kind manifest.KindDefinition) (app.ManifestVersionKind, error) {
	if _, ok := kind.Versions[version]; !ok {
		return app.ManifestVersionKind{}, fmt.Errorf("kind %s has no version %s", name, version)
	}
	return versionKind(name, version, kind)
}

// AppManifests is AppManifest for each group, in order.
func AppManifests(groups []manifest.GroupDefinition) ([]*app.ManifestData, error) {
	out := make([]*app.ManifestData, 0, len(groups))
	for _, group := range groups {
		m, err := AppManifest(group)
		if err != nil {
			return nil, fmt.Errorf("group %s: %w", group.Group, err)
		}
		out = append(out, m)
	}
	return out, nil
}

func versionKind(name, version string, k manifest.KindDefinition) (app.ManifestVersionKind, error) {
	v := k.Versions[version]
	c := k.Capabilities
	out := app.ManifestVersionKind{
		Kind: name, Plural: k.Plural, Resource: k.Resource, Scope: "Namespaced",
		FolderScoped: k.FolderScoped, FixedNames: k.FixedNames, SelectableFields: v.SelectableFields,
		Storage: (*app.ManifestVersionKindStorage)(c.Storage),
		Search:  (*app.ManifestVersionKindSearch)(c.Search),
	}
	if k.ClusterScoped != nil {
		out.Scope = "Cluster"
		out.UserReadable = k.ClusterScoped.UserReadable
	}
	if v.Schema != nil {
		schema, err := app.VersionSchemaFromMap(maps.Clone(v.Schema.AsOpenAPI3SchemasMap()), name)
		if err != nil {
			return out, err
		}
		out.Schema = schema
	}
	if h := v.Health; h != nil {
		out.Health = &app.ManifestVersionKindHealth{Endpoint: h.Endpoint}
		if h.Details != nil {
			details, err := app.VersionSchemaFromMap(maps.Clone(h.Details.AsOpenAPI3SchemasMap()), "HealthCheckDetails")
			if err != nil {
				return out, fmt.Errorf("health details: %w", err)
			}
			out.Health.Details = details
		}
	}
	if q := v.Query; q != nil {
		out.Query = &app.ManifestVersionKindQuery{Endpoint: q.Endpoint}
	}
	for _, value := range v.SecureValues {
		out.SecureValues = append(out.SecureValues, app.ManifestVersionKindSecureValue(value))
	}
	for _, column := range v.AdditionalPrinterColumns {
		out.AdditionalPrinterColumns = append(out.AdditionalPrinterColumns, app.ManifestVersionKindAdditionalPrinterColumn(column))
	}
	for _, field := range v.SearchFields {
		out.SearchFields = append(out.SearchFields, app.ManifestVersionKindSearchField(field))
	}
	if v.Embed != nil {
		out.Embed = &app.ManifestVersionKindEmbed{}
		for _, field := range v.Embed.Fields {
			out.Embed.Fields = append(out.Embed.Fields, app.ManifestVersionKindEmbedField(field))
		}
	}
	if c.Provisioning != nil || c.UI != nil {
		out.Extensions = &app.ManifestVersionKindExtensions{Provisioning: (*app.ManifestVersionKindProvisioning)(c.Provisioning), UI: (*app.ManifestVersionKindUI)(c.UI)}
	}
	if n := k.NamingStrategy; n != nil {
		out.NamingStrategy = &app.ManifestKindNamingStrategy{Mode: n.Mode}
		if n.Owner != nil {
			owner := &app.ManifestKindNamingStrategyOwner{AllowOrgAdmin: n.Owner.AllowOrgAdmin}
			for _, o := range n.Owner.Owners {
				owner.Owners = append(owner.Owners, resource.Owner(o))
			}
			out.NamingStrategy.Owner = owner
		}
	}
	if err := applyHooks(&out, k.Hooks, version); err != nil {
		return out, err
	}
	return out, nil
}

// The app SDK can dispatch callbacks only. Never silently bypass a script or
// turn a version-specific conversion into a catch-all plugin call.
func applyHooks(out *app.ManifestVersionKind, hooks manifest.KindHooks, version string) error {
	for _, rule := range hooks.Conversions {
		if rule.Engine != "plugin" || rule.Source != "" || rule.Target != "" {
			return errors.New("conversion rule requires native plugin SDK hook execution")
		}
		out.Conversion = true
	}
	var admission app.AdmissionCapabilities
	if hooks.Mutation != nil {
		ops, err := operations(*hooks.Mutation, version)
		if err != nil {
			return err
		}
		if len(ops) > 0 {
			admission.Mutation = &app.MutationCapability{Operations: ops}
		}
	}
	for _, rule := range hooks.Validation {
		ops, err := operations(rule, version)
		if err != nil {
			return err
		}
		if len(ops) > 0 {
			if admission.Validation == nil {
				admission.Validation = &app.ValidationCapability{}
			}
			for _, op := range ops {
				if !slices.Contains(admission.Validation.Operations, op) {
					admission.Validation.Operations = append(admission.Validation.Operations, op)
				}
			}
		}
	}
	if admission.Validation != nil || admission.Mutation != nil {
		out.Admission = &admission
	}
	return nil
}

func operations(rule manifest.AdmissionHook, version string) ([]app.AdmissionOperation, error) {
	handler, ok := rule.Handler(version)
	if !ok {
		return nil, nil
	}
	if handler.Engine != "plugin" {
		return nil, errors.New("admission rule requires native plugin SDK hook execution")
	}
	var ops []app.AdmissionOperation
	for _, op := range rule.Operations {
		ops = append(ops, app.AdmissionOperation(op))
	}
	return ops, nil
}

// CoreAppManifest projects a built-in group's conversion rules as a single
// handler. The v3 installer compiles the original rules before serving them.
func CoreAppManifest(group manifest.GroupDefinition) (*app.ManifestData, error) {
	projected := group.DeepCopy()
	for name, kind := range projected.Kinds {
		if len(kind.Hooks.Conversions) > 0 {
			kind.Hooks.Conversions = []manifest.ObjectConversion{{Engine: "plugin"}}
			projected.Kinds[name] = kind
		}
	}
	md, err := AppManifest(projected)
	if err != nil {
		return nil, err
	}
	md.AppName, _, _ = strings.Cut(group.Group, ".")
	md.AppDisplayName = md.AppName
	return md, nil
}
