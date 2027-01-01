package scope

config: codegen: builtIn: true

plugin: apis: "scope.grafana.app": {
	versions: v0alpha1: goTypes: true
	kinds: {
		Scope: versions: v0alpha1: {}
		ScopeDashboardBinding: versions: v0alpha1: {}
		ScopeNavigation: versions: v0alpha1: {}
		ScopeNode: versions: v0alpha1: {}
	}
}
