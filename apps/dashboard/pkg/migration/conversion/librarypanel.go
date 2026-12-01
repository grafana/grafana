package conversion

// NormalizeLibraryPanelDatasources uses the dashboard conversion's datasource
// normalization without running dashboard-level migrations on a standalone panel.
// Library panels don't store a dashboard schemaVersion.
func NormalizeLibraryPanelDatasources(panel map[string]any) {
	normalizePanelsDatasources([]any{panel})
}
