// Package buildedition identifies the graph selected by legacy Go build invocations.
package buildedition

import (
	"runtime/debug"
	"strings"
)

type Edition string

const (
	OSS        Edition = "oss"
	Enterprise Edition = "enterprise"
	Pro        Edition = "pro"
)

func (e Edition) IsEnterprise() bool {
	return e == Enterprise || e == Pro
}

// Current identifies builds that still use the existing Enterprise and Pro Wire tags.
func Current() Edition {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return OSS
	}
	for _, setting := range info.Settings {
		if setting.Key == "-tags" {
			return fromTags(setting.Value)
		}
	}
	return OSS
}

func fromTags(value string) Edition {
	tags := strings.Fields(strings.ReplaceAll(value, ",", " "))
	edition := OSS
	for _, tag := range tags {
		switch tag {
		case "pro":
			return Pro
		case "enterprise":
			edition = Enterprise
		}
	}
	return edition
}
