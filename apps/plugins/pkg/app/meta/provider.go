package meta

import (
	"context"
	"errors"
	"time"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
)

// ErrMissingCDNURL is returned when grafana.com returns plugin version metadata without a cdnUrl.
var ErrMissingCDNURL = errors.New("missing cdnUrl")

// Outcome is what a provider or the manager found for a plugin. The zero value is invalid.
type Outcome int

const (
	OutcomeFound Outcome = iota + 1
	// OutcomeAbsent means the provider looked and the plugin is not there.
	OutcomeAbsent
	// OutcomeFailed means the provider could not tell, so it must not be read as absence.
	OutcomeFailed
	// OutcomeHidden is produced only by ProviderManager.ResolveVisible, for plugins excluded from API responses.
	OutcomeHidden
)

type FailureKind string

const (
	FailureUnavailable FailureKind = "Unavailable"
	FailureInvalid     FailureKind = "Invalid"
)

type Failure struct {
	Kind FailureKind
	Err  error
}

// Resolution is the outcome of resolving a plugin's metadata.
type Resolution struct {
	// Provider is stamped by the manager, so providers leave it empty.
	Provider string
	Outcome  Outcome
	// Meta and TTL are set when Outcome is OutcomeFound.
	Meta pluginsv0alpha1.MetaSpec
	TTL  time.Duration
	// Reason is a low-cardinality detail that becomes the error_type label of meta_fetch_errors_total.
	// It may be set on an absent resolution to count a miss that is worth watching.
	Reason string
	// Failure is set when Outcome is OutcomeFailed.
	Failure *Failure
}

func Found(meta pluginsv0alpha1.MetaSpec, ttl time.Duration) Resolution {
	return Resolution{Outcome: OutcomeFound, Meta: meta, TTL: ttl}
}

func Absent(reason string) Resolution {
	return Resolution{Outcome: OutcomeAbsent, Reason: reason}
}

func Failed(kind FailureKind, reason string, err error) Resolution {
	return Resolution{Outcome: OutcomeFailed, Reason: reason, Failure: &Failure{Kind: kind, Err: err}}
}

// PluginRef contains the parameters for retrieving plugin metadata.
type PluginRef struct {
	// ID is the plugin ID to look up unless ParentID is set
	ID string
	// Version is the plugin version to look up.
	Version string
	// ParentID is the optional parent plugin ID
	ParentID *string
}

// HasParent returns true if the PluginRef has a non-empty ParentID.
func (r PluginRef) HasParent() bool {
	return r.ParentID != nil && *r.ParentID != ""
}

// GetParentID returns the ParentID value or empty string if not set.
func (r PluginRef) GetParentID() string {
	if r.ParentID == nil {
		return ""
	}
	return *r.ParentID
}

// Provider is used for retrieving plugin metadata.
type Provider interface {
	// Name returns the name of the provider.
	Name() string
	// Resolve looks up plugin metadata for the given reference. It returns OutcomeAbsent only when the
	// plugin is not there, and OutcomeFailed when it could not tell.
	Resolve(ctx context.Context, ref PluginRef) Resolution
}
