package kinds

// A CustomKind declares a kind in the runtime API group of the CustomAPI it names.
// Its name must be <api>.<resource>, so a resource is unique within its API.
// Declared kinds are always namespaced.
customKindKind: {
	kind:         "CustomKind"
	pluralName:   "CustomKinds"
	scope:        "Namespaced"
	folderScoped: false
	validation: operations: ["CREATE", "UPDATE", "DELETE"]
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
			// admission declares the hooks the router sends to the plugin of the
			// CustomAPI, for writes of the declared kind's objects. Only allowed when
			// the CustomAPI has a plugin.
			admission?: #KindAdmission
		}
	}
}

#KindVersion: {
	// name is the version name. Only v0alpha1 is supported for now.
	name: string
	// schema is the OpenAPI v3 schema of the declared kind's spec.
	schema: {...}
}

// The hook the plugin runs for each operation on the kind's objects. Every hook
// is one admission review, whose answer accepts or refuses the write: validate
// runs it once the object is final, and mutate runs it earlier and also applies
// the object the plugin returns. An unset operation isn't sent to the plugin.
#KindAdmission: {
	create?: #AdmissionHook
	update?: #AdmissionHook
	// A delete has no incoming object to change, so admission refuses mutate.
	delete?: #AdmissionHook
}

#AdmissionHook: "validate" | "mutate"
