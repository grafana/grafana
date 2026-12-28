package router

import (
	"maps"
	"net/http"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	appmanifestv1alpha2 "github.com/grafana/grafana-app-sdk/app/appmanifest/v1alpha2"
	"github.com/grafana/grafana-app-sdk/app/manifestdata"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

// discoveryOpenAPIPath is the discovery group's entry in the /openapi/v3 index.
const discoveryOpenAPIPath = "apis/" + discoveryGroup + "/" + manifestDiscoveryVersion

// discoveryOpenAPIDoc is the OpenAPI v3 document of the discovery group,
// served at /openapi/v3/apis/discovery/v1alpha2 like any group version's.
var discoveryOpenAPIDoc = newJSONDoc(buildDiscoveryOpenAPI(appManifestSchemas()))

// appManifestSchemas returns the OpenAPI components of the AppManifest kind,
// from the app-sdk's own manifest. They reference each other as
// #/components/schemas/<name>; "AppManifest" is the object and "spec" its
// spec. nil when the app-sdk no longer ships them.
func appManifestSchemas() map[string]any {
	for _, version := range manifestdata.LocalManifest().ManifestData.Versions {
		if version.Name != appmanifestv1alpha2.APIVersion {
			continue
		}
		for _, kind := range version.Kinds {
			if kind.Kind == "AppManifest" && kind.Schema != nil {
				return maps.Clone(kind.Schema.AsOpenAPI3SchemasMap())
			}
		}
	}
	return nil
}

// buildDiscoveryOpenAPI builds the document from the AppManifest components.
// The objects carry no status, so the document leaves it out.
func buildDiscoveryOpenAPI(schemas map[string]any) map[string]any {
	if schemas == nil || schemas["spec"] == nil {
		schemas = map[string]any{"spec": map[string]any{"type": "object"}}
	}
	delete(schemas, "status")

	ref := func(name string) map[string]any {
		return map[string]any{"$ref": "#/components/schemas/" + name}
	}
	// kubectl finds a resource's schema by the kind its discovery reports,
	// which is in the discovery group, while the objects themselves are
	// apps.grafana.app.
	gvks := func(kind string) []map[string]string {
		return []map[string]string{
			{"group": discoveryGroup, "version": manifestDiscoveryVersion, "kind": kind},
			{"group": appmanifestv1alpha2.APIGroup, "version": appmanifestv1alpha2.APIVersion, "kind": kind},
		}
	}
	typeMeta := func(kind string) map[string]any {
		return map[string]any{
			"apiVersion": map[string]any{"type": "string", "description": "Always " + appmanifestv1alpha2.GroupVersion.String() + "."},
			"kind":       map[string]any{"type": "string", "description": "Always " + kind + "."},
		}
	}

	manifest := map[string]any{
		"type":                            "object",
		"description":                     "The app manifest of one served API group. Its name is the group.",
		"required":                        []string{"spec"},
		"properties":                      typeMeta("AppManifest"),
		"x-kubernetes-group-version-kind": gvks("AppManifest"),
	}
	manifest["properties"].(map[string]any)["metadata"] = ref("ObjectMeta")
	manifest["properties"].(map[string]any)["spec"] = ref("spec")
	schemas["AppManifest"] = manifest

	list := map[string]any{
		"type":                            "object",
		"description":                     "The app manifests of every served API group that has one.",
		"required":                        []string{"items"},
		"properties":                      typeMeta("AppManifestList"),
		"x-kubernetes-group-version-kind": gvks("AppManifestList"),
	}
	list["properties"].(map[string]any)["metadata"] = ref("ListMeta")
	list["properties"].(map[string]any)["items"] = map[string]any{"type": "array", "items": ref("AppManifest")}
	schemas["AppManifestList"] = list

	schemas["ObjectMeta"] = map[string]any{
		"type":       "object",
		"properties": map[string]any{"name": map[string]any{"type": "string", "description": "The API group the manifest describes."}},
	}
	schemas["ListMeta"] = map[string]any{"type": "object"}
	schemas["RouterStatus"] = map[string]any{
		"type":        "object",
		"description": "The router's live status, for debugging. Its shape may change between releases.",
	}
	addDefinitionSchemas(schemas, ref)

	textResponse := func(contentType, description string) map[string]any {
		return map[string]any{"200": map[string]any{
			"description": description,
			"content":     map[string]any{contentType: map[string]any{"schema": map[string]any{"type": "string"}}},
		}}
	}
	jsonResponse := func(description, schemaName string) map[string]any {
		return map[string]any{"200": map[string]any{
			"description": description,
			"content":     map[string]any{"application/json": map[string]any{"schema": ref(schemaName)}},
		}}
	}
	pathParameter := func(name, description string) map[string]any {
		return map[string]any{
			"name": name, "in": "path", "required": true,
			"description": description, "schema": map[string]any{"type": "string"},
		}
	}
	return map[string]any{
		"openapi": "3.0.0",
		"info": map[string]any{
			"title":       discoveryGroup + "/" + manifestDiscoveryVersion,
			"description": "The app manifests of the API groups this server routes.",
			"version":     manifestDiscoveryVersion,
		},
		"paths": map[string]any{
			manifestDiscoveryList: map[string]any{
				"get": map[string]any{
					"operationId": "listDiscoveryV1alpha2Manifest",
					"description": "List the app manifest of every served API group that has one.",
					"parameters": []map[string]any{
						{"name": "labelSelector", "in": "query", "description": "Select by label. Manifests have no labels.", "schema": map[string]any{"type": "string"}},
						{"name": "fieldSelector", "in": "query", "description": "Select by field. Only metadata.name, the API group, is supported.", "schema": map[string]any{"type": "string"}},
					},
					"tags":      []string{discoveryGroup + "_" + manifestDiscoveryVersion},
					"responses": jsonResponse("OK", "AppManifestList"),
				},
			},
			discoveryAgentsMD: map[string]any{
				"get": map[string]any{
					"operationId": "readDiscoveryV1alpha2Agents",
					"description": "Read the markdown index of every served API group, for agents: its kinds, resources, custom routes and OpenAPI documents.",
					"tags":        []string{discoveryGroup + "_" + manifestDiscoveryVersion},
					"responses":   textResponse("text/markdown", "The index, as markdown."),
				},
			},
			manifestDiscoveryStatus: map[string]any{
				"get": map[string]any{
					"operationId": "readDiscoveryV1alpha2Status",
					"description": "Read the router's live status: each served group's source, breaker, backend and caches.",
					"tags":        []string{discoveryGroup + "_" + manifestDiscoveryVersion},
					"responses":   jsonResponse("OK", "RouterStatus"),
				},
			},
			manifestDiscoveryGroups + "{name}": map[string]any{
				"parameters": []map[string]any{pathParameter("name", "The API group.")},
				"get": map[string]any{
					"operationId": "readDiscoveryV1alpha2Manifest",
					"description": "Read the app manifest of one API group.",
					"tags":        []string{discoveryGroup + "_" + manifestDiscoveryVersion},
					"responses":   jsonResponse("OK", "AppManifest"),
				},
			},
			definitionDiscoveryList: map[string]any{
				"get": map[string]any{
					"operationId": "listDiscoveryV1alpha2GroupSummary",
					"description": "List a summary of every served API group: its versions, and its kinds when the router knows them.",
					"tags":        []string{discoveryGroup + "_" + manifestDiscoveryVersion},
					"responses":   jsonResponse("OK", "GroupSummaryList"),
				},
			},
			pluginDiscoveryList: map[string]any{
				"get": map[string]any{
					"operationId": "listDiscoveryV1alpha2PluginSummary",
					"description": "List a summary of every plugin that serves API groups: its title, version and groups, whether it has a server, its background tasks, and the access and roles it declares.",
					"tags":        []string{discoveryGroup + "_" + manifestDiscoveryVersion},
					"responses":   jsonResponse("OK", "PluginSummaryList"),
				},
			},
			definitionDiscoveryGroups + "{group}": map[string]any{
				"parameters": []map[string]any{pathParameter("group", "The API group.")},
				"get": map[string]any{
					"operationId": "readDiscoveryV1alpha2GroupDefinition",
					"description": "Read the definition of one API group: its versions, kinds and custom routes. It has only versions when the router does not know the rest.",
					"tags":        []string{discoveryGroup + "_" + manifestDiscoveryVersion},
					"responses":   jsonResponse("OK", "GroupDefinition"),
				},
			},
			definitionDiscoveryGroups + "{group}/{kind}": map[string]any{
				"parameters": []map[string]any{
					pathParameter("group", "The API group."),
					pathParameter("kind", "The kind's name, such as Dashboard. Case matters."),
				},
				"get": map[string]any{
					"operationId": "readDiscoveryV1alpha2KindDefinition",
					"description": "Read the definition of one kind of an API group.",
					"tags":        []string{discoveryGroup + "_" + manifestDiscoveryVersion},
					"responses":   jsonResponse("OK", "KindDefinition"),
				},
			},
		},
		"components": map[string]any{"schemas": schemas},
	}
}

// addDefinitionSchemas adds the components of the group and plugin lists, and of the group
// and kind definitions. Only the top level of the definitions is described: the plugin SDK, which owns the format,
// ships no OpenAPI schema for it.
func addDefinitionSchemas(schemas map[string]any, ref func(string) map[string]any) {
	object := func(description string) map[string]any {
		return map[string]any{"type": "object", "description": description, "additionalProperties": true}
	}
	text := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	texts := func(description string) map[string]any {
		return map[string]any{"type": "array", "description": description, "items": map[string]any{"type": "string"}}
	}
	objects := func(description string) map[string]any {
		return map[string]any{"type": "array", "description": description, "items": map[string]any{"type": "object", "additionalProperties": true}}
	}
	count := func(description string) map[string]any {
		return map[string]any{"type": "integer", "description": description}
	}
	hook := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description, "enum": []hookRunner{hookScript, hookPlugin}}
	}
	schemas["GroupSummaryList"] = map[string]any{
		"type":        "object",
		"description": "The served API groups.",
		"required":    []string{"apiVersion", "kind", "items"},
		"properties": map[string]any{
			"apiVersion": text("Always " + discoveryGroupVersion.GroupVersion + "."),
			"kind":       text("Always GroupSummaryList."),
			"items":      map[string]any{"type": "array", "items": ref("GroupSummary")},
		},
	}
	schemas["PluginSummaryList"] = map[string]any{
		"type":        "object",
		"description": "The plugins that serve API groups.",
		"required":    []string{"apiVersion", "kind", "items"},
		"properties": map[string]any{
			"apiVersion": text("Always " + discoveryGroupVersion.GroupVersion + "."),
			"kind":       text("Always PluginSummaryList."),
			"items":      map[string]any{"type": "array", "items": ref("PluginSummary")},
		},
	}
	schemas["PluginSummary"] = map[string]any{
		"type":        "object",
		"description": "One plugin that serves API groups.",
		"required":    []string{"id", "groups"},
		"properties": map[string]any{
			"id":      text("The plugin's ID, as the group list has it."),
			"title":   text("The plugin's display name."),
			"version": text("The plugin's version. Absent when it has none, such as for an app that is part of Grafana."),
			"server":  map[string]any{"type": "boolean", "description": "True when the plugin has a server to call. A group needs it only when its backend's handler is plugin."},
			"runnables": map[string]any{
				"type":        "array",
				"description": "The plugin's background tasks. Absent when it has none.",
				"items": map[string]any{
					"type":     "object",
					"required": []string{"target"},
					"properties": map[string]any{
						"target":      text("The task's name, as a run target."),
						"description": text("What the task does."),
					},
				},
			},
			"groups": texts("The API groups it serves, by name."),
			"access": map[string]any{
				"type":        "object",
				"description": "The access the plugin asks for, as in its manifest. What it is granted can differ. Empty when it asks for nothing, and absent when that is not known.",
				"properties": map[string]any{
					"kinds":       objects("The kinds it asks to use as itself, and on behalf of a caller: each one's group, resource and actions."),
					"delegated":   objects("The kinds it asks to use only on behalf of a caller."),
					"permissions": objects("The legacy permissions it asks for: each one's action and scope."),
				},
			},
			"roles": map[string]any{
				"type":        "object",
				"description": "The roles the plugin declares for users, as in its manifest. Absent when it declares none, or that is not known.",
				"properties": map[string]any{
					"declare":  object("Each role's title, description and kinds, by name."),
					"bindings": object("The names of the roles that viewers, editors and admins get by default."),
				},
			},
		},
	}
	schemas["GroupSummary"] = map[string]any{
		"type":        "object",
		"description": "What one served API group has, without schemas or routes.",
		"required":    []string{"group", "plugin", "backend", "preferredVersion", "versions"},
		"properties": map[string]any{
			"group":  text("The API group."),
			"plugin": text("The ID of the plugin that serves the group. Empty when none does, or it is not known."),
			"backend": map[string]any{
				"type":        "object",
				"description": "What serves the group.",
				"required":    []string{"handler"},
				"properties": map[string]any{
					"handler": map[string]any{
						"type": "string",
						"enum": []string{processedByManaged, processedByPlugin, processedByProxy, processedByMixed, processedByEmbedded},
						"description": "Where requests are processed: by the router alone (managed); by the router, with some hooks or custom routes that need the plugin running (plugin); " +
							"by another server the router forwards to (proxy); by another server for some versions and Grafana's embedded API server for the rest (mixed); " +
							"or by the embedded API server, in the same process, which is temporary and only in single-tenant Grafana (embedded).",
					},
				},
			},
			"preferredVersion": text("The preferred version."),
			"versions":         texts("The served versions, as /apis lists them."),
			"routes": map[string]any{
				"type": "object",
				"description": "How many custom routes the group has, counting each method of a path. Versions can differ, so each is the highest count in any served version. " +
					"A count that is zero is left out. Absent when the group has none, or they are not known.",
				"properties": map[string]any{
					"cluster":    count("Routes outside a namespace."),
					"namespaced": count("Routes in a namespace."),
					"kind":       count("Routes below one object, such as its describe route, for all kinds together."),
				},
			},
			"kinds": map[string]any{
				"type":        "array",
				"description": "The kinds in the served versions, by name. Absent when the router does not know them.",
				"items": map[string]any{
					"type":     "object",
					"required": []string{"kind", "resource", "versions"},
					"properties": map[string]any{
						"kind":          text("The kind's name, such as Dashboard."),
						"resource":      text("The resource name in API paths."),
						"clusterScoped": map[string]any{"type": "boolean", "description": "True when the kind is cluster-scoped. Absent for a namespaced kind."},
						"versions":      texts("The served versions that have the kind."),
						"capabilities":  object("What the kind declares it supports, as in its definition. An absent field has its default."),
						"hooks": map[string]any{
							"type": "object",
							"description": "What runs each of the kind's hooks: a script the router runs itself, or the plugin. " +
								"It is plugin when any rule calls the plugin. Absent when the kind has no hooks.",
							"properties": map[string]any{
								"mutation":   hook("Hooks that change an object before it is stored."),
								"validation": hook("Hooks that check a request."),
								"conversion": hook("Hooks that convert an object between versions."),
							},
						},
					},
				},
			},
		},
	}
	schemas["GroupDefinition"] = map[string]any{
		"type":        "object",
		"description": "One served API group, as in the apis of a plugin manifest.",
		"required":    []string{"group", "versions"},
		"properties": map[string]any{
			"group":            text("The API group."),
			"preferredVersion": text("The preferred version. When absent, the latest of versions."),
			"versions": map[string]any{
				"type":        "array",
				"description": "The group's versions, in order.",
				"items": map[string]any{
					"type":                 "object",
					"required":             []string{"name"},
					"properties":           map[string]any{"name": text("The version, such as v1.")},
					"additionalProperties": true,
				},
			},
			"kinds": map[string]any{
				"type":                 "object",
				"description":          "The group's kinds, by name. Absent when the router does not know them.",
				"additionalProperties": ref("KindDefinition"),
			},
		},
	}
	schemas["KindDefinition"] = map[string]any{
		"type":                 "object",
		"description":          "One kind of an API group, without its hooks. Its name is its key in the group's kinds.",
		"required":             []string{"resource", "versions"},
		"additionalProperties": true,
		"properties": map[string]any{
			"resource":      text("The resource name in API paths."),
			"clusterScoped": object("Set when the kind is cluster-scoped. Absent for a namespaced kind."),
			"folderScoped":  map[string]any{"type": "boolean", "description": "Whether the kind's objects are in folders."},
			"versions": map[string]any{
				"type":                 "object",
				"description":          "The kind's schema and routes in each version that has it, by version.",
				"additionalProperties": object("The kind in one version."),
			},
			"capabilities": object("What the kind supports."),
		},
	}
}

// discoveryOpenAPIURL is the discovery group's /openapi/v3 index entry,
// cache-busted by the document's own content.
var discoveryOpenAPIURL = OpenAPIV3Prefix + "/" + discoveryOpenAPIPath + "?hash=" + strings.Trim(discoveryOpenAPIDoc.etag, `"`)

func discoveryOpenAPIEntry() (path, serverRelativeURL string) {
	return discoveryOpenAPIPath, discoveryOpenAPIURL
}

// serveDiscoveryOpenAPI serves the discovery group's OpenAPI document.
func serveDiscoveryOpenAPI(w http.ResponseWriter, req *http.Request, version string) {
	setRoute(req, routeOpenAPI)
	if version != manifestDiscoveryVersion {
		_ = errhttp.Write(req.Context(), apierrors.NewNotFound(schema.GroupResource{Group: discoveryGroup}, version), w)
		return
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "OpenAPI documents are read-only", http.StatusMethodNotAllowed)
		return
	}
	serveCachedDoc(w, req, &discoveryOpenAPIDoc)
}
