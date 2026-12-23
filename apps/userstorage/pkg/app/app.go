// Package app provides the user storage API declaration for the host.
package app

import (
	"github.com/grafana/grafana-plugin-sdk-go/v3/resource"
	"github.com/grafana/grafana/apps/userstorage/pkg/apis/userstorage/v0alpha1"
)

func Kinds() []resource.Kind { return []resource.Kind{v0alpha1.UserStorageKind()} }
