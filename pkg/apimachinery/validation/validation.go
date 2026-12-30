package validation

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	authlib "github.com/grafana/authlib/types"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// maxGroupLength is set conservatively below the DB column size of 190 (chosen to
// fit MySQL's InnoDB index limit; see pkg/storage/unified/sql/db/migrations/resource_mig.go).
// 128 comfortably covers all known group name patterns (longest observed: ~62 chars)
// while leaving headroom before the DB constraint.
const maxNameLength = 253
const maxNamespaceLength = 40
const minNamespaceLength = 3
const maxGroupLength = 128
const minGroupLength = 3
const maxResourceLength = 40
const minResourceLength = 3

const grafanaNameFmt = `^[a-zA-Z0-9:\-\_\.]*$`
const grafanaNameErrMsg string = "must consist of alphanumeric characters, '-', '_', ':' or '.'"

const qnameCharFmt string = "[A-Za-z0-9]"
const qnameExtCharFmt string = "[-A-Za-z0-9_.]"
const qualifiedNameFmt string = "^(" + qnameCharFmt + qnameExtCharFmt + "*)?" + qnameCharFmt + "$"
const qualifiedNameErrMsg string = "must consist of alphanumeric characters, '-', '_' or '.', and must start and end with an alphanumeric character"

const alphaCharFmt string = "[A-Za-z]"
const resourceCharFmt string = "[A-Za-z0-9-]" // alpha numeric plus dashes
const resourceFmt string = "^" + alphaCharFmt + resourceCharFmt + "*$"
const resourceErrMsg string = "must consist of alphanumeric characters and dashes, and must start with an alphabetic character"

var (
	grafanaNameRegexp   = regexp.MustCompile(grafanaNameFmt).MatchString
	qualifiedNameRegexp = regexp.MustCompile(qualifiedNameFmt).MatchString
	resourceRegexp      = regexp.MustCompile(resourceFmt).MatchString
)

// IsValidGrafanaName checks if the name is a valid to use for a k8s name
// Unlike normal k8s name rules, this allows the name to start with a digit
// This compromise means existing grafana UIDs are valid k8s names without migration
func IsValidGrafanaName(name string) []string {
	s := len(name)
	switch {
	case s == 0:
		return []string{"name may not be empty"}
	case s > maxNameLength:
		return []string{"name is too long"}
	}

	if !grafanaNameRegexp(name) {
		return []string{"name " + validation.RegexError(grafanaNameErrMsg, grafanaNameFmt, "MyName", "my.name", "abc-123")}
	}
	// In standard k8s, it must not start with a number
	// however that would force us to update many many many existing resources
	// so we will be slightly more lenient than standard k8s
	return nil
}

// reservedNames would collide with the subresource paths mounted next to an
// object, for example .../folders/trash.
var reservedNames = []string{"search", "trash", "history", "query", utils.ListKeysPathSegment}

// IsReservedName checks if the name is one a new resource may not be saved under.
//
// Kept out of IsValidGrafanaName because that also validates the keys of stored
// data as it is read. Some resources were saved under these names before they
// were reserved, and they have to stay readable so they can be moved or deleted.
func IsReservedName(name string) []string {
	if slices.ContainsFunc(reservedNames, func(reserved string) bool {
		return strings.EqualFold(name, reserved)
	}) {
		return []string{"name is reserved"}
	}
	return nil
}

// IsValidNewObjectScope checks a new object's namespace is a Grafana one and a
// cluster-scoped name is not, so their storage keys can't share a prefix.
// Only for creates: objects stored before this rule must stay usable.
func IsValidNewObjectScope(namespace, name string) []string {
	if namespace == "" {
		if isGrafanaNamespace(name) || isLegacyStackNamespace(name) {
			return []string{"cluster-scoped name may not be a namespace"}
		}
		return nil
	}
	if !isGrafanaNamespace(namespace) {
		return []string{"namespace must be default, org-<id> or stacks-<id>"}
	}
	return nil
}

// isGrafanaNamespace reports whether ns is default, org-<id> or stacks-<id>.
// ParseNamespace accepts any other value with an unknown org (-1).
func isGrafanaNamespace(ns string) bool {
	info, err := authlib.ParseNamespace(ns)
	return err == nil && info.OrgID > 0
}

// isLegacyStackNamespace reports whether ns is stack-<id>, the cloud namespace
// before Grafana 11.3. Objects stored under it are still there.
func isLegacyStackNamespace(ns string) bool {
	id, ok := strings.CutPrefix(ns, "stack-")
	if !ok {
		return false
	}
	stackID, err := strconv.ParseInt(id, 10, 64)
	return err == nil && stackID > 0
}

// If the value is not valid, a list of error strings is returned.
// Otherwise an empty list (or nil) is returned.
func IsValidNamespace(namespace string) []string {
	s := len(namespace)
	switch {
	case s == 0:
		return nil // empty is OK
	case s > maxNamespaceLength:
		return []string{"namespace is too long"}
	case s < minNamespaceLength:
		return []string{"namespace is too short"}
	}
	if !qualifiedNameRegexp(namespace) {
		return []string{"namespace " + validation.RegexError(qualifiedNameErrMsg, qualifiedNameFmt, "MyName", "my.name", "abc-123")}
	}
	return nil
}

// If the value is not valid, a list of error strings is returned.
// Otherwise an empty list (or nil) is returned.
func IsValidGroup(group string) []string {
	s := len(group)
	switch {
	case s > maxGroupLength:
		return []string{"group is too long"}
	case s < minGroupLength:
		return []string{"group is too short"}
	}
	if !qualifiedNameRegexp(group) {
		return []string{"group " + validation.RegexError(qualifiedNameErrMsg, qualifiedNameFmt, "dashboard.grafana.app", "grafana-loki-datasource")}
	}
	return nil
}

// If the value is not valid, a list of error strings is returned.
// Otherwise an empty list (or nil) is returned.
func IsValidResource(resource string) []string {
	s := len(resource)
	switch {
	case s > maxResourceLength:
		return []string{"resource is too long"}
	case s < minResourceLength:
		return []string{"resource is too short"}
	}
	if !resourceRegexp(resource) {
		return []string{"resource " + validation.RegexError(resourceErrMsg, resourceFmt, "dashboards", "folders")}
	}
	return nil
}
