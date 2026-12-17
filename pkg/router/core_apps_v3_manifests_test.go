package router

import (
	"testing"

	"github.com/stretchr/testify/require"

	logsdrilldownmanifest "github.com/grafana/grafana/apps/logsdrilldown/pkg/apis"
	logsdrilldownv3manifest "github.com/grafana/grafana/apps/logsdrilldown/pkg/v3apis/manifestdata"
	playlistmanifest "github.com/grafana/grafana/apps/playlist/pkg/apis/manifestdata"
	playlistv3manifest "github.com/grafana/grafana/apps/playlist/pkg/v3apis/manifestdata"
)

// TestV3ManifestsMatchInstallers checks that the router serves an app ported
// to v3 handlers from the manifest the embedded API server installs it with.
func TestV3ManifestsMatchInstallers(t *testing.T) {
	for _, tt := range []struct {
		name          string
		installer, v3 any
	}{
		{"logsdrilldown", logsdrilldownmanifest.LocalManifest().ManifestData, logsdrilldownv3manifest.LocalManifest().ManifestData},
		{"playlist", playlistmanifest.LocalManifest().ManifestData, playlistv3manifest.LocalManifest().ManifestData},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want, err := routerManifest(tt.installer)
			require.NoError(t, err)
			got, err := routerManifest(tt.v3)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}
}
