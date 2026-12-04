package kinds

// A CustomAPI declares a runtime API group, <name>.<namespace>.x.grafana.app,
// served only in its own namespace. The namespace is the Grafana namespace: default
// or org-<id> in OSS, stacks-<id> in Cloud. Its kinds are the CustomKinds that name it.
// Its name is a DNS label of at most 15 characters.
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
		}
	}
}
