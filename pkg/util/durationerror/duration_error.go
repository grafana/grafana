// Package durationerror provides contextual errors for invalid duration strings.
//
// Root cause of #56387: provisioning parses durations with a bare time.ParseDuration
// call and returns the raw error (or a generic "invalid input"), so the operator
// cannot tell which field or which file failed. Wrapping the parse at the call
// site with the field name, the offending value and an accepted format makes the
// provisioning API actionable without changing its response schema.
package durationerror

import (
	"fmt"
	"strings"
	"time"
)

// FieldError describes a single duration that could not be parsed.
type FieldError struct {
	Resource string // e.g. the provisioning file or dashboard uid
	Field    string // e.g. "annotations.interval"
	Value    string // the raw string that failed
	Cause    error  // underlying parse error
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("invalid duration for %s.%s: %q (%v); expected e.g. 30s, 5m, 1h",
		e.Resource, e.Field, e.Value, e.Cause)
}

func (e *FieldError) Unwrap() error { return e.Cause }

// Parse validates raw and returns a FieldError carrying full context on failure.
// An empty value is treated as "not set" and returns zero duration with no error.
func Parse(resource, field, raw string) (time.Duration, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, &FieldError{Resource: resource, Field: field, Value: raw, Cause: err}
	}
	if d < 0 {
		return 0, &FieldError{Resource: resource, Field: field, Value: raw,
			Cause: fmt.Errorf("duration must be non-negative")}
	}
	return d, nil
}

// ParseAll validates a batch and aggregates every failure, so a provisioning
// file containing several bad durations reports all of them in one pass instead
// of failing on the first one.
func ParseAll(resource string, fields map[string]string) (map[string]time.Duration, []error) {
	out := make(map[string]time.Duration, len(fields))
	var errs []error
	for field, raw := range fields {
		d, err := Parse(resource, field, raw)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out[field] = d
	}
	return out, errs
}
