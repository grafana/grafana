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
	"regexp"
	"strconv"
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
	return fmt.Sprintf("invalid duration for %s.%s: %q (%v); expected e.g. 30s, 5m, 1h, 2d, 1w",
		e.Resource, e.Field, e.Value, e.Cause)
}

func (e *FieldError) Unwrap() error { return e.Cause }

// durationUnits mirrors the units accepted by Grafana's provisioning paths.
// time.ParseDuration only understands up to "h", but alerting provisioning
// also accepts day/week/year units via Prometheus / strfmt duration parsing.
var durationUnits = map[string]float64{
	"ns": float64(time.Nanosecond),
	"us": float64(time.Microsecond),
	"µs": float64(time.Microsecond),
	"μs": float64(time.Microsecond),
	"ms": float64(time.Millisecond),
	"s":  float64(time.Second),
	"m":  float64(time.Minute),
	"h":  float64(time.Hour),
	"d":  float64(24 * time.Hour),
	"w":  float64(7 * 24 * time.Hour),
	"y":  float64(365 * 24 * time.Hour),
}

// Only one leading sign is valid, so signs on individual components are not
// part of this pattern. Fractions with digits on only one side (".5s", "1.s")
// are accepted, matching time.ParseDuration.
var durationPart = regexp.MustCompile(`([0-9]+(?:\.[0-9]*)?|\.[0-9]+)([a-zA-Zµμ]+)`)

const maxDurationNanos = float64(1<<63 - 1)

// parseDuration parses a Go-style duration plus the d/w/y units used by
// Grafana's provisioning and interval settings (e.g. "1h30m", "2d", "1w").
// It is dependency-free so this helper can be used from any package.
func parseDuration(value string) (time.Duration, error) {
	body := value
	sign := 1.0
	if strings.HasPrefix(body, "+") || strings.HasPrefix(body, "-") {
		if body[0] == '-' {
			sign = -1
		}
		body = body[1:]
	}

	// A unitless zero is valid for both Go and Prometheus duration parsing.
	switch body {
	case "0", "0.", ".0", "0.0":
		return 0, nil
	}

	parts := durationPart.FindAllStringSubmatch(body, -1)
	if len(parts) == 0 {
		return 0, fmt.Errorf("invalid duration %q", value)
	}

	var consumed strings.Builder
	var total float64
	for _, part := range parts {
		consumed.WriteString(part[0])
		// Units are case-sensitive. Lowercasing would silently turn "1M"
		// (month in Grafana interval syntax) into one minute.
		unit, ok := durationUnits[part[2]]
		if !ok {
			return 0, fmt.Errorf("unsupported duration unit %q in %q", part[2], value)
		}
		n, err := strconv.ParseFloat(part[1], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration value %q: %w", part[1], err)
		}
		total += n * unit
	}
	// Reject interior signs and any trailing garbage ("1h-30m", "1h+30m").
	if consumed.String() != body {
		return 0, fmt.Errorf("invalid duration %q", value)
	}
	total *= sign
	if total > maxDurationNanos || total < -maxDurationNanos {
		return 0, fmt.Errorf("duration %q out of range", value)
	}
	return time.Duration(total), nil
}

// Parse validates raw and returns a FieldError carrying full context on failure.
// An empty value is treated as "not set" and returns zero duration with no error.
func Parse(resource, field, raw string) (time.Duration, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	d, err := parseDuration(value)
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
