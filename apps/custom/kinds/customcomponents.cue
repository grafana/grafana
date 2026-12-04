package kinds

// One component bundle per API version, named <api>.<version>.
customComponentsKind: {
	kind:         "CustomComponents"
	pluralName:   "CustomComponents"
	scope:        "Namespaced"
	folderScoped: false
	validation: operations: ["CREATE", "UPDATE", "DELETE"]
}

customComponentsv0alpha1: customComponentsKind & {
	schema: spec: {
		api:     string
		version: string
		schemas?: {...}
		responses?: {...}
		examples?: {...}
	}
}
