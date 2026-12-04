package kinds

manifest: {
	appName:       "custom"
	groupOverride: "custom.grafana.app"

	versions: {
		"v0alpha1": v0alpha1
	}
	extraPermissions: {
		accessKinds: []
	}
	// The definitions' roles. Defining a schema adds an API to the whole
	// namespace, so only admins write by default; the writer role can be
	// granted to anyone else. A CustomAPI with a plugin, and its kinds, paths
	// and components, can only be written by that plugin, whatever the role.
	// Roles for runtime kinds come later, declared on their CustomAPI.
	roles: {
		"custom:reader": {
			title:       "Custom APIs reader"
			description: "Read the CustomAPI, CustomKind, CustomPath and CustomComponents definitions"
			kinds: [{kind: "CustomAPI", permissionSet: "viewer"}, {kind: "CustomKind", permissionSet: "viewer"}, {kind: "CustomPath", permissionSet: "viewer"}, {kind: "CustomComponents", permissionSet: "viewer"}]
		}
		"custom:writer": {
			title:       "Custom APIs writer"
			description: "Define custom APIs and the kinds, paths and components they serve"
			kinds: [{kind: "CustomAPI", permissionSet: "editor"}, {kind: "CustomKind", permissionSet: "editor"}, {kind: "CustomPath", permissionSet: "editor"}, {kind: "CustomComponents", permissionSet: "editor"}]
		}
	}
	roleBindings: {
		viewer: ["custom:reader"]
		admin: ["custom:writer"]
	}
}

v0alpha1: {
	kinds: [customAPIv0alpha1, customKindv0alpha1, customPathv0alpha1, customComponentsv0alpha1]
	// Served by the router, with [router] custom_apis_enabled.
	served: true
	codegen: {
		ts: {
			enabled: false
		}
		go: {
			enabled: true
		}
	}
}
