package webassets

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/setting"
)

func TestWorktreeAssets(t *testing.T) {
	manifest, err := os.ReadFile("testdata/assets-manifest.json")
	require.NoError(t, err)

	var requested []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.Path)
		_, _ = w.Write(manifest)
	}))
	t.Cleanup(fake.Close)
	// Each frontend is a path on the fake server instead of a `.localhost` host.
	t.Cleanup(func(old string) func() { return func() { worktreeOriginFormat = old } }(worktreeOriginFormat))
	worktreeOriginFormat = fake.URL + "/%s"

	request := func(headers ...string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, value := range headers {
			req.Header.Add(FrontendHeader, value)
		}
		return req
	}
	dev := &setting.Cfg{Env: setting.Dev}

	t.Run("reads the manifest of the selected frontend", func(t *testing.T) {
		requested = nil
		assets := WorktreeAssets(t.Context(), request("my-branch"), dev)
		require.NotNil(t, assets)
		require.Equal(t, []string{"/my-branch/public/build/assets-manifest.json"}, requested)
		require.Equal(t, fake.URL+"/my-branch/", assets.ContentDeliveryURL)
	})

	t.Run("falls back to the default assets", func(t *testing.T) {
		tests := map[string]struct {
			cfg     *setting.Cfg
			headers []string
		}{
			"not in development mode": {cfg: &setting.Cfg{Env: setting.Prod}, headers: []string{"my-branch"}},
			"no frontend selected":    {cfg: dev},
			"uppercase":               {cfg: dev, headers: []string{"My-Branch"}},
			"host injection":          {cfg: dev, headers: []string{"evil.example.com/x"}},
			"leading hyphen":          {cfg: dev, headers: []string{"-branch"}},
			"selected twice":          {cfg: dev, headers: []string{"a", "b"}},
		}
		for name, tt := range tests {
			t.Run(name, func(t *testing.T) {
				requested = nil
				require.Nil(t, WorktreeAssets(t.Context(), request(tt.headers...), tt.cfg))
				require.Empty(t, requested)
			})
		}
	})

	t.Run("falls back when the manifest cannot be read", func(t *testing.T) {
		fake.Close()
		require.Nil(t, WorktreeAssets(t.Context(), request("my-branch"), dev))
	})
}
