package preferences

plugin: apis: "preferences.grafana.app": {
	preferredVersion: "v1"
	versions: {
		v1: {routes: namespaced: _mergedRoutes, codegen: goServer: true}
		v1alpha1: {rewrite: "v1"} // v1alpha1 and v1 are the same!
	}
	kinds: Preferences: {
		pluralName:   "Preferences"
		resource:     "preferences"
		folderScoped: false
		namingStrategy: {
			mode: "owner"
			owner: owners: ["namespace", "user", "team"]
		}
		fixedNames: ["merged"]
		capabilities: {
			storage:
				listKeys: false
			search:
				endpoint: false
		}
		hooks: validation: [{operations: ["CREATE", "UPDATE"], default: engine: "plugin"}]
		versions: {v1: preferences}
	}
}

_mergedRoutes: "/preferences/merged": GET: {
	operationId:        "mergedPreferences"
	description:        "Get preferences for the requester, merged with team and namespace defaults"
	allowMissingParent: true
	responseKind:       "Preferences"
}
