// Package app provides the playlist API declaration for the host.
package app

import (
	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	v0 "github.com/grafana/grafana/apps/playlist/pkg/apis/playlist/v0alpha1"
	v1 "github.com/grafana/grafana/apps/playlist/pkg/apis/playlist/v1"
)

func Kinds() []resource.Kind { return []resource.Kind{v0.PlaylistKind(), v1.PlaylistKind()} }
