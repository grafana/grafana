package scope

config: codegen: builtIn: true

plugin: apis: "scope.grafana.app": {
	versions: v0alpha1: goTypes: "./pkg/apis/scope/v0alpha1"
	kinds: {
		Scope: versions: v0alpha1: {}
		ScopeDashboardBinding: versions: v0alpha1: {}
		ScopeNavigation: versions: v0alpha1: {}
		ScopeNode: versions: v0alpha1: {}
	}
}
