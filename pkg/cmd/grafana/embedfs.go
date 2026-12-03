//go:build embedfs

package main

import (
	"os"
	"time"
	_ "time/tzdata"

	_ "golang.org/x/crypto/x509roots/fallback"

	"github.com/grafana/grafana"
	infrafs "github.com/grafana/grafana/pkg/infra/fs"
	"github.com/grafana/grafana/pkg/setting"
)

func init() {
	setting.EmbeddedHomeFS = infrafs.WithModTime(grafana.HomeFS, executableModTime())
	defaultCommand = "server"
}

// executableModTime is when the embedded files last changed, so that static
// responses carry a Last-Modified header.
func executableModTime() time.Time {
	exe, err := os.Executable()
	if err != nil {
		return time.Time{}
	}
	info, err := os.Stat(exe)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
