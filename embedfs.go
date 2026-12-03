//go:build embedfs

package grafana

import (
	"embed"
)

// HomeFS holds the files that Grafana reads from its home path at runtime.
// Building with it requires a frontend build (public/build,
// public/build-swagger, and dist/ for decoupled core plugins). Source maps in
// public/build are left out to keep the binary small.
//
//go:embed conf/defaults.ini
//go:embed public/build/*.js public/build/*.css public/build/*.json
//go:embed public/build/img public/build/static public/build/maps public/build/gazetteer
//go:embed public/build-swagger/*.js public/build-swagger/*.css public/build-swagger/*.json
//go:embed public/views public/emails public/img public/fonts public/gazetteer public/maps public/dashboards
//go:embed public/robots.txt public/mockServiceWorker.js public/*.json
//go:embed public/app/plugins/*/*/plugin.json public/app/plugins/*/*/img public/app/plugins/*/*/*.md
//go:embed public/app/plugins/*/*/dashboards public/app/plugins/*/*/dist
var HomeFS embed.FS
