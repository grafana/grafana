// Code generated - EDITING IS FUTILE. DO NOT EDIT.

export interface SchemaSettings {
	// JSON schema of the plugin's jsonData. Kept open: it is the plugin's own
	// schema, x-grafana-* extensions included.
	spec: Record<string, any>;
	// +listType=atomic
	secureValues?: SecureValue[];
}

export const defaultSchemaSettings = (): SchemaSettings => ({
	spec: {},
});

export interface SecureValue {
	key: string;
	description?: string;
	required?: boolean;
}

export const defaultSecureValue = (): SecureValue => ({
	key: "",
});

export interface Spec {
	pluginId: string;
	// Version of the plugin the schema was read from.
	version: string;
	// The `settings` block of the plugin's schema/v0alpha1.json, verbatim.
	settings: SchemaSettings;
}

export const defaultSpec = (): Spec => ({
	pluginId: "",
	version: "",
	settings: defaultSchemaSettings(),
});

