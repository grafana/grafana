#LibraryPanelEnvelope: {
	title: string & strings.MinRunes(1)
	panel: {type: string & strings.MinRunes(1), ...}
}

#V1PanelWrite: {
	panel: {...}
	fields: {
		lineage.schemas[0].schema.#Panel
		for k, v in panel if k != "links" && k != "datasource" {
			"\(k)": v
		}

		// These are validation defaults only: v1 dashboards can persist the fields unset.
		fieldConfig?: defaults?: color?: {mode: _ | *"thresholds"}
		fieldConfig?: defaults?: thresholds?: steps?: [...{value: number | *null}]
		transformations?: [...{options: _ | *{}}]
		...
	}
	if panel.datasource != _|_ {
		// Versioned datasource references occur on panels, not every legacy dashboard reference.
		datasource: {
			lineage.schemas[0].schema.#DataSourceRef
			apiVersion?: string
			...
		} & panel.datasource
	}
	if panel.links != _|_ {
		// The v1 wire format uses data links on visualizations, not dashboard navigation links.
		links: [...{
			title:        string
			url?:         string
			targetBlank?: bool
			...
		}] & panel.links
	}
}
