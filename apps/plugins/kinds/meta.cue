package plugins

metaV0Alpha1: {
	kind:  "Meta"
	scope: "Namespaced"

	// Plugin metadata is read from the running instance rather than unified
	// storage, so a search would always come back empty.
	search: {
		endpoint: false
	}
	schema: {
		spec: {
			pluginJson: #JSONData
			class:      "core" | "external"
			module: {
				path:            string
				hash?:           string
				loadingStrategy: "fetch" | "script"
			}
			baseURL: string
			signature: {
				status: "internal" | "valid" | "invalid" | "modified" | "unsigned"
				type?:  "grafana" | "commercial" | "community" | "private" | "private-glob"
				org?:   string
			}
			translations?: [string]: string
			// +listType=atomic
			children?: [...string]
			// +listType=atomic
			aliasIds?: [...string]
		}
	}
}

// JSON configuration schema for Grafana plugins
// Converted from: https://github.com/grafana/grafana/blob/main/docs/sources/developers/plugins/plugin.schema.json
#JSONData: {
	// Unique name of the plugin
	id: string

	// Plugin type
	type: "app" | "datasource" | "panel" | "renderer"

	// Human-readable name of the plugin
	name: string

	// Metadata for the plugin
	info: #Info

	// Dependency information
	dependencies: #Dependencies

	// Optional fields
	alerting?:           bool
	annotations?:        bool
	autoEnabled?:        bool
	backend?:            bool
	buildMode?:          string
	builtIn?:            bool
	category?:           string
	enterpriseFeatures?: #EnterpriseFeatures
	executable?:         string
	hideFromList?:       bool
	// +listType=atomic
	includes?: [...#Include]
	logs?:                      bool
	metrics?:                   bool
	multiValueFilterOperators?: bool
	pascalName?:                string
	preload?:                   bool
	queryOptions?:              #QueryOptions
	// +listType=atomic
	routes?: [...#Route]
	skipDataQuery?: bool
	// @alpha Suppress automatic starter queries without disabling explicit queries.
	skipDefaultQuery?: bool
	state?:            "alpha" | "beta" | "stable" | "deprecated"
	streaming?:        bool
	suggestions?:      bool
	tracing?:          bool
	iam?:              #IAM
	// +listType=atomic
	roles?: [...#Role]
	extensions?: #Extensions
	// +listType=atomic
	languages?: [...string]
	// Where the plugin appears in the settings hub. Authored by the plugin, so
	// the hub treats every value as untrusted.
	settings?: #Settings
}

#Info: {
	// Required fields
	// +listType=set
	keywords: [...string]
	logos: {
		small: string
		large: string
	}
	updated: string
	version: string
	// Optional fields
	author?: {
		name?:  string
		email?: string
		url?:   string
	}
	description?: string
	build?: {
		time?:     number
		repo?:     string
		branch?:   string
		hash?:     string
		"number"?: number // Quoted to avoid conflict with CUE 'number' type
		pr?:       number
		build?:    number
	}
	// +listType=atomic
	links?: [...{
		name?:   string
		url?:    string
		target?: "_blank" | "_self" | "_parent" | "_top"
	}]
	// +listType=atomic
	screenshots?: [...{
		name?: string
		path?: string
	}]
}

#Dependencies: {
	// Required field
	grafanaDependency: string

	// Optional fields
	grafanaVersion?: string
	// +listType=set
	// +listMapKey=id
	plugins?: [...{
		id:   string
		type: "app" | "datasource" | "panel"
		name: string
	}]
	extensions?: {
		// +listType=set
		exposedComponents?: [...string]
	}
}

#EnterpriseFeatures: {
	healthDiagnosticsErrors?: bool | *false
	// Allow additional properties
	[string]: _
}

#Include: {
	uid?:        string
	type?:       "dashboard" | "page" | "panel" | "datasource"
	name?:       string
	component?:  string
	role?:       "Admin" | "Editor" | "Viewer" | "None"
	action?:     string
	path?:       string
	addToNav?:   bool
	defaultNav?: bool
	icon?:       string
}

#QueryOptions: {
	maxDataPoints?: bool
	minInterval?:   bool
	cacheTimeout?:  bool
}

#Route: {
	path?:        string
	method?:      string
	url?:         string
	reqSignedIn?: bool
	reqRole?:     string
	reqAction?:   string
	// +listType=atomic
	headers?: [...{
		name:    string
		content: string
	}]
	body?: [string]: _
	tokenAuth?: {
		url?: string
		// +listType=set
		scopes?: [...string]
		params?: {
			grant_type?:    string
			client_id?:     string
			client_secret?: string
			resource?:      string
			// Allow additional properties
			[string]: _
		}
	}
	jwtTokenAuth?: {
		url?: string
		// +listType=set
		scopes?: [...string]
		params?: {
			token_uri?:    string
			client_email?: string
			private_key?:  string
			// Allow additional properties
			[string]: _
		}
	}
	// +listType=atomic
	urlParams?: [...{
		name?:    string
		content?: string
	}]
}

#IAM: {
	// +listType=atomic
	permissions?: [...{
		action?: string
		scope?:  string
	}]
}

#Role: {
	role?: {
		name?:        string
		description?: string
		// +listType=atomic
		permissions?: [...{
			action?: string
			scope?:  string
		}]
	}
	// +listType=set
	grants?: [...string]
}

#Extensions: {
	// Bundled Markdown skills keyed by plugin-local slug.
	skills?: [string]: {
		path: string
	}
	// +listType=atomic
	addedComponents?: [...{
		// +listType=set
		targets: [...string]
		title:        string
		description?: string
	}]
	// +listType=atomic
	addedLinks?: [...{
		// +listType=set
		targets: [...string]
		title:        string
		description?: string
	}]
	// +listType=atomic
	addedFunctions?: [...{
		// +listType=set
		targets: [...string]
		title:        string
		description?: string
	}]
	// +listType=set
	// +listMapKey=id
	exposedComponents?: [...{
		id:           string
		title?:       string
		description?: string
	}]
	// +listType=set
	// +listMapKey=id
	extensionPoints?: [...{
		id:           string
		title?:       string
		description?: string
	}]
}

// Placement of an app plugin in the settings hub. Only placement lives here;
// the jsonData form is described by the plugin's schema/v0alpha1.json.
#Settings: {
	// Hub group: ai, observability, cost, incident, security or apps. Kept a
	// string so a newer group does not break older Grafana versions; the UI
	// lists a plugin with a group it does not know under Other apps (apps).
	group: string
	// Defaults to the plugin name.
	title?:       string
	description?: string
	icon?:        string
	// Lower first within the group.
	weight?: number
	// +listType=atomic
	keywords?: [...string]
	// The plugin ships schema/v0alpha1.json and wants the core-rendered form as
	// a destination.
	form?: bool
	// At most 10.
	// +listType=atomic
	sections?: [...#SettingsSection]
	// At most 100.
	// +listType=atomic
	pages?: [...#SettingsPage]
}

#SettingsSection: {
	id:    string & =~"^[a-z0-9][a-z0-9_-]*$"
	title: string
}

// A hub destination: either a page the plugin owns (path) or an App Platform
// object rendered by the core form (resource), exactly one of the two.
#SettingsPage: {
	// Unique within the plugin.
	id:    string & =~"^[a-z0-9][a-z0-9_-]*$"
	title: string
	// /a/<pluginId>... or /plugins/<pluginId>...
	path?:        string
	resource?:    #SettingsResourceRef
	description?: string
	// Id of one of the plugin's sections.
	section?: string
	icon?:    string
	weight?:  number
	// +listType=atomic
	keywords?: [...string]
	// RBAC actions, any of; a caller without one does not see the page.
	// +listType=atomic
	actions?: [...string]
	role?: "Admin" | "Editor" | "Viewer"
	env?:  "cloud" | "onprem"
	// At most 5 more prefixes of the plugin's own pages that belong to this page.
	// +listType=atomic
	paths?: [...string]
}

#SettingsResourceRef: {
	group:    string
	version:  string
	resource: string
	name:     string
}
