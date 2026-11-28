package plugins

settingsSchemaV0Alpha1: {
	kind:   "SettingsSchema"
	plural: "settingsschemas"
	scope:  "Namespaced"

	// Schemas are read from the installed plugins rather than unified storage,
	// so a search would always come back empty.
	search: {
		endpoint: false
	}
	schema: {
		spec: {
			pluginId: string
			// Version of the plugin the schema was read from.
			version: string
			// The `settings` block of the plugin's schema/v0alpha1.json, verbatim.
			settings: #SchemaSettings
		}
	}
}

#SchemaSettings: {
	// JSON schema of the plugin's jsonData. Kept open: it is the plugin's own
	// schema, x-grafana-* extensions included.
	spec: [string]: _
	// +listType=atomic
	secureValues?: [...#SecureValue]
}

#SecureValue: {
	key:          string
	description?: string
	required?:    bool
}
