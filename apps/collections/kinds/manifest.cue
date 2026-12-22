package collections

plugin: apis: "collections.grafana.app": {
	versions: v1alpha1: codegen: goServer: true
	kinds: Stars: {
		pluralName:   "Stars"
		resource:     "stars"
		folderScoped: false
		namingStrategy: {mode: "owner", owner: {owners: ["user"], allowOrgAdmin: true}}
		capabilities: {storage: listKeys: false, search: endpoint: false}
		hooks: {
			validation: [{operations: ["CREATE", "UPDATE"], default: engine: "plugin"}]
			mutation: {operations: ["CREATE", "UPDATE"], default: engine: "plugin"}
		}
		versions: v1alpha1: starsV1alpha1
	}
}
