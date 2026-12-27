package ldap

import (
	"strings"

	"github.com/go-ldap/ldap/v3"
)

func IsMemberOf(memberOf []string, group string) bool {
	if group == "*" {
		return true
	}

	for _, member := range memberOf {
		if strings.EqualFold(member, group) {
			return true
		}
	}
	return false
}

// isSameDN reports whether two distinguished names refer to the same entry.
// Attribute types and values are compared without regard to case, and spaces
// around the separators are not significant. A string that is not a DN is
// only equal to itself.
func isSameDN(a, b string) bool {
	if a == b {
		return true
	}

	dnA, err := ldap.ParseDN(a)
	if err != nil {
		return false
	}

	dnB, err := ldap.ParseDN(b)
	if err != nil {
		return false
	}

	return dnA.EqualFold(dnB)
}

func appendIfNotEmpty(slice []string, values ...string) []string {
	for _, v := range values {
		if v != "" {
			slice = append(slice, v)
		}
	}
	return slice
}

func getAttribute(name string, entry *ldap.Entry) string {
	if strings.ToLower(name) == "dn" {
		return entry.DN
	}

	for _, attr := range entry.Attributes {
		if strings.EqualFold(attr.Name, name) {
			if len(attr.Values) > 0 {
				return attr.Values[0]
			}
		}
	}
	return ""
}

func getArrayAttribute(name string, entry *ldap.Entry) []string {
	if strings.ToLower(name) == "dn" {
		return []string{entry.DN}
	}

	for _, attr := range entry.Attributes {
		if strings.EqualFold(attr.Name, name) && len(attr.Values) > 0 {
			return attr.Values
		}
	}
	return []string{}
}
