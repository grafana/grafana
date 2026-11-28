package settingsschema

import (
	"encoding/json"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"unicode/utf8"
)

// The formats are the ones the settings form checks, so a value the form lets
// through is not refused here.
var (
	uriFormat      = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://[^\s/?#][^\s]*$`)
	emailFormat    = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
	durationFormat = regexp.MustCompile(`^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h|d|w))+$`)
)

const (
	// maxPatternLength bounds a schema's pattern. A longer one is not applied.
	maxPatternLength = 4096
	// maxPatternInput bounds a string a pattern is matched against. A longer
	// value is refused as too long, so a request cannot make a pattern run over megabytes.
	maxPatternInput = 65536
)

// checker is the state shared by one validation.
type checker struct {
	secrets  map[string]bool
	patterns *sync.Map
}

// pattern returns the compiled pattern, or nil when it is too long or Go cannot
// compile it. Both are the plugin author's bug and must not block saving.
// Compiled patterns are kept on the schema, so a request does not recompile.
func (c *checker) pattern(p string) *regexp.Regexp {
	if len(p) > maxPatternLength {
		return nil
	}
	if cached, ok := c.patterns.Load(p); ok {
		re, _ := cached.(*regexp.Regexp)
		return re
	}
	re, err := regexp.Compile(p)
	if err != nil {
		re = nil
	}
	c.patterns.Store(p, re)
	return re
}

// Error is one invalid value. Message never contains the value itself.
type Error struct {
	// Path is `jsonData.a.b` or `secureJsonData.<key>`.
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Validate checks the settings a client wants to save. jsonData is checked
// against the schema's spec, as far as the spec uses the vocabulary of the
// README (unknown keywords and unknown jsonData keys are ignored). secureJsonData
// keys must be declared, and a required secret must be sent or already be set.
// secretsSet holds the keys of the secrets that are already stored.
func (s *Schema) Validate(jsonData map[string]any, secureJSONData map[string]string, secretsSet map[string]bool) []Error {
	if !s.HasForm() {
		return nil
	}
	var errs []Error
	secrets := make(map[string]bool, len(s.SecureValues))
	for _, v := range s.SecureValues {
		secrets[v.Key] = true
	}

	ck := &checker{secrets: secrets, patterns: &s.patterns}
	// Only the top level of jsonData is checked: a secret is never nested.
	for _, v := range s.SecureValues {
		if !isUnset(jsonData[v.Key]) {
			errs = append(errs, Error{Path: "jsonData." + v.Key, Message: "must be set as a secure value"})
		}
	}
	validateNode(s.Spec, jsonData, "jsonData", ck, &errs)

	keys := make([]string, 0, len(secureJSONData))
	for k := range secureJSONData {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !secrets[k] {
			errs = append(errs, Error{Path: "secureJsonData." + k, Message: "is not a secure value this plugin declares"})
			continue
		}
		// An empty value deletes the secret, so there is nothing to check.
		if secureJSONData[k] == "" {
			continue
		}
		props, _ := s.Spec["properties"].(map[string]any)
		if prop, ok := props[k].(map[string]any); ok {
			add := func(msg string) { errs = append(errs, Error{Path: "secureJsonData." + k, Message: msg}) }
			validateString(lengthAndPattern(prop), secureJSONData[k], ck, add)
		}
	}
	for _, v := range s.SecureValues {
		if !v.Required {
			continue
		}
		if sent, ok := secureJSONData[v.Key]; ok {
			if sent == "" {
				errs = append(errs, Error{Path: "secureJsonData." + v.Key, Message: "is required"})
			}
			continue
		}
		if !secretsSet[v.Key] {
			errs = append(errs, Error{Path: "secureJsonData." + v.Key, Message: "is required"})
		}
	}
	return errs
}

// lengthAndPattern is the part of a string node that applies to a secret.
// Formats are left out: a secret is not shown or parsed.
func lengthAndPattern(node map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range []string{"minLength", "maxLength", "pattern"} {
		if v, ok := node[k]; ok {
			out[k] = v
		}
	}
	return out
}

// validateNode checks value against one schema node. A nil value, and an empty
// string for an optional field, mean "not set": a form clears a field that way.
func validateNode(schema map[string]any, value any, path string, ck *checker, errs *[]Error) {
	add := func(msg string) { *errs = append(*errs, Error{Path: path, Message: msg}) }

	if value == nil {
		return
	}
	if str, ok := value.(string); ok && str == "" {
		if typ, _ := schema["type"].(string); typ == "string" || typ == "" {
			return
		}
	}

	typ, _ := schema["type"].(string)
	if typ != "" && !typeMatches(typ, value) {
		add("must be " + typeDescription(typ))
		return
	}

	if enum, ok := schema["enum"].([]any); ok && !containsValue(enum, value) {
		add("must be one of the allowed values")
		return
	}
	if choices, ok := schema["oneOf"].([]any); ok {
		consts, all := constsOf(choices)
		if all && len(consts) > 0 && !containsValue(consts, value) {
			add("must be one of the allowed values")
			return
		}
	}

	switch v := value.(type) {
	case string:
		validateString(schema, v, ck, add)
	case map[string]any:
		validateObject(schema, v, path, ck, errs)
	case []any:
		validateArray(schema, v, path, ck, errs, add)
	default:
		if n, ok := toFloat(value); ok {
			validateNumber(schema, n, add)
		}
	}
}

func validateString(schema map[string]any, v string, ck *checker, add func(string)) {
	n := utf8.RuneCountInString(v)
	if min, ok := toFloat(schema["minLength"]); ok && float64(n) < min {
		add("must be at least " + formatNumber(min) + " characters")
	}
	if max, ok := toFloat(schema["maxLength"]); ok && float64(n) > max {
		add("must be at most " + formatNumber(max) + " characters")
	}
	if p, ok := schema["pattern"].(string); ok {
		if len(v) > maxPatternInput {
			add("is too long")
		} else if re := ck.pattern(p); re != nil && !re.MatchString(v) {
			add("must match the required pattern")
		}
	}
	if f, ok := schema["format"].(string); ok {
		switch f {
		case "uri":
			if !uriFormat.MatchString(v) {
				add("must be a valid URI")
			}
		case "email":
			if !emailFormat.MatchString(v) {
				add("must be a valid email address")
			}
		case "duration":
			if !durationFormat.MatchString(v) {
				add("must be a valid duration, for example 30s or 5m")
			}
		}
	}
}

func validateNumber(schema map[string]any, n float64, add func(string)) {
	if min, ok := toFloat(schema["minimum"]); ok && n < min {
		add("must be at least " + formatNumber(min))
	}
	if max, ok := toFloat(schema["maximum"]); ok && n > max {
		add("must be at most " + formatNumber(max))
	}
}

func validateObject(schema map[string]any, v map[string]any, path string, ck *checker, errs *[]Error) {
	props, _ := schema["properties"].(map[string]any)
	if required, ok := schema["required"].([]any); ok {
		for _, r := range required {
			key, ok := r.(string)
			// A secret is required through secureValues, not through jsonData.
			if !ok || ck.secrets[key] {
				continue
			}
			if isUnset(v[key]) {
				*errs = append(*errs, Error{Path: path + "." + key, Message: "is required"})
			}
		}
	}

	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	additional, _ := schema["additionalProperties"].(map[string]any)
	for _, k := range keys {
		if prop, ok := props[k].(map[string]any); ok {
			validateNode(prop, v[k], path+"."+k, ck, errs)
		} else if additional != nil {
			validateNode(additional, v[k], path+"."+k, ck, errs)
		}
	}
}

func validateArray(schema map[string]any, v []any, path string, ck *checker, errs *[]Error, add func(string)) {
	if min, ok := toFloat(schema["minItems"]); ok && float64(len(v)) < min {
		add("must have at least " + formatNumber(min) + " items")
	}
	if max, ok := toFloat(schema["maxItems"]); ok && float64(len(v)) > max {
		add("must have at most " + formatNumber(max) + " items")
	}
	if items, ok := schema["items"].(map[string]any); ok {
		for i, item := range v {
			validateNode(items, item, path+"["+strconv.Itoa(i)+"]", ck, errs)
		}
	}
}

func isUnset(v any) bool {
	if v == nil {
		return true
	}
	s, ok := v.(string)
	return ok && s == ""
}

func typeMatches(typ string, v any) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := toFloat(v)
		return ok
	case "integer":
		n, ok := toFloat(v)
		return ok && n == math.Trunc(n)
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	}
	return true
}

func typeDescription(typ string) string {
	switch typ {
	case "integer":
		return "a whole number"
	case "number":
		return "a number"
	case "boolean":
		return "true or false"
	case "array":
		return "a list"
	case "object":
		return "an object"
	}
	return "a " + typ
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func formatNumber(n float64) string {
	return strconv.FormatFloat(n, 'f', -1, 64)
}

func constsOf(choices []any) ([]any, bool) {
	out := make([]any, 0, len(choices))
	for _, c := range choices {
		m, ok := c.(map[string]any)
		if !ok {
			return nil, false
		}
		cv, ok := m["const"]
		if !ok {
			return nil, false
		}
		out = append(out, cv)
	}
	return out, true
}

func containsValue(set []any, v any) bool {
	for _, c := range set {
		if equalValues(c, v) {
			return true
		}
	}
	return false
}

func equalValues(a, b any) bool {
	fa, aNum := toFloat(a)
	fb, bNum := toFloat(b)
	if aNum || bNum {
		return aNum && bNum && fa == fb
	}
	return reflect.DeepEqual(a, b)
}
