package kinds

// Each path belongs to one API; its methods are defined together in openapi.
// Its name must be <api>.<version>.<path-name>, where path-name is a DNS label.
customPathKind: {
	kind:         "CustomPath"
	pluralName:   "CustomPaths"
	scope:        "Namespaced"
	folderScoped: false
	validation: operations: ["CREATE", "UPDATE", "DELETE"]
}

customPathv0alpha1: customPathKind & {
	schema: spec: {
		api:     string
		version: string
		// Relative to the version root, including /namespaces/{namespace}/.
		path: string
		// An OpenAPI 3.0 Path Item, including its HTTP operations.
		openapi: {...}
	}
}
