package appsettings

import (
	"fmt"
	"maps"

	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	sdkapp "github.com/grafana/grafana-plugin-sdk-go/v3/app"
	sdkopenapi "github.com/grafana/grafana-plugin-sdk-go/v3/openapi"
	sdkroutes "github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
)

func (b *Builder) GetOpenAPIDefinitions() common.GetOpenAPIDefinitions {
	return apppluginV0.GetOpenAPIDefinitions
}

func (b *Builder) settingsKind() (sdkapp.ManifestVersionKind, error) {
	kind := sdkapp.ManifestVersionKind{
		Kind: "Settings", Plural: "Settings", Resource: apppluginV0.APP_RESOURCE_NAME, Scope: "Namespaced",
		Health: &sdkapp.ManifestVersionKindHealth{Endpoint: new(true)},
	}
	if b.settings == nil {
		return kind, nil
	}
	for _, v := range b.settings.Versions {
		if v.Name != apppluginV0.VERSION || !v.Served {
			continue
		}
		for _, k := range v.Kinds {
			if k.Resource != kind.Resource {
				continue
			}
			for _, value := range k.SecureValues {
				kind.SecureValues = append(kind.SecureValues, sdkapp.ManifestVersionKindSecureValue(value))
			}
			// NewSettingsManifest synthesizes an unrestricted spec when none
			// is declared. Keep the SDK default and its example in that case.
			pluginSchema := b.schemas[v.Name]
			if k.Schema != nil && pluginSchema != nil && pluginSchema.SettingsSchema != nil && pluginSchema.SettingsSchema.Spec != nil {
				schema, err := sdkapp.VersionSchemaFromMap(k.Schema.AsOpenAPI3SchemasMap(), kind.Kind)
				if err != nil {
					return kind, fmt.Errorf("settings schema: %w", err)
				}
				kind.Schema = schema
			}
			return kind, nil
		}
	}
	return kind, nil
}

func (b *Builder) PostProcessOpenAPI(oas *spec3.OpenAPI) (*spec3.OpenAPI, error) {
	const version = apppluginV0.VERSION
	kind, err := b.settingsKind()
	if err != nil {
		return nil, err
	}

	// Publish only the compiled routes. A rejected or disabled proxy must
	// stay out of the document even when the manifest declares it.
	routes := b.settingsRoutes()
	paths := make(map[string]spec3.PathProps, len(routes.resources))
	maps.Copy(paths, routes.resources)
	if proxy := b.proxyRoutes(); proxy != nil {
		maps.Copy(paths, proxy.paths)
	}
	group := sdkapp.GroupDefinition{Group: b.group, Versions: []sdkapp.ManifestVersion{{
		Name: version, Served: true, Kinds: []sdkapp.ManifestVersionKind{kind},
		OpenAPI: sdkapp.ManifestVersionOpenAPI{Paths: paths, Components: sdkapp.ManifestVersionOpenAPIComponents(routes.components)},
	}}}
	info := b.pluginJSON.Info
	doc, err := sdkopenapi.Build(&group, version, sdkopenapi.BuildOptions{
		LegacyAppSettings: true,
		PluginID:          b.group,
		Description:       info.Description,
		PluginVersion:     info.Version,
		PluginBuildTime:   info.Build.Time,
		BuildVersion:      oas.Info.Version,
		ReportRouteProblem: func(p sdkroutes.Problem) {
			logger.Warn("skipping settings route in OpenAPI", "plugin", b.group, "reason", p.Error())
		},
	})
	if err != nil {
		return nil, err
	}
	if b.opts.ReadOnly {
		item := doc.Paths.Paths["/apis/"+b.group+"/"+version+"/namespaces/{namespace}/app/instance"]
		item.Put, item.Patch, item.Delete = nil, nil, nil
	}
	// Legacy schemas carry required flags that the manifest cannot express.
	if len(kind.SecureValues) > 0 {
		settings := doc.Components.Schemas[apppluginV0.Settings{}.OpenAPIModelName()]
		secure := settings.Properties["secure"]
		if schema := b.schemas[version]; schema != nil && schema.SettingsSchema != nil {
			for _, value := range schema.SettingsSchema.SecureValues {
				if value.Required {
					secure.Required = append(secure.Required, value.Key)
				}
			}
		}
		doc.Components.Schemas["SecureValues"] = &secure
		settings.Properties["secure"] = *spec.RefSchema("#/components/schemas/SecureValues")
	}
	return doc, nil
}
