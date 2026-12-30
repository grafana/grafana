package validation_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	k8sValidation "k8s.io/apimachinery/pkg/util/validation"

	"github.com/grafana/grafana/pkg/apimachinery/validation"
)

func TestValidation(t *testing.T) {
	// We are not using the out-of-the-box "isQualifiedName" because it allows slashes
	rsp := k8sValidation.IsQualifiedName("hello/world")
	require.Nil(t, rsp, "standard qualified name allows a slash")

	t.Run("name", func(t *testing.T) {
		tests := []struct {
			name   string
			input  []string // variations that produce the same output
			expect []string
		}{{
			name:   "empty",
			input:  []string{""},
			expect: []string{"name may not be empty"},
		}, {
			name:   "too long",
			input:  []string{strings.Repeat("0", 254)},
			expect: []string{"name is too long"},
		}, {
			name: "ok",
			input: []string{
				"hello",
				"trash", // reserved for new resources, but still a readable name
				"search",
				strings.Repeat("0", 253), // very long starts with number
				"hello-world",
				"hello.world",
				"hello_world",
				"hello:world",
				"123456",  // starts with numbers
				"aBCDEFG", // with capitals
			},
		}, {
			name: "bad input",
			expect: []string{
				"name must consist of alphanumeric characters, '-', '_', ':' or '.' (e.g. 'MyName',  or 'my.name',  or 'abc-123', regex used for validation is '^[a-zA-Z0-9:\\-\\_\\.]*$')",
			},
			input: []string{
				"hello world",
				"hello!",
				"hello~",
				"hello ",
				"hello*",
				"hello+",
				"hello=",
				"hello%",
				"hello/world",
			},
		}}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				for _, input := range tt.input {
					output := validation.IsValidGrafanaName(input)
					require.Equal(t, tt.expect, output, "input: %s", input)
				}
			})
		}
	})

	t.Run("namespace", func(t *testing.T) {
		tests := []struct {
			name   string
			input  []string // variations that produce the same output
			expect []string
		}{{
			name:  "empty is OK",
			input: []string{""},
		}, {
			name:   "too long",
			input:  []string{strings.Repeat("0", 41)},
			expect: []string{"namespace is too long"},
		}, {
			name:   "too short",
			expect: []string{"namespace is too short"},
			input:  []string{"a", "1", "aa"},
		}, {
			name: "ok",
			input: []string{
				"hello",
				strings.Repeat("a", 40), // long... alpha
				"hello-world",
				"hello.world",
				"hello_world",
				"default",
				"stacks-123456", // ends with a number
				"org-3",         // ends with a number
				"1234",          // just a numbers
				"aaa",
			},
		}, {
			name: "bad input",
			expect: []string{
				"namespace must consist of alphanumeric characters, '-', '_' or '.', and must start and end with an alphanumeric character (e.g. 'MyName',  or 'my.name',  or 'abc-123', regex used for validation is '^([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9]$')",
			},
			input: []string{
				"_bad_input", // starts with non-alpha
				"hello world",
				"hello!",
				"hello~",
				"hello ",
				"hello*",
				"hello+",
				"hello=",
				"hello%",
				"hello/world",
			},
		}}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				for _, input := range tt.input {
					output := validation.IsValidNamespace(input)
					require.Equal(t, tt.expect, output, "input: %s", input)
				}
			})
		}
	})

	t.Run("group", func(t *testing.T) {
		tests := []struct {
			name   string
			input  []string // variations that produce the same output
			expect []string
		}{{
			name:   "too long",
			expect: []string{"group is too long"},
			input:  []string{strings.Repeat("0", 129)},
		}, {
			name:   "too short",
			expect: []string{"group is too short"},
			input:  []string{"a", "1", "aa"},
		}, {
			name: "ok",
			input: []string{
				"hello",
				strings.Repeat("a", 128), // long... alpha
				"dashboard.grafana.app",
				"prometheus-datasource",
				"1234", // just a numbers
				"aaa",
			},
		}, {
			name: "bad input",
			expect: []string{
				"group must consist of alphanumeric characters, '-', '_' or '.', and must start and end with an alphanumeric character (e.g. 'dashboard.grafana.app',  or 'grafana-loki-datasource', regex used for validation is '^([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9]$')",
			},
			input: []string{
				"_bad_input", // starts with non-alpha
				"hello world",
				"hello!",
				"hello~",
				"hello ",
				"hello*",
				"hello+",
				"hello=",
				"hello%",
				"hello/world",
			},
		}}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				for _, input := range tt.input {
					output := validation.IsValidGroup(input)
					require.Equal(t, tt.expect, output, "input: %s", input)
				}
			})
		}
	})

	t.Run("resource", func(t *testing.T) {
		tests := []struct {
			name   string
			input  []string // variations that produce the same output
			expect []string
		}{{
			name:   "too long",
			expect: []string{"resource is too long"},
			input:  []string{strings.Repeat("0", 41)},
		}, {
			name:   "too short",
			expect: []string{"resource is too short"},
			input:  []string{"a", "1", "aa"},
		}, {
			name: "ok",
			input: []string{
				"hello",
				strings.Repeat("a", 40), // long... alpha
				"dashboards",
				"folders",
				"folders123",
				"aaa",
				"hello-world",
				"hello-world-",
			},
		}, {
			name: "bad input",
			expect: []string{
				"resource must consist of alphanumeric characters and dashes, and must start with an alphabetic character (e.g. 'dashboards',  or 'folders', regex used for validation is '^[A-Za-z][A-Za-z0-9-]*$')",
			},
			input: []string{
				"_bad_input",
				"hello world",
				"hello!",
				"hello~",
				"hello ",
				"hello*",
				"hello+",
				"hello=",
				"hello%",
				"hello/world",
			},
		}}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				for _, input := range tt.input {
					output := validation.IsValidResource(input)
					require.Equal(t, tt.expect, output, "input: %s", input)
				}
			})
		}
	})
}

func TestIsReservedName(t *testing.T) {
	for _, name := range []string{"search", "TRASH", "History", "QuErY", "list-keys", "LIST-KEYS"} {
		require.Equal(t, []string{"name is reserved"}, validation.IsReservedName(name), "input: %s", name)
	}

	for _, name := range []string{"hello", "trash-old", "searching", "my.query", "list-key", "listkeys", ""} {
		require.Nil(t, validation.IsReservedName(name), "input: %s", name)
	}

	// Reserved names have to stay valid so data already saved under them can
	// still be read, moved or deleted.
	require.Nil(t, validation.IsValidGrafanaName("trash"))
	require.Nil(t, validation.IsValidGrafanaName("list-keys"))
}

func TestIsValidNewObjectScope(t *testing.T) {
	for _, tc := range []struct{ namespace, name string }{
		{"default", "default"},
		{"org-2", "stacks-1"},
		{"stacks-123", "widget"},
		{"", "database"},
		{"", "org-x"},
		{"", "stacks-"},
		{"", "stack-"},
		{"", "stack-x"},
	} {
		require.Nil(t, validation.IsValidNewObjectScope(tc.namespace, tc.name), "input: %q/%q", tc.namespace, tc.name)
	}

	for _, ns := range []string{"database", "stack-1", "org-1", "org-0", "org-x", "stacks-0", "stacks-x", "test-namespace"} {
		require.Equal(t, []string{"namespace must be default, org-<id> or stacks-<id>"}, validation.IsValidNewObjectScope(ns, "widget"), "input: %s", ns)
	}

	for _, name := range []string{"default", "org-2", "stacks-123", "stack-123"} {
		require.Equal(t, []string{"cluster-scoped name may not be a namespace"}, validation.IsValidNewObjectScope("", name), "input: %s", name)
	}

	// Objects saved before the rule have to stay readable.
	require.Nil(t, validation.IsValidNamespace("stack-1"))
	require.Nil(t, validation.IsValidGrafanaName("stacks-123"))
}
