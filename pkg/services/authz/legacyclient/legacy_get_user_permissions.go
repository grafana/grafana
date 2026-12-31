package legacyclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/grafana/authlib/types"

	authzv1 "github.com/grafana/grafana/pkg/services/authz/proto/v1"
)

var (
	ErrInvalidLegacyUserPermissionsRequest  = errors.New("invalid legacy user permissions request")
	ErrInvalidLegacyUserPermissionsResponse = errors.New("invalid legacy user permissions response")
)

var _ LegacyUserPermissionsClient = (*LegacyClient)(nil)

// LegacyGetUserPermissions implements the legacy compatibility contract for the
// embedded and the remote server. It deliberately bypasses the client cache:
// cache ownership and invalidation belong to the server's loader.
// The server authenticates the caller and validates the tenant scope.
func (c *LegacyClient) LegacyGetUserPermissions(ctx context.Context, req LegacyGetUserPermissionsRequest) (LegacyGetUserPermissionsResponse, error) {
	ctx, span := c.tracer.Start(ctx, "LegacyClient.LegacyGetUserPermissions")
	defer span.End()
	if req.GlobalOrg && req.NoOrgMembership {
		return LegacyGetUserPermissionsResponse{}, fmt.Errorf("%w: global org and no org membership are mutually exclusive", ErrInvalidLegacyUserPermissionsRequest)
	}
	if err := validateLegacyPermissionNamespace(req.Namespace); err != nil {
		return LegacyGetUserPermissionsResponse{}, err
	}

	var internalID *int64
	if req.Identity.InternalID != nil {
		id := *req.Identity.InternalID
		internalID = &id
	}
	// Cancel even when rejecting a malformed stream before EOF.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	//nolint:staticcheck // This adapter intentionally calls the deprecated embedded compatibility RPC.
	stream, err := c.clientV1.LegacyGetUserPermissions(ctx, &authzv1.LegacyGetUserPermissionsRequest{
		Namespace:       req.Namespace,
		GlobalOrg:       req.GlobalOrg,
		NoOrgMembership: req.NoOrgMembership,
		Identity: &authzv1.LegacyPermissionIdentity{
			Type: string(req.Identity.Type), Uid: req.Identity.UID, InternalId: internalID,
			HasUniqueId: req.Identity.HasUniqueID, OrgRole: req.Identity.OrgRole, IsGrafanaAdmin: req.Identity.IsGrafanaAdmin,
			TeamIds: slices.Clone(req.Identity.TeamIDs), Groups: slices.Clone(req.Identity.Groups),
			CacheKey: cloneLegacyString(req.Identity.CacheKey), RequesterNamespace: cloneLegacyString(req.Identity.RequesterNamespace),
		},
		ReloadCache: req.ReloadCache, SkipZanzanaCache: req.SkipZanzanaCache,
	})
	if err != nil {
		span.RecordError(err)
		return LegacyGetUserPermissionsResponse{}, err
	}
	// Buffer compact action/scope chunks instead of repeatedly growing the complete result.
	// Errors still discard the entire snapshot, and protobuf messages can be released after each receive.
	var chunks [][]types.Permission
	permissionCount := 0
	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			if len(chunks) == 1 {
				return LegacyGetUserPermissionsResponse{Permissions: chunks[0]}, nil
			}
			var result LegacyGetUserPermissionsResponse
			if permissionCount != 0 {
				result.Permissions = make([]types.Permission, 0, permissionCount)
			}
			for _, permissions := range chunks {
				result.Permissions = append(result.Permissions, permissions...)
			}
			return result, nil
		}
		if err != nil {
			span.RecordError(err)
			return LegacyGetUserPermissionsResponse{}, err
		}
		if chunk == nil {
			return LegacyGetUserPermissionsResponse{}, fmt.Errorf("%w: nil chunk", ErrInvalidLegacyUserPermissionsResponse)
		}
		if len(chunk.Permissions) == 0 {
			continue
		}
		permissions := make([]types.Permission, len(chunk.Permissions))
		for i, permission := range chunk.Permissions {
			if permission == nil {
				return LegacyGetUserPermissionsResponse{}, fmt.Errorf("%w: nil permission", ErrInvalidLegacyUserPermissionsResponse)
			}
			permissions[i] = types.Permission{Action: permission.Action, Scope: permission.Scope}
		}
		chunks = append(chunks, permissions)
		permissionCount += len(permissions)
	}
}

func cloneLegacyString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func validateLegacyPermissionNamespace(namespace string) error {
	ns, err := types.ParseNamespace(namespace)
	if err != nil || ns.OrgID < 1 {
		return fmt.Errorf("%w: concrete tenant namespace required", ErrInvalidLegacyUserPermissionsRequest)
	}
	return nil
}
