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

// OrgPermissionsChanged is published after shared grants commit. Consumers can
// invalidate affected users without enumerating every team member or role holder.
type OrgPermissionsChanged struct {
	OrgID int64
}
