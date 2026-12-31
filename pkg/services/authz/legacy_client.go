package authz

import "github.com/grafana/grafana/pkg/services/authz/legacyclient"

// Keep the contract in a lower-level package so Access Control can use it
// without importing AuthZ's service wiring and introducing a dependency cycle.
type LegacyUserPermissionsClient = legacyclient.LegacyUserPermissionsClient

type LegacyCheckRequest = legacyclient.LegacyCheckRequest

type LegacyActionRestriction = legacyclient.LegacyActionRestriction

type LegacyInternalIdentity = legacyclient.LegacyInternalIdentity

type LegacyBackgroundIdentity = legacyclient.LegacyBackgroundIdentity

type LegacyAccessPolicyIdentity = legacyclient.LegacyAccessPolicyIdentity

type LegacyInternalIdentityProfile = legacyclient.LegacyInternalIdentityProfile

const (
	LegacyInternalIdentityService      = legacyclient.LegacyInternalIdentityService
	LegacyInternalIdentityProvisioning = legacyclient.LegacyInternalIdentityProvisioning
)
