package legacyclient

import (
	"context"

	"github.com/grafana/authlib/types"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana/pkg/services/accesscontrol"
)

// LegacyAccessClient checks legacy RBAC expressions without exposing the RPC contract.
// The client uses its configured transport to authenticate the caller; Subject
// identifies the identity being checked, which may differ from that caller.
type LegacyAccessClient interface {
	LegacyCheck(ctx context.Context, req LegacyCheckRequest) (bool, error)
}

// LegacyCheckClientSetter attaches the client after the evaluator is constructed.
// acimpl.ProvideScopeResolverRegistry obtains the registry from AccessControl,
// and rbac.Service.WithLegacyScopeResolvers needs it to construct the server.
// Constructor injection into acimpl.ProvideAccessControl would create a cycle.
// In contrast, legacypermissions.ProvideClient only needs the loader and config,
// allowing constructor injection for LegacyGetUserPermissions.
type LegacyCheckClientSetter interface {
	SetLegacyCheckClient(client LegacyAccessClient, namespace types.NamespaceFormatter, reg prometheus.Registerer) error
}

type LegacyCheckRequest struct {
	Namespace string
	// RequesterOrgID preserves the subject's org state, including 0 and NoOrgID.
	// Required for subject checks. Positive values must match the namespace's org.
	// Internal profiles derive their org from Namespace and may omit this field.
	RequesterOrgID *int64
	// Subject is a typed UID, for example user:uid or service-account:uid.
	Subject string
	// Evaluator supports the built-in permission, ALL and ANY evaluators.
	// Unsupported evaluators return an error without making an RPC.
	Evaluator accesscontrol.Evaluator
	// TeamIDs is a trusted embedded membership snapshot. Nil loads memberships
	// server-side; a non-nil empty slice asserts that the subject has no teams.
	TeamIDs             []int64
	SkipCache           bool
	SkipScopeResolution bool
	// InternalIdentity asserts a profile, background grants or access-policy token grants on the trusted embedded channel.
	// It cannot be combined with Subject, Restriction or a global RequesterOrgID.
	InternalIdentity *LegacyInternalIdentity
	// Restriction limits reloaded grants to actions in the caller's effective permission map.
	// Required for global checks. For org checks, nil is unrestricted; an empty list denies all.
	Restriction *LegacyActionRestriction
}

type LegacyActionRestriction struct {
	Actions []string
}

type LegacyInternalIdentity struct {
	Profile LegacyInternalIdentityProfile
	// Background preserves the caller's exact grants and is mutually exclusive with Profile.
	Background *LegacyBackgroundIdentity
	// AccessPolicy carries verified token grants for expansion on the embedded server.
	AccessPolicy *LegacyAccessPolicyIdentity
}

type LegacyAccessPolicyIdentity struct {
	UID              string
	TokenPermissions []string
	// AllowedActions preserves action filtering applied after authentication. Empty denies all.
	AllowedActions []string
}

type LegacyBackgroundIdentity struct {
	Name        string
	OrgRole     string
	Permissions map[string][]string
}

type LegacyInternalIdentityProfile string

const (
	LegacyInternalIdentityService      LegacyInternalIdentityProfile = "service"
	LegacyInternalIdentityProvisioning LegacyInternalIdentityProfile = "provisioning"
)

func (p LegacyInternalIdentityProfile) String() string {
	return string(p)
}
