package util_test

import (
	"testing"

	"github.com/grafana/grafana/pkg/util"
)

func TestIsSvg(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input    string
		expected bool
	}{
		"empty":                           {"", false},
		"html page":                       {"<html><head></head><body></body></html>", false},
		"html page with DOCTYPE":          {"<!DOCTYPE html><html><head></head><body></body></html>", false},
		"empty svg":                       {"<svg></svg>", true},
		"svg with attributes":             {"<svg xmlns=\"http://www.w3.org/2000/svg\" version=\"1.1\"></svg>", true},
		"svg with content":                {"<svg><circle cx=\"50\" cy=\"50\" r=\"40\" stroke=\"black\" stroke-width=\"2\" fill=\"red\" /></svg>", true},
		"svg with attributes and content": {"<svg xmlns=\"http://www.w3.org/2000/svg\" version=\"1.1\"><circle cx=\"50\" cy=\"50\" r=\"40\" stroke=\"black\" stroke-width=\"2\" fill=\"red\" /></svg>", true},
		"svg with comments":               {"<svg><!-- comment --></svg>", true},
		"svg with doctype":                {"<!DOCTYPE svg><svg></svg>", true},
		"svg with xml declaration":        {"<?xml version=\"1.0\" encoding=\"UTF-8\"?><svg></svg>", true},
		"realistic svg": {`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE svg>
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" version="1.1" width="100" height="100">
  <circle cx="50" cy="50" r="40" stroke="black" stroke-width="2" fill="red" />
  <text x="50" y="50" font-family="Arial" font-size="20" fill="white" text-anchor="middle">Hello</text>
</svg>`, true},
		"svg with asterisk in text":                 {"<svg><text>a * b</text></svg>", true},
		"svg with CSS wildcard selector":            {`<svg><style>* { fill: red; }</style><rect width="10" height="10"/></svg>`, true},
		"svg with multibyte utf8 in first 24 bytes": {"<svg><title>Café — naïve</title></svg>", true},
		// isBinary only inspects runes starting before byte 24 and skips inputs shorter than 24 bytes.
		"svg with multibyte utf8 straddling byte 24":   {`<svg xmlns="a" id="ééééé"></svg>`, true},
		"svg with literal replacement character":       {"<svg><title>\xef\xbf\xbd</title></svg>", true},
		"svg with truncated utf8 straddling byte 24":   {"<svg xmlns=\"a\" id=\"éé\xc3\"></svg>", false},
		"svg with invalid utf8 byte in first 24 bytes": {"<svg><title>\xff</title></svg>", false},
		"svg with control byte in first 24 bytes":      {"<svg><title>\x01</title></svg>", false},
		"html wrapping svg":                            {"<html><svg></svg></html>", false},
		"svg with trailing html":                       {"<svg></svg><div>extra</div>", false},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			result := util.IsSVG([]byte(test.input))
			if result != test.expected {
				t.Errorf("expected IsSVG to return %v, got %v", test.expected, result)
			}
		})
	}
}
