package playlist

plugin: apis: "playlist.grafana.app": {
	preferredVersion: "v1"
	versions: {v0alpha1: {}, v1: {}}
	kinds: Playlist: {
		folderScoped:  false
		operatorState: true
		capabilities: search: global: true
		hooks: conversions: source: {
			v1: target: v0alpha1: engine: "noop"
			v0alpha1: target: v1: engine: "noop"
		}
		versions: {v1: playlistv1, v0alpha1: playlistv1}
	}
}
