package kinds

// A CustomKind declares a kind in the runtime API group of the CustomAPI it names.
// Its name must be <resource>.<api>, so a resource is unique within its API.
// Declared kinds are always namespaced.
customKindKind: {
	kind:         "CustomKind"
	pluralName:   "CustomKinds"
	scope:        "Namespaced"
	folderScoped: false
	validation: operations: ["CREATE", "UPDATE"]
}

customKindv0alpha1: customKindKind & {
	schema: {
		spec: {
			// api is the name of a CustomAPI in the same namespace.
			// It is a DNS label of at most 15 characters. Fixed once created.
			api: string
			// kind is the declared kind's name, such as Widget. At most 31 characters.
			// Fixed once created.
			kind: string
			// resource is the lowercase plural name in the API path, such as widgets.
			// It is a DNS label of at most 31 characters. Fixed once created.
			resource: string
			// folderScoped places objects of the declared kind in folders. Not
			// supported yet: admission refuses true.
			folderScoped?: bool
			// versions the declared kind serves. Only v0alpha1 is supported for now.
			versions: [...#KindVersion]
		}
	}
}

#KindVersion: {
	// name is the version name. Only v0alpha1 is supported for now.
	name: string
	// schema is the OpenAPI v3 schema of the declared kind's spec.
	schema: {...}
}
