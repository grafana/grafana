// Code generated - EDITING IS FUTILE. DO NOT EDIT.

/**
 * JSON configuration schema for Grafana plugins
 * Converted from: https://github.com/grafana/grafana/blob/main/docs/sources/developers/plugins/plugin.schema.json
 */
export interface JSONData {
	// Unique name of the plugin
	id: string;
	// Plugin type
	type: "app" | "datasource" | "panel" | "renderer";
	// Human-readable name of the plugin
	name: string;
	// Metadata for the plugin
	info: Info;
	// Dependency information
	dependencies: Dependencies;
	// Optional fields
	alerting?: boolean;
	annotations?: boolean;
	autoEnabled?: boolean;
	backend?: boolean;
	buildMode?: string;
	builtIn?: boolean;
	category?: string;
	enterpriseFeatures?: EnterpriseFeatures;
	executable?: string;
	hideFromList?: boolean;
	// +listType=atomic
	includes?: Include[];
	logs?: boolean;
	metrics?: boolean;
	multiValueFilterOperators?: boolean;
	pascalName?: string;
	preload?: boolean;
	queryOptions?: QueryOptions;
	// +listType=atomic
	routes?: Route[];
	skipDataQuery?: boolean;
	// @alpha Suppress automatic starter queries without disabling explicit queries.
	skipDefaultQuery?: boolean;
	state?: "alpha" | "beta" | "stable" | "deprecated";
	streaming?: boolean;
	suggestions?: boolean;
	tracing?: boolean;
	iam?: IAM;
	// +listType=atomic
	roles?: Role[];
	extensions?: Extensions;
	// +listType=atomic
	languages?: string[];
	// Where the plugin appears in the settings hub. Authored by the plugin, so
	// the hub treats every value as untrusted.
	settings?: Settings;
}

export const defaultJSONData = (): JSONData => ({
	id: "",
	type: "app",
	name: "",
	info: defaultInfo(),
	dependencies: defaultDependencies(),
});

export interface Info {
	// Required fields
	// +listType=set
	keywords: string[];
	logos: {
		small: string;
		large: string;
	};
	updated: string;
	version: string;
	// Optional fields
	author?: {
		name?: string;
		email?: string;
		url?: string;
	};
	description?: string;
	build?: {
		time?: number;
		repo?: string;
		branch?: string;
		hash?: string;
		// Quoted to avoid conflict with CUE 'number' type
		number?: number;
		pr?: number;
		build?: number;
	};
	// +listType=atomic
	links?: {
		name?: string;
		url?: string;
		target?: "_blank" | "_self" | "_parent" | "_top";
	}[];
	// +listType=atomic
	screenshots?: {
		name?: string;
		path?: string;
	}[];
}

export const defaultInfo = (): Info => ({
	keywords: [],
	logos: {
	small: "",
	large: "",
},
	updated: "",
	version: "",
});

export interface Dependencies {
	// Required field
	grafanaDependency: string;
	// Optional fields
	grafanaVersion?: string;
	// +listType=set
	// +listMapKey=id
	plugins?: {
		id: string;
		type: "app" | "datasource" | "panel";
		name: string;
	}[];
	extensions?: {
		// +listType=set
		exposedComponents?: string[];
	};
}

export const defaultDependencies = (): Dependencies => ({
	grafanaDependency: "",
});

export interface EnterpriseFeatures {
	// Allow additional properties
	healthDiagnosticsErrors?: boolean;
}

export const defaultEnterpriseFeatures = (): EnterpriseFeatures => ({
	healthDiagnosticsErrors: false,
});

export interface Include {
	uid?: string;
	type?: "dashboard" | "page" | "panel" | "datasource";
	name?: string;
	component?: string;
	role?: "Admin" | "Editor" | "Viewer" | "None";
	action?: string;
	path?: string;
	addToNav?: boolean;
	defaultNav?: boolean;
	icon?: string;
}

export const defaultInclude = (): Include => ({
});

export interface QueryOptions {
	maxDataPoints?: boolean;
	minInterval?: boolean;
	cacheTimeout?: boolean;
}

export const defaultQueryOptions = (): QueryOptions => ({
});

export interface Route {
	path?: string;
	method?: string;
	url?: string;
	reqSignedIn?: boolean;
	reqRole?: string;
	reqAction?: string;
	// +listType=atomic
	headers?: {
		name: string;
		content: string;
	}[];
	body?: Record<string, any>;
	tokenAuth?: {
		url?: string;
		// +listType=set
		scopes?: string[];
		params?: {
			// Allow additional properties
			grant_type?: string;
			// Allow additional properties
			client_id?: string;
			// Allow additional properties
			client_secret?: string;
			// Allow additional properties
			resource?: string;
		};
	};
	jwtTokenAuth?: {
		url?: string;
		// +listType=set
		scopes?: string[];
		params?: {
			// Allow additional properties
			token_uri?: string;
			// Allow additional properties
			client_email?: string;
			// Allow additional properties
			private_key?: string;
		};
	};
	// +listType=atomic
	urlParams?: {
		name?: string;
		content?: string;
	}[];
}

export const defaultRoute = (): Route => ({
});

export interface IAM {
	// +listType=atomic
	permissions?: {
		action?: string;
		scope?: string;
	}[];
}

export const defaultIAM = (): IAM => ({
});

export interface Role {
	role?: {
		name?: string;
		description?: string;
		// +listType=atomic
		permissions?: {
			action?: string;
			scope?: string;
		}[];
	};
	// +listType=set
	grants?: string[];
}

export const defaultRole = (): Role => ({
});

export interface Extensions {
	// Bundled Markdown skills keyed by plugin-local slug.
	skills?: Record<string, {
		path: string;
	}>;
	// +listType=atomic
	addedComponents?: {
		// +listType=set
		targets: string[];
		title: string;
		description?: string;
	}[];
	// +listType=atomic
	addedLinks?: {
		// +listType=set
		targets: string[];
		title: string;
		description?: string;
	}[];
	// +listType=atomic
	addedFunctions?: {
		// +listType=set
		targets: string[];
		title: string;
		description?: string;
	}[];
	// +listType=set
	// +listMapKey=id
	exposedComponents?: {
		id: string;
		title?: string;
		description?: string;
	}[];
	// +listType=set
	// +listMapKey=id
	extensionPoints?: {
		id: string;
		title?: string;
		description?: string;
	}[];
}

export const defaultExtensions = (): Extensions => ({
});

/**
 * Placement of an app plugin in the settings hub. Only placement lives here;
 * the jsonData form is described by the plugin's schema/v0alpha1.json.
 */
export interface Settings {
	// Hub group: ai, observability, cost, incident, security or apps. Kept a
	// string so a newer group does not break older Grafana versions; the UI
	// lists a plugin with a group it does not know under Other apps (apps).
	group: string;
	// Defaults to the plugin name.
	title?: string;
	description?: string;
	icon?: string;
	// Lower first within the group.
	weight?: number;
	// +listType=atomic
	keywords?: string[];
	// The plugin ships schema/v0alpha1.json and wants the core-rendered form as
	// a destination.
	form?: boolean;
	// At most 10.
	// +listType=atomic
	sections?: SettingsSection[];
	// At most 100.
	// +listType=atomic
	pages?: SettingsPage[];
}

export const defaultSettings = (): Settings => ({
	group: "",
});

export interface SettingsSection {
	id: string;
	title: string;
}

export const defaultSettingsSection = (): SettingsSection => ({
	id: "",
	title: "",
});

/**
 * A hub destination: either a page the plugin owns (path) or an App Platform
 * object rendered by the core form (resource), exactly one of the two.
 */
export interface SettingsPage {
	// Unique within the plugin.
	id: string;
	title: string;
	// /a/<pluginId>... or /plugins/<pluginId>...
	path?: string;
	resource?: SettingsResourceRef;
	description?: string;
	// Id of one of the plugin's sections.
	section?: string;
	icon?: string;
	weight?: number;
	// +listType=atomic
	keywords?: string[];
	// RBAC actions, any of; a caller without one does not see the page.
	// +listType=atomic
	actions?: string[];
	role?: "Admin" | "Editor" | "Viewer";
	env?: "cloud" | "onprem";
	// At most 5 more prefixes of the plugin's own pages that belong to this page.
	// +listType=atomic
	paths?: string[];
}

export const defaultSettingsPage = (): SettingsPage => ({
	id: "",
	title: "",
});

export interface SettingsResourceRef {
	group: string;
	version: string;
	resource: string;
	name: string;
}

export const defaultSettingsResourceRef = (): SettingsResourceRef => ({
	group: "",
	version: "",
	resource: "",
	name: "",
});

export interface Spec {
	pluginJson: JSONData;
	class: "core" | "external";
	module: {
		path: string;
		hash?: string;
		loadingStrategy: "fetch" | "script";
	};
	baseURL: string;
	signature: {
		status: "internal" | "valid" | "invalid" | "modified" | "unsigned";
		type?: "grafana" | "commercial" | "community" | "private" | "private-glob";
		org?: string;
	};
	translations?: Record<string, string>;
	// +listType=atomic
	children?: string[];
	// +listType=atomic
	aliasIds?: string[];
}

export const defaultSpec = (): Spec => ({
	pluginJson: defaultJSONData(),
	class: "core",
	module: {
	path: "",
	loadingStrategy: "fetch",
},
	baseURL: "",
	signature: {
	status: "internal",
},
});

