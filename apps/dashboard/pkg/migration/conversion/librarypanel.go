package conversion

// NormalizeLibraryPanelDatasources uses the dashboard conversion's datasource
// normalization without running dashboard-level migrations on a standalone panel.
// Library panels don't store a dashboard schemaVersion, and full dashboard
// migration can change the panel's plugin type before a Git round trip.
func NormalizeLibraryPanelDatasources(panel map[string]any) {
	normalizePanelsDatasources([]any{panel})
}
