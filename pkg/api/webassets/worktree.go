package webassets

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/services/licensing"
	"github.com/grafana/grafana/pkg/setting"
)

// worktreeOriginFormat is where a worktree's frontend is served from. It is a variable only so
// tests can point it at a fake.
var worktreeOriginFormat = "http://grafana-%s.localhost"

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

// WorktreeAssets returns the assets of the worktree frontend the request selects by its host
// name, `grafana-<name>.localhost`. It returns nil, meaning "use the default assets", when:
//   - the app is not in development mode
//   - the request is not for a `grafana-<name>.localhost` host
//   - the selected frontend's manifest cannot be read
func WorktreeAssets(ctx context.Context, req *http.Request, cfg *setting.Cfg) *dtos.EntryPointAssets {
	if cfg.Env != setting.Dev {
		return nil
	}
	name, ok := worktreeName(req.Host)
	if !ok {
		return nil
	}

	baseURL := strings.TrimSuffix(fmt.Sprintf(worktreeOriginFormat, name), "/") + "/"

	ctx, cancel := context.WithTimeout(ctx, devServerManifestTimeout)
	defer cancel()
	assets, err := ReadWebAssetsFromCDN(ctx, BuildDir, baseURL)
	if err != nil {
		logger.Debug("Could not read the selected frontend's manifest, using the default assets",
			"frontend", name, "error", err)
		return nil
	}
	return assets
}

// worktreeName returns the `<name>` of a `grafana-<name>.localhost[:port]` host. The prefix keeps these hosts apart
// from other projects' `.localhost` names, and the name is a single DNS label, so the origin built from it cannot
// leave `.localhost`.
func worktreeName(host string) (string, bool) {
	if withoutPort, _, err := net.SplitHostPort(host); err == nil {
		host = withoutPort
	}
	label, ok := strings.CutSuffix(host, ".localhost")
	if !ok {
		return "", false
	}
	name, ok := strings.CutPrefix(label, "grafana-")
	return name, ok && frontendName.MatchString(name)
}
