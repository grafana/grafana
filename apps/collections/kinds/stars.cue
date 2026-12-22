package collections

starsV1alpha1: {
	routes: {
		"/update/{group}/{kind}/{id}": {
			"PUT": {
				operationId:        "addStar"
				description:        "Add a starred item"
				response:           _status
				allowMissingParent: true
				request: parameters: _itemParams
			}
			"DELETE": {
				operationId:        "removeStar"
				description:        "Remove a starred item"
				response:           _status
				allowMissingParent: true
				request: parameters: _itemParams
			}
		}
	}
	_status: {
		apiVersion: string
		kind:       string
		metadata: {}
		status: string
		code:   int32
	}
	_itemParams: [
		{
			name:        "group"
			in:          "path"
			description: "API group for stared item"
			example:     "dashboard.grafana.app"
		},
		{
			name:        "kind"
			in:          "path"
			description: "Kind for stared item"
			example:     "Dashboard"
		},
		{
			name:        "id"
			in:          "path"
			description: "The k8s name for the selected item"
		},
	]
	schema: {
		#Resource: {
			group: string
			kind:  string

			// The set of resources
			// +listType=set
			names: [...string]
		}
		spec: {
			resource: [...#Resource]
		}
	}
}
