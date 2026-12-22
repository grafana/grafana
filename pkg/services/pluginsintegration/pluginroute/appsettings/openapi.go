package appsettings

import (
	"fmt"
	"maps"
	"reflect"

	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	sdkopenapi "github.com/grafana/grafana-plugin-sdk-go/v3/openapi"
	sdkroutes "github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
)

func (b *Builder) GetOpenAPIDefinitions() common.GetOpenAPIDefinitions {
	return apppluginV0.GetOpenAPIDefinitions
}

func (b *Builder) settingsKind() (sdkmanifest.VersionedKindDefinition, error) {
	kind := sdkmanifest.VersionedKindDefinition{
		Health: &sdkmanifest.Health{Endpoint: new(true)},
	}
	if b.settings == nil {
		return kind, nil
	}
	for _, v := range b.settings.Versions {
		if v.Name != apppluginV0.VERSION || !v.Served {
			continue
		}
		for _, k := range v.Kinds {
			if k.Resource != apppluginV0.APP_RESOURCE_NAME {
				continue
			}
			for _, value := range k.SecureValues {
				kind.SecureValues = append(kind.SecureValues, sdkmanifest.SecureValue(value))
			}
			// The SDK derives an unrestricted spec when none
			// is declared. Keep the SDK default and its example in that case.
			if k.Schema != nil {
				raw := k.Schema.AsOpenAPI3SchemasMap()
				if len(raw) == 2 && reflect.DeepEqual(raw["spec"], map[string]any{"type": "object", "additionalProperties": true}) {
					return kind, nil
				}
				schema, err := sdkmanifest.RawSchemaFromMap(raw, "Settings")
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
	group := sdkmanifest.GroupDefinition{
		Group: b.group,
		Kinds: map[string]sdkmanifest.KindDefinition{"Settings": {
			Resource: apppluginV0.APP_RESOURCE_NAME, Plural: "Settings", FixedNames: []string{"instance"},
			Versions: map[string]sdkmanifest.VersionedKindDefinition{version: kind},
		}},
		Versions: []sdkmanifest.VersionDefinition{{
			Name: version, Served: true,
			OpenAPI: sdkmanifest.VersionOpenAPI{Paths: paths, Components: sdkmanifest.OpenAPIComponents(routes.components)},
		}},
	}
	info := b.pluginJSON.Info
	doc, err := sdkopenapi.Build(&group, version, sdkopenapi.BuildOptions{
		PluginID:        b.group,
		Description:     info.Description,
		PluginVersion:   info.Version,
		PluginBuildTime: info.Build.Time,
		BuildVersion:    oas.Info.Version,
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
