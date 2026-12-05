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
	// Each frontend is a path on the fake server instead of a `grafana-<name>.localhost` host.
	t.Cleanup(func(old string) func() { return func() { worktreeOriginFormat = old } }(worktreeOriginFormat))
	worktreeOriginFormat = fake.URL + "/%s/"

	request := func(host string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = host
		return req
	}
	dev := &setting.Cfg{Env: setting.Dev}

	t.Run("reads the manifest of the frontend the host selects", func(t *testing.T) {
		for _, host := range []string{"grafana-my-branch.localhost", "grafana-my-branch.localhost:3000"} {
			requested = nil
			assets := WorktreeAssets(t.Context(), request(host), dev)
			require.NotNil(t, assets, host)
			require.Equal(t, []string{"/my-branch/public/build/assets-manifest.json"}, requested)
			require.Equal(t, fake.URL+"/my-branch/", assets.ContentDeliveryURL)
		}
	})

	t.Run("falls back to the default assets", func(t *testing.T) {
		tests := map[string]struct {
			cfg  *setting.Cfg
			host string
		}{
			"not in development mode": {cfg: &setting.Cfg{Env: setting.Prod}, host: "grafana-my-branch.localhost"},
			"plain localhost":         {cfg: dev, host: "localhost:3000"},
			"another domain":          {cfg: dev, host: "grafana-my-branch.example.com"},
			"localhost as a suffix":   {cfg: dev, host: "grafana-my-branch.notlocalhost"},
			"without the prefix":      {cfg: dev, host: "my-branch.localhost"},
			"another project's name":  {cfg: dev, host: "other-my-branch.localhost"},
			"uppercase":               {cfg: dev, host: "grafana-My-Branch.localhost"},
			"nested name":             {cfg: dev, host: "grafana-a.b.localhost"},
			"empty name":              {cfg: dev, host: "grafana-.localhost"},
			"leading hyphen":          {cfg: dev, host: "grafana--branch.localhost"},
		}
		for name, tt := range tests {
			t.Run(name, func(t *testing.T) {
				requested = nil
				require.Nil(t, WorktreeAssets(t.Context(), request(tt.host), tt.cfg))
				require.Empty(t, requested)
			})
		}
	})

	t.Run("falls back when the manifest cannot be read", func(t *testing.T) {
		fake.Close()
		require.Nil(t, WorktreeAssets(t.Context(), request("grafana-my-branch.localhost"), dev))
	})
}
