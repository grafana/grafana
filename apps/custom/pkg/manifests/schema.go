package manifests

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// schemaKeywords are the keywords a served kind's schema keeps: the ones the
// app-sdk copies when it converts a manifest schema for the API server. A
// schema using an unsupported validation keyword would be accepted and then
// served without it, so a constraint such as const or exclusiveMinimum would
// quietly stop applying. Vendor extensions are preserved separately as metadata.
var schemaKeywords = map[string]bool{
	"type": true, "format": true, "title": true, "description": true,
	"default": true, "enum": true, "nullable": true,
	"minimum": true, "maximum": true, "multipleOf": true,
	"minLength": true, "maxLength": true, "pattern": true,
	"minItems": true, "maxItems": true, "uniqueItems": true,
	"minProperties": true, "maxProperties": true, "required": true,
	"properties": true, "items": true, "additionalProperties": true,
	"allOf": true, "anyOf": true, "oneOf": true, "not": true,
	"x-kubernetes-preserve-unknown-fields": true,
}

// ValidateSchema reports every keyword in a CustomKind version's schema that
// serving would drop, and every subschema that isn't an object. Admission
// calls it once per write; KindManifest, which runs on every read, doesn't.
func ValidateSchema(path string, schema map[string]any) error {
	var errs []error
	validateSchema(path, schema, &errs)
	return errors.Join(errs...)
}

func validateSchema(path string, schema map[string]any, errs *[]error) {
	keys := make([]string, 0, len(schema))
	for k := range schema {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !schemaKeywords[k] && !isVendorSchemaExtension(k) {
			*errs = append(*errs, fmt.Errorf("%s: %s is not supported", path, k))
			continue
		}
		v := schema[k]
		switch k {
		case "properties":
			props, ok := v.(map[string]any)
			if !ok {
				*errs = append(*errs, fmt.Errorf("%s.properties must be an object", path))
				continue
			}
			names := make([]string, 0, len(props))
			for name := range props {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				subschema(path+".properties."+name, props[name], errs)
			}
		case "items", "not":
			subschema(path+"."+k, v, errs)
		case "additionalProperties":
			if _, ok := v.(bool); !ok {
				subschema(path+"."+k, v, errs)
			}
		case "allOf", "anyOf", "oneOf":
			list, ok := v.([]any)
			if !ok {
				*errs = append(*errs, fmt.Errorf("%s.%s must be a list", path, k))
				continue
			}
			for i, s := range list {
				subschema(fmt.Sprintf("%s.%s[%d]", path, k, i), s, errs)
			}
		}
	}
}

func isVendorSchemaExtension(name string) bool {
	// Platform extensions can affect serving and must remain explicitly supported.
	return len(name) > len("x-") && strings.HasPrefix(name, "x-") &&
		!strings.HasPrefix(name, "x-kubernetes-") && !strings.HasPrefix(name, "x-grafana-")
}

func subschema(path string, v any, errs *[]error) {
	s, ok := v.(map[string]any)
	if !ok {
		*errs = append(*errs, fmt.Errorf("%s must be a schema object", path))
		return
	}
	validateSchema(path, s, errs)
}
