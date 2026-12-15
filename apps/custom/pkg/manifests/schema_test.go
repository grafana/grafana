package manifests

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateSchemaAcceptsWhatServingKeeps(t *testing.T) {
	schema := map[string]any{
		"type":     "object",
		"required": []any{"title"},
		"properties": map[string]any{
			"title": map[string]any{"type": "string", "minLength": 1, "maxLength": 40, "pattern": "^[a-z]+$", "description": "d"},
			"size":  map[string]any{"type": "integer", "minimum": 0, "maximum": 10, "multipleOf": 2, "default": 2},
			"color": map[string]any{"type": "string", "enum": []any{"red", "blue"}, "nullable": true},
			"tags":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1, "maxItems": 5, "uniqueItems": true},
			"labels": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"},
				"minProperties": 0, "maxProperties": 5},
			"open":   map[string]any{"type": "object", "additionalProperties": true},
			"free":   map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true},
			"either": map[string]any{"anyOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "integer"}}},
			"notA":   map[string]any{"not": map[string]any{"type": "string", "enum": []any{"a"}}},
		},
	}
	require.NoError(t, ValidateSchema("schema", schema))
}

func TestValidateSchemaRejectsWhatServingDrops(t *testing.T) {
	for _, tc := range []struct {
		name   string
		schema map[string]any
		want   string
	}{
		{"const", map[string]any{"type": "object", "properties": map[string]any{
			"title": map[string]any{"type": "string", "const": "fixed"}}},
			"schema.properties.title: const is not supported"},
		{"exclusiveMinimum", map[string]any{"type": "integer", "exclusiveMinimum": true, "minimum": 0},
			"schema: exclusiveMinimum is not supported"},
		{"ref", map[string]any{"$ref": "#/components/schemas/Other"},
			"schema: $ref is not supported"},
		{"other extensions", map[string]any{"type": "object", "x-kubernetes-int-or-string": true},
			"schema: x-kubernetes-int-or-string is not supported"},
		{"Kubernetes validation", map[string]any{"x-kubernetes-validations": []any{map[string]any{"rule": "false"}}},
			"schema: x-kubernetes-validations is not supported"},
		{"Grafana extension", map[string]any{"x-grafana-unknown": true},
			"schema: x-grafana-unknown is not supported"},
		{"empty extension name", map[string]any{"x-": true},
			"schema: x- is not supported"},
		{"nested in items", map[string]any{"type": "array", "items": map[string]any{"type": "string", "readOnly": true}},
			"schema.items: readOnly is not supported"},
		{"nested in a junction", map[string]any{"oneOf": []any{map[string]any{"type": "string", "example": "x"}}},
			"schema.oneOf[0]: example is not supported"},
		{"a property that isn't a schema", map[string]any{"properties": map[string]any{"title": "string"}},
			"schema.properties.title must be a schema object"},
		{"tuple items", map[string]any{"type": "array", "items": []any{map[string]any{"type": "string"}}},
			"schema.items must be a schema object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSchema("schema", tc.schema)
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestValidateSchemaAcceptsVendorExtensions(t *testing.T) {
	extensions := map[string]any{
		"type":           "string",
		"x-catalog-type": "relationship",
		"x-catalog-ref": map[string]any{
			"kind": "Team", "verb": "ownedBy", "direction": "outgoing",
			"properties": "metadata, not a subschema", "const": "metadata, not a constraint",
		},
		"x-catalog-options": []any{"one", map[string]any{"two": 2}},
		"x-catalog-enabled": true,
		"x-catalog-order":   3,
		"x-catalog-empty":   nil,
	}
	for name, schema := range map[string]map[string]any{
		"root":                 extensions,
		"properties":           {"properties": map[string]any{"owner": extensions}},
		"items":                {"items": extensions},
		"additionalProperties": {"additionalProperties": extensions},
		"allOf":                {"allOf": []any{extensions}},
		"anyOf":                {"anyOf": []any{extensions}},
		"oneOf":                {"oneOf": []any{extensions}},
		"not":                  {"not": extensions},
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, ValidateSchema("schema", schema))
		})
	}
}

func TestValidateSchemaReportsEveryKeyword(t *testing.T) {
	err := ValidateSchema("schema", map[string]any{"type": "object", "const": 1, "example": 2})
	require.EqualError(t, err, "schema: const is not supported\nschema: example is not supported")
}
