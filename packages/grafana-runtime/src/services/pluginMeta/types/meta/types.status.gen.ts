// Code generated - EDITING IS FUTILE. DO NOT EDIT.

export interface Status {
	// Present when the plugin's metadata could not be resolved. The spec is then empty, so identify
	// the plugin by metadata.name and check this before reading anything else.
	resolution?: {
		reason: "NotFound" | "Unavailable" | "Invalid";
		message: string;
		retryable: boolean;
	};
}

export const defaultStatus = (): Status => ({
});

