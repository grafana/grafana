package models

import (
	"fmt"
	"slices"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

type Provenance string

const (
	// ProvenanceNone reflects the provenance when no provenance is stored
	// for the requested object in the database.
	ProvenanceNone Provenance = ""
	ProvenanceAPI  Provenance = "api"
	ProvenanceFile Provenance = "file"
	// ProvenanceConvertedPrometheus is used for objects converted from Prometheus definitions.
	ProvenanceConvertedPrometheus Provenance = "converted_prometheus"
)

var KnownProvenances = []Provenance{ProvenanceNone, ProvenanceAPI, ProvenanceFile, ProvenanceConvertedPrometheus}

// ManagerIdentityMaxLength is the size, in characters, of the provenance_type.manager_identity column.
// Databases differ on longer values (error, truncation or storing them as is), so they must be rejected
// before they are written.
const ManagerIdentityMaxLength = 190

// Provisionable represents a resource that can be created through a provisioning mechanism, such as Terraform or config file.
type Provisionable interface {
	ResourceType() string
	ResourceID() string
}

// ProvenanceFromString converts a string to a Provenance type, validating that it is one of the known provenances.
func ProvenanceFromString(s string) (Provenance, error) {
	p := Provenance(s)
	if !slices.Contains(KnownProvenances, p) {
		return "", fmt.Errorf("invalid provenance status: %s", s)
	}
	return p, nil
}

// ProvenanceToManagerProperties converts a legacy Provenance value to ManagerProperties.
// This is used as a fallback for rows that predate the manager_kind/manager_identity columns.
func ProvenanceToManagerProperties(p Provenance) utils.ManagerProperties {
	switch p {
	case ProvenanceFile:
		return utils.ManagerProperties{Kind: utils.ManagerKindClassicFP} //nolint:staticcheck
	case ProvenanceAPI:
		return utils.ManagerProperties{Kind: utils.ManagerKindClassicAPI} //nolint:staticcheck
	case ProvenanceConvertedPrometheus:
		return utils.ManagerProperties{Kind: utils.ManagerKindClassicConvertedPrometheus} //nolint:staticcheck
	default:
		return utils.ManagerProperties{}
	}
}

// ManagerPropertiesToProvenance derives the legacy Provenance value from ManagerProperties.
// This keeps the provenance column populated for backwards compatibility with readers
// that do not yet understand manager_kind/manager_identity.
func ManagerPropertiesToProvenance(m utils.ManagerProperties) Provenance {
	switch m.Kind {
	case utils.ManagerKindClassicAPI: //nolint:staticcheck
		return ProvenanceAPI
	case utils.ManagerKindClassicFP: //nolint:staticcheck
		return ProvenanceFile
	case utils.ManagerKindClassicConvertedPrometheus: //nolint:staticcheck
		return ProvenanceConvertedPrometheus
	case utils.ManagerKindTerraform, utils.ManagerKindKubectl:
		return ProvenanceAPI
	case utils.ManagerKindRepo, utils.ManagerKindFileProvisioning:
		// Git-synced and file-provisioned content originates from files, closest legacy equivalent.
		return ProvenanceFile
	default:
		return ProvenanceNone
	}
}

// ProvenanceMatchesManager reports whether a coarse Provenance value is a
// lower-fidelity view of an already-stored ManagerProperties.
//
// The legacy provisioning API only speaks Provenance, so a specific manager
// such as {terraform, identity} collapses to ProvenanceAPI on the way out
// (see ManagerPropertiesToProvenance). When a legacy write comes back in
// carrying that same coarse Provenance, it does not mean the caller wants to
// downgrade the resource from terraform to classic-api-provisioning: it is the
// only value the legacy API is able to express. This helper lets the store
// recognize that case and preserve the more specific stored manager (including
// its Identity) instead of clobbering it.
//
// It returns true only when the incoming provenance is exactly the coarse form
// the stored manager maps to. A genuine change of provenance (for example
// ProvenanceFile against a stored terraform manager) returns false so the store
// can fall back to deriving a fresh manager from the incoming provenance.
func ProvenanceMatchesManager(p Provenance, stored utils.ManagerProperties) bool {
	if stored.Kind == utils.ManagerKindUnknown {
		return false
	}
	return ManagerPropertiesToProvenance(stored) == p
}

// PreserveStoredManager returns the manager to persist when a write carries the incoming manager.
//
// Callers that only know a provenance (the legacy provisioning API, file provisioning) set the
// classic manager derived from it. If that is just the coarse view of the stored manager, the stored
// one is kept, so such writes do not replace e.g. {terraform, identity} with classic-api. This is the
// same rule SetProvenance applies in the store. Any other incoming manager is returned unchanged.
func PreserveStoredManager(stored, incoming utils.ManagerProperties) utils.ManagerProperties {
	p := ManagerPropertiesToProvenance(incoming)
	if incoming == ProvenanceToManagerProperties(p) && ProvenanceMatchesManager(p, stored) {
		return stored
	}
	return incoming
}
