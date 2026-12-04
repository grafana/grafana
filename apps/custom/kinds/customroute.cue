package kinds

// A CustomRoute declares a route in the runtime API group of the CustomAPI it
// names, which the router sends to the CustomAPI's plugin. A CustomAPI without
// a plugin has nowhere to send it, so it can have no routes.
// Its name must be <route>.<api>, where route is a DNS label.
customRouteKind: {
	kind:         "CustomRoute"
	pluralName:   "CustomRoutes"
	scope:        "Namespaced"
	folderScoped: false
	validation: operations: ["CREATE", "UPDATE", "DELETE"]
}

customRoutev0alpha1: customRouteKind & {
	schema: {
		spec: {
			// api is the name of a CustomAPI in the same namespace, which must have a
			// plugin. Fixed once created.
			api: string
			// path is the route's path in the namespace, relative to
			// /apis/<group>/<version>/namespaces/<namespace>/, such as summary.
			// <resource>/{name}/<subresource> declares a subresource of a CustomKind
			// of the same API. Fixed once created.
			path: string
			// methods are the HTTP methods the route serves.
			methods: [...#RouteMethod]
			// summary describes the route in the API's OpenAPI document.
			summary?: string
		}
	}
}

#RouteMethod: "GET" | "POST" | "PUT" | "PATCH" | "DELETE"
