package accesscontrol

import (
	"context"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

// UserPermissionCacheInvalidator connects permission refreshes to AuthZ without
// sharing the deprecated AccessControl permission entries.
type UserPermissionCacheInvalidator func(context.Context, identity.Requester) error

type UserPermissionCacheInvalidatorSetter interface {
	SetUserPermissionCacheInvalidator(UserPermissionCacheInvalidator)
}
