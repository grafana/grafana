package userstorage

config: {
	codegen: {
		goGenPath:                      "./pkg/apis"
		enableOperatorStatusGeneration: false
	}
	definitions: {
		genManifest: false
		genCRDs:     false
	}
	kinds: {
		grouping: "group"
	}
}

// configV3 is for grafana-plugin-sdk-go/v3's generator (make generate-v3). It
// writes the manifest Grafana's router serves the app from to pkg/v3apis. The
// embedded API server and the rest of Grafana use the grafana-app-sdk types in
// pkg/apis.
configV3: {
	codegen: {
		goGenPath:                      "./pkg/v3apis"
		enableOperatorStatusGeneration: false
	}
	definitions: {
		genManifest: false
	}
	kinds: {
		grouping: "group"
	}
}
