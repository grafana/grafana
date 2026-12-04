package kinds

// A CustomAPI declares a runtime API group, <name>.<namespace>.x.grafana.app,
// served only in its own namespace. The namespace is the Grafana namespace: default
// or org-<id> in OSS, stacks-<id> in Cloud. Its kinds are the CustomKinds that name it.
// Its name is a DNS label of at most 15 characters.
//
// A CustomAPI with a plugin is owned by that plugin: only the plugin's own
// identity may write it, its CustomKinds, CustomPaths and CustomComponents, and the router
// sends their admission hooks and routes to the plugin.
customAPIKind: {
	kind:         "CustomAPI"
	pluralName:   "CustomAPIs"
	scope:        "Namespaced"
	folderScoped: false
	validation: operations: ["CREATE", "UPDATE", "DELETE"]
}

customAPIv0alpha1: customAPIKind & {
	schema: {
		spec: {
			// title is the human-readable name of the API.
			title:        string
			description?: string
			// plugin is the ID of the plugin that owns the API, and that the router
			// sends its kinds' admission hooks and its routes to. Fixed once created.
			plugin?: string
		}
	}
}
