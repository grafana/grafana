package kinds

config: {
	codegen: {
		goGenPath: "./pkg/apis"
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
// writes the types the app uses to pkg/v3apis. The embedded API server and
// the rest of Grafana use the grafana-app-sdk types in pkg/apis.
configV3: {
	codegen: {
		goGenPath: "./pkg/v3apis"
		// The manifest enables TypeScript for grafana-app-sdk's generator, which
		// owns plugin/src/generated. make generate-v3 removes this copy.
		tsGenPath: "./.v3-ts/"
	}
	definitions: {
		genManifest: false
	}
	kinds: {
		grouping: "group"
	}
}
