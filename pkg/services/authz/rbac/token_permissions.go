package rbac

import (
	"context"
	"errors"

	"github.com/grafana/authlib/authz"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/registry/apis/iam/datasourcek8s"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/permreg"
)

//go:generate go run go.uber.org/mock/mockgen -source=token_permissions.go -destination=token_permissions_mock_test.go -package=rbac -mock_names=tokenRoleReader=MockTokenRoleReader
type tokenRoleReader interface {
	GetRoleByName(context.Context, int64, string) (*accesscontrol.RoleDTO, error)
}

// TokenPermissionExpander expands token roles, actions and Kubernetes grants into
// legacy permissions. It does not authenticate the grants it receives.
type TokenPermissionExpander struct {
	roles        tokenRoleReader
	permRegistry permreg.PermissionRegistry
	mapper       MapperRegistry
	log          log.Logger
}

func NewTokenPermissionExpander(roles tokenRoleReader, registry permreg.PermissionRegistry, mapper MapperRegistry, logger log.Logger) *TokenPermissionExpander {
	return &TokenPermissionExpander{roles: roles, permRegistry: registry, mapper: mapper, log: logger}
}

func (s *TokenPermissionExpander) Expand(ctx context.Context, orgID int64, roles, actions, k8s []string) ([]accesscontrol.Permission, error) {
	permissions := make([]accesscontrol.Permission, 0, 8)
	for _, role := range roles {
		roleDTO, err := s.roles.GetRoleByName(ctx, orgID, role)
		if err != nil && !errors.Is(err, accesscontrol.ErrRoleNotFound) {
			s.log.FromContext(ctx).Error("Failed to fetch role from db", "error", err, "role", role)
			return nil, err
		}
		if roleDTO != nil {
			permissions = append(permissions, roleDTO.Permissions...)
		}
	}

	for _, action := range actions {
		permissions = append(permissions, s.permissionsForAction(action)...)
	}

	return append(permissions, s.TranslateK8sPermissions(ctx, k8s)...), nil
}

func (s *TokenPermissionExpander) permissionsForAction(action string) []accesscontrol.Permission {
	scopes, ok := s.permRegistry.GetScopePrefixes(action)
	if !ok {
		s.log.Warn("Unknown action scopes", "action", action)
		return nil
	}

	if len(scopes) == 0 {
		return []accesscontrol.Permission{{Action: action}}
	}

	permissions := make([]accesscontrol.Permission, 0, len(scopes))
	for scope := range scopes {
		permissions = append(permissions, accesscontrol.Permission{Action: action, Scope: scope + "*"})
	}

	return permissions
}

// TranslateK8sPermissions selects exact resource or subresource mappings, while
// group grants include all mappings in the group. Wildcard API groups are not expanded.
// Legacy actions lose datasource-type and verb distinctions; mappings that share
// an action (such as config and config-status reads) remain indistinguishable.
func (s *TokenPermissionExpander) TranslateK8sPermissions(_ context.Context, k8sPerms []string) []accesscontrol.Permission {
	permissions := make([]accesscontrol.Permission, 0, len(k8sPerms))
	for _, k8sPerm := range k8sPerms {
		grant, ok := authz.ParseTokenPermission(k8sPerm)
		if !ok {
			s.log.Warn("Invalid K8s permission format", "permission", k8sPerm)
			continue
		}

		group, resource, subresource, verb := grant.Group, grant.Resource, grant.Subresource, grant.Verb
		switch {
		case resource == "":
			// Case group:verb
			resourceMappings := s.tokenGroupMappings(group)
			if len(resourceMappings) == 0 {
				s.log.Warn("No mappings found for group", "group", group)
				continue
			}

			for _, mapping := range resourceMappings {
				if verb == "*" {
					actions := mapping.AllActions()
					for _, action := range actions {
						permissions = append(permissions, s.permissionsForAction(action)...)
					}
					continue
				}

				action, ok := mapping.Action(verb)
				if !ok {
					s.log.Warn("Unknown K8s verb for group", "group", group, "verb", verb)
					continue
				}
				permissions = append(permissions, s.permissionsForAction(action)...)
			}
		default:
			resourceMappings, ok := s.mapper.Get(group, resource, subresource)
			if !ok {
				s.log.Warn("Unknown K8s resource", "group", group, "resource", resource, "subresource", subresource)
				continue
			}
			if verb == "*" {
				actions := resourceMappings.AllActions()
				for _, action := range actions {
					permissions = append(permissions, s.permissionsForAction(action)...)
				}
				continue
			}
			action, ok := resourceMappings.Action(verb)
			if !ok {
				s.log.Warn("Unknown K8s verb", "group", group, "resource", resource, "subresource", subresource, "verb", verb)
				continue
			}
			permissions = append(permissions, s.permissionsForAction(action)...)
		}
	}
	return permissions
}

// tokenGroupMappings expands group-wide token grants without changing registry
// enumeration or the original claims used for token authorization.
func (s *TokenPermissionExpander) tokenGroupMappings(group string) []Mapping {
	mappings := s.mapper.GetAll(group)
	if datasourcek8s.DSTypeFromDatasourceAPIGroup(group) != "" {
		// Keep plugin-specific resources alongside the shared datasource mappings.
		mappings = append(mappings, s.mapper.GetAll(datasourcek8s.Group)...)
	} else if group == "query.grafana.app" {
		// The query alias grants only query execution, not datasource configuration or caching.
		if mapping, ok := s.mapper.Get(group, "query", ""); ok {
			mappings = append(mappings, mapping)
		}
	}
	return mappings
}
