package appsettings

import (
	"fmt"
	"maps"
	"reflect"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	sdkopenapi "github.com/grafana/grafana-plugin-sdk-go/v3/openapi"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"
)

func (b *Builder) GetOpenAPIDefinitions() common.GetOpenAPIDefinitions {
	return apppluginV0.GetOpenAPIDefinitions
}

func (b *Builder) settingsKind() (manifest.VersionedKindDefinition, error) {
	kind := manifest.VersionedKindDefinition{
		Health: &manifest.Health{Endpoint: new(true)},
	}
	if b.settings == nil {
		return kind, nil
	}
	for _, v := range b.settings.Versions {
		if v.Name != apppluginV0.VERSION || !v.Served {
			continue
		}
		for _, name := range b.settings.KindNamesForVersion(v.Name) {
			k := b.settings.Kinds[name]
			if k.Resource != apppluginV0.APP_RESOURCE_NAME {
				continue
			}
			declared := k.Versions[v.Name]
			kind.SecureValues = append(kind.SecureValues, declared.SecureValues...)
			// The SDK derives an unrestricted spec when none
			// is declared. Keep the SDK default and its example in that case.
			if declared.Schema != nil {
				raw := declared.Schema.AsOpenAPI3SchemasMap()
				if len(raw) == 2 && reflect.DeepEqual(raw["spec"], map[string]any{"type": "object", "additionalProperties": true}) {
					return kind, nil
				}
				schema, err := manifest.RawSchemaFromMap(raw, "Settings")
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
	settings := b.settingsRoutes()
	paths := make(map[string]spec3.PathProps, len(settings.resources))
	maps.Copy(paths, settings.resources)
	if proxy := b.proxyRoutes(); proxy != nil {
		maps.Copy(paths, proxy.paths)
	}
	group := manifest.GroupDefinition{
		Group: b.group,
		Kinds: map[string]manifest.KindDefinition{"Settings": {
			Resource: apppluginV0.APP_RESOURCE_NAME, Plural: "Settings", FixedNames: []string{"instance"},
			Versions: map[string]manifest.VersionedKindDefinition{version: kind},
		}},
		Versions: []manifest.VersionDefinition{{
			Name: version, Served: true,
			OpenAPI: manifest.VersionOpenAPI{Paths: paths, Components: settings.components},
		}},
	}
	info := b.pluginJSON.Info
	doc, err := sdkopenapi.Build(&group, version, sdkopenapi.BuildOptions{
		PluginID:        b.group,
		Description:     info.Description,
		PluginVersion:   info.Version,
		PluginBuildTime: info.Build.Time,
		BuildVersion:    oas.Info.Version,
		ReportRouteProblem: func(p routes.Problem) {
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
