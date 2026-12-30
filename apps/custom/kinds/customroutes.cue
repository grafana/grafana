package kinds

// A CustomRoutes declares the routes of one version of a CustomAPI, in the
// shape of an app manifest version's openapi section, and the router sends
// them to the CustomAPI's plugin. A CustomAPI without a plugin has nowhere to
// send them, so it can have none.
// Its name must be <api>.<version>, so a version has one CustomRoutes.
customRoutesKind: {
	kind:         "CustomRoutes"
	pluralName:   "CustomRoutes"
	scope:        "Namespaced"
	folderScoped: false
	validation: operations: ["CREATE", "UPDATE", "DELETE"]
}

customRoutesv0alpha1: customRoutesKind & {
	schema: {
		spec: {
			// api is the name of a CustomAPI in the same namespace, which must have a
			// plugin. Fixed once created.
			api: string
			// version is the API version the routes are served in. Only v0alpha1 is
			// supported for now. Fixed once created.
			version: string
			// paths are OpenAPI 3.0 Path Items by path, relative to the version root,
			// such as /namespaces/{namespace}/summary. Every path must start with
			// /namespaces/{namespace}/. <resource>/{name}/<subresource> under it
			// declares a subresource of a CustomKind of the same API.
			paths?: {...}
			// components are the reusable OpenAPI schemas, responses and examples the
			// paths reference.
			components?: #RouteComponents
		}
	}
}

#RouteComponents: {
	schemas?: {...}
	responses?: {...}
	examples?: {...}
}
