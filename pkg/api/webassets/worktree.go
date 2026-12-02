package webassets

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/setting"
)

// FrontendHeader names the worktree frontend a request should be rendered with. Only the local
// dev proxy sets it.
const FrontendHeader = "X-Grafana-Frontend"

// worktreeOriginFormat is where a worktree's frontend is served from. It is a variable only so
// tests can point it at a fake.
var worktreeOriginFormat = "http://%s.localhost"

// frontendName is a single DNS label such as "my-branch".
var frontendName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// GetWebAssetsForRequest returns the assets of the worktree frontend the request selects, or the
// default assets.
func GetWebAssetsForRequest(ctx context.Context, req *http.Request, cfg *setting.Cfg, license licensing.Licensing) (*dtos.EntryPointAssets, error) {
	if assets := WorktreeAssets(ctx, req, cfg); assets != nil {
		return assets, nil
	}
	return GetWebAssets(ctx, BuildDir, cfg, license)
}

// WorktreeAssets returns the assets of the worktree frontend the request selects. It returns nil,
// meaning "use the default assets", when:
//   - the app is not in development mode
//   - the request selects no frontend, or the selection is not a valid name
//   - the selected frontend's manifest cannot be read
func WorktreeAssets(ctx context.Context, req *http.Request, cfg *setting.Cfg) *dtos.EntryPointAssets {
	if cfg.Env != setting.Dev {
		return nil
	}
	values := req.Header.Values(FrontendHeader)
	if len(values) == 0 {
		return nil
	}
	if len(values) != 1 || !frontendName.MatchString(values[0]) {
		logger.Warn("Ignoring invalid frontend selection header", "header", FrontendHeader)
		return nil
	}

	// The name is a validated DNS label, so the host cannot leave `<label>.localhost`.
	baseURL := strings.TrimSuffix(fmt.Sprintf(worktreeOriginFormat, values[0]), "/") + "/"

	ctx, cancel := context.WithTimeout(ctx, devServerManifestTimeout)
	defer cancel()
	assets, err := ReadWebAssetsFromCDN(ctx, BuildDir, baseURL)
	if err != nil {
		logger.Debug("Could not read the selected frontend's manifest, using the default assets",
			"frontend", values[0], "error", err)
		return nil
	}
	return assets
}
