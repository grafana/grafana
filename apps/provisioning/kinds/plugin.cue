package provisioning

// Grafana serves this group itself: it has no plugin ID.
config: codegen: builtIn: true

plugin: apis: "provisioning.grafana.app": {
	preferredVersion: "v0alpha1"
	// Both versions are served from the same Go types.
	versions: {
		v0alpha1: goTypes: "./pkg/apis/provisioning/v0alpha1"
		v1beta1: goTypes:  "./pkg/apis/provisioning/v0alpha1"
	}
	kinds: {
		Repository: {
			resource: "repositories"
			hooks: {
				validation: [{operations: ["CREATE", "UPDATE"], default: engine: "plugin"}]
				mutation: {operations: ["CREATE", "UPDATE"], default: engine: "plugin"}
			}
			versions: {
				v0alpha1: selectableFields: ["spec.connection.name"]
				v1beta1: selectableFields: ["spec.connection.name"]
			}
		}
		Connection: {
			hooks: {
				validation: [{operations: ["CREATE", "UPDATE", "DELETE"], default: engine: "plugin"}]
				mutation: {operations: ["CREATE", "UPDATE"], default: engine: "plugin"}
			}
			versions: {v0alpha1: {}, v1beta1: {}}
		}
		Job: {
			hooks: {
				validation: [{operations: ["CREATE", "UPDATE"], default: engine: "plugin"}]
				mutation: {operations: ["CREATE"], default: engine: "plugin"}
			}
			versions: {v0alpha1: {}, v1beta1: {}}
		}
		HistoricJob: {
			hooks: validation: [{operations: ["CREATE", "UPDATE"], default: engine: "plugin"}]
			versions: {v0alpha1: {}, v1beta1: {}}
		}
		[string]: hooks: conversions: default: engine: "plugin"
	}
}
