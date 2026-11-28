package settingsschema

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	openapierrors "k8s.io/kube-openapi/pkg/validation/errors"
	"k8s.io/kube-openapi/pkg/validation/spec"
	"k8s.io/kube-openapi/pkg/validation/strfmt"
	"k8s.io/kube-openapi/pkg/validation/validate"
)

const (
	// maxPatternLength bounds a schema's pattern. A longer one is not applied.
	maxPatternLength = 4096
	// maxPatternInput bounds a string a pattern is matched against. A longer
	// value is refused as too long, so a request cannot make a pattern run over megabytes.
	maxPatternInput = 65536
)

const (
	jsonDataRoot = "jsonData"
	secureRoot   = "secure"
)

// The formats are the ones the settings form checks, so a value the form lets
// through is not refused here. Formats the form does not know are not checked.
var (
	uriFormat      = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://[^\s/?#][^\s]*$`)
	emailFormat    = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
	durationFormat = regexp.MustCompile(`^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h|d|w))+$`)

	formatMessages = map[string]string{
		"uri":      "must be a valid URI",
		"email":    "must be a valid email address",
		"duration": "must be a valid duration, for example 30s or 5m",
	}
	formats = newFormats()
)

// newFormats registers only the form's formats: kube-openapi's defaults
// (hostname, date-time, ipv4, ...) would refuse values the form lets through.
func newFormats() strfmt.Registry {
	r := strfmt.NewSeededFormats(nil, nil)
	u, e, d := strfmt.URI(""), strfmt.Email(""), strfmt.Duration(0)
	r.Add("uri", &u, uriFormat.MatchString)
	r.Add("email", &e, emailFormat.MatchString)
	r.Add("duration", &d, durationFormat.MatchString)
	return r
}

// Error is one invalid value. Message never contains the value itself.
type Error struct {
	// Path is `jsonData.<dotted path>` or `secure.<key>`.
	Path    string `json:"path"`
	Message string `json:"message"`
}

// SecretState is what one write does to the plugin's secure values.
type SecretState struct {
	// Sent holds the keys the write names, with the value it creates. The
	// value is "" when the write keeps or removes the key.
	Sent map[string]string
	// Set holds the keys that have a value once the write is applied.
	Set map[string]bool
}

// Validator checks settings against one plugin's settings schema. It is safe
// for concurrent use.
type Validator struct {
	settings *pluginschema.Settings
	// jsonData is the spec prepared for kube-openapi: without the secret
	// properties, refs or patterns Go cannot run, and with const choices as enums.
	jsonData *spec.Schema
	secrets  map[string]pluginschema.SecureValueInfo
	// secretRules are the length and pattern rules of each secret's property.
	secretRules map[string]*spec.Schema
}

// NewValidator prepares a validator for a plugin's settings schema. A nil
// validator validates nothing, as does one for nil settings.
func NewValidator(s *pluginschema.Settings) (*Validator, error) {
	if s.IsZero() {
		return nil, nil
	}
	if _, err := secureKeys(s.SecureValues); err != nil {
		return nil, err
	}
	v := &Validator{
		settings:    s,
		secrets:     make(map[string]pluginschema.SecureValueInfo, len(s.SecureValues)),
		secretRules: map[string]*spec.Schema{},
	}
	for _, sv := range s.SecureValues {
		v.secrets[sv.Key] = sv
	}
	if s.Spec == nil {
		return v, nil
	}
	prepared, err := copySchema(s.Spec)
	if err != nil {
		return nil, err
	}
	for key := range v.secrets {
		if p, ok := prepared.Properties[key]; ok {
			rules := &spec.Schema{SchemaProps: spec.SchemaProps{MinLength: p.MinLength, MaxLength: p.MaxLength, Pattern: p.Pattern}}
			prepare(rules)
			v.secretRules[key] = rules
		}
		// A secret is required through secureValues and set through secure,
		// never through jsonData.
		delete(prepared.Properties, key)
		prepared.Required = slices.DeleteFunc(prepared.Required, func(r string) bool { return r == key })
	}
	prepare(prepared)
	v.jsonData = prepared
	return v, nil
}

// Settings returns the settings schema the validator checks against.
func (v *Validator) Settings() *pluginschema.Settings {
	if v == nil {
		return nil
	}
	return v.settings
}

func copySchema(s *spec.Schema) (*spec.Schema, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("settings.spec: %w", err)
	}
	out := &spec.Schema{}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("settings.spec: %w", err)
	}
	return out, nil
}

// prepare rewrites a schema node, and the nodes below it, into what the
// kube-openapi validator checks as the settings form does.
func prepare(s *spec.Schema) {
	// kube-openapi panics on a ref; the schema file has nothing to resolve it against.
	if s.Ref.String() != "" {
		*s = spec.Schema{}
		return
	}
	// A pattern that is too long, or that Go cannot compile, is the plugin
	// author's bug and must not block saving.
	if s.Pattern != "" {
		if _, err := regexp.Compile(s.Pattern); err != nil || len(s.Pattern) > maxPatternLength {
			s.Pattern = ""
		}
	}
	// kube-openapi has no const. The form offers a oneOf of consts as a choice.
	if c, ok := s.ExtraProps["const"]; ok && s.Enum == nil {
		s.Enum = []any{c}
	}
	if consts, ok := constsOf(s.OneOf); ok {
		s.Enum, s.OneOf = consts, nil
	}
	if consts, ok := constsOf(s.AnyOf); ok {
		s.Enum, s.AnyOf = consts, nil
	}
	// A ref is checked as anything, below. Under oneOf that can make a valid
	// value match two branches, and under not match the negation, so those
	// keywords are left out instead of refusing what the plugin accepts.
	if slices.ContainsFunc(s.OneOf, containsRef) {
		s.OneOf = nil
	}
	if slices.ContainsFunc(s.AnyOf, containsRef) {
		s.AnyOf = nil
	}
	if s.Not != nil && containsRef(*s.Not) {
		s.Not = nil
	}

	for k, p := range s.Properties {
		prepare(&p)
		s.Properties[k] = p
	}
	for k, p := range s.PatternProperties {
		prepare(&p)
		s.PatternProperties[k] = p
	}
	if s.AdditionalProperties != nil && s.AdditionalProperties.Schema != nil {
		prepare(s.AdditionalProperties.Schema)
	}
	if s.AdditionalItems != nil && s.AdditionalItems.Schema != nil {
		prepare(s.AdditionalItems.Schema)
	}
	if s.Items != nil {
		if s.Items.Schema != nil {
			prepare(s.Items.Schema)
		}
		for i := range s.Items.Schemas {
			prepare(&s.Items.Schemas[i])
		}
	}
	for _, list := range [][]spec.Schema{s.AllOf, s.AnyOf, s.OneOf} {
		for i := range list {
			prepare(&list[i])
		}
	}
	if s.Not != nil {
		prepare(s.Not)
	}
	// Dependencies and definitions are not used by the form.
	s.Dependencies = nil
	s.Definitions = nil
}

// containsRef reports whether a schema node, or one below it, is a ref.
func containsRef(s spec.Schema) bool {
	if s.Ref.String() != "" {
		return true
	}
	for _, p := range s.Properties {
		if containsRef(p) {
			return true
		}
	}
	for _, p := range s.PatternProperties {
		if containsRef(p) {
			return true
		}
	}
	for _, sub := range []*spec.SchemaOrBool{s.AdditionalProperties, s.AdditionalItems} {
		if sub != nil && sub.Schema != nil && containsRef(*sub.Schema) {
			return true
		}
	}
	if s.Items != nil {
		if s.Items.Schema != nil && containsRef(*s.Items.Schema) {
			return true
		}
		if slices.ContainsFunc(s.Items.Schemas, containsRef) {
			return true
		}
	}
	for _, list := range [][]spec.Schema{s.AllOf, s.AnyOf, s.OneOf} {
		if slices.ContainsFunc(list, containsRef) {
			return true
		}
	}
	return s.Not != nil && containsRef(*s.Not)
}

func constsOf(choices []spec.Schema) ([]any, bool) {
	if len(choices) == 0 {
		return nil, false
	}
	out := make([]any, 0, len(choices))
	for _, c := range choices {
		v, ok := c.ExtraProps["const"]
		if !ok {
			return nil, false
		}
		out = append(out, v)
	}
	return out, true
}

// Validate checks the settings a write leaves. jsonData is checked against
// the schema's spec; keys it does not declare are kept and not checked. A nil
// or "" value of an optional property is not set. Keys in secure must be
// declared, and a required secure value must be set once the write is applied.
func (v *Validator) Validate(jsonData map[string]any, secure SecretState) []Error {
	if v == nil {
		return nil
	}
	var errs []Error

	// A secret is never nested, so only the top level of jsonData can leak one.
	for key := range v.secrets {
		if !isUnset(jsonData[key]) {
			errs = append(errs, Error{Path: jsonDataRoot + "." + key, Message: "must be set as a secure value"})
		}
	}
	if v.jsonData != nil {
		data := map[string]any{}
		for k, val := range jsonData {
			if _, secret := v.secrets[k]; !secret {
				data[k] = val
			}
		}
		skipped := map[string]bool{}
		cleaned := unsetEmpty(v.jsonData, data, jsonDataRoot, &errs, skipped)
		errs = append(errs, check(v.jsonData, cleaned, jsonDataRoot, skipped)...)
	}

	for key, value := range secure.Sent {
		path := secureRoot + "." + key
		if _, ok := v.secrets[key]; !ok {
			// Removing a secret the plugin no longer declares cleans up; only
			// giving it a value is refused.
			if value != "" || secure.Set[key] {
				errs = append(errs, Error{Path: path, Message: "is not a secure value this plugin declares"})
			}
			continue
		}
		// Formats are left out: a secret is not shown or parsed.
		if rules := v.secretRules[key]; rules != nil && value != "" {
			if rules.Pattern != "" && len(value) > maxPatternInput {
				errs = append(errs, Error{Path: path, Message: "is too long"})
				continue
			}
			errs = append(errs, check(rules, value, path, nil)...)
		}
	}
	for _, sv := range v.settings.SecureValues {
		if sv.Required && !secure.Set[sv.Key] {
			errs = append(errs, Error{Path: secureRoot + "." + sv.Key, Message: "is required"})
		}
	}

	slices.SortFunc(errs, func(a, b Error) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Message, b.Message)
	})
	return slices.Compact(errs)
}

func isUnset(v any) bool {
	if v == nil {
		return true
	}
	s, ok := v.(string)
	return ok && s == ""
}

// unsetEmpty returns a copy of value without the object members that are not
// set: nil, and "" where the property is a string or untyped, as a form
// clears a field that way. A string too long to match a pattern it must
// match is reported and its path added to skipped, so the pattern never runs
// over it: an object member is left out, a list item replaced by "". The
// input is not changed.
func unsetEmpty(s *spec.Schema, value any, path string, errs *[]Error, skipped map[string]bool) any {
	tooLong := func(subs []*spec.Schema, v any, at string) bool {
		str, ok := v.(string)
		if !ok || len(str) <= maxPatternInput || !slices.ContainsFunc(subs, func(sub *spec.Schema) bool { return sub.Pattern != "" }) {
			return false
		}
		*errs = append(*errs, Error{Path: at, Message: "is too long"})
		skipped[at] = true
		return true
	}

	switch val := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, member := range val {
			subs := memberSchemas(s, k)
			memberPath := path + "." + k
			if member == nil {
				continue
			}
			if str, ok := member.(string); ok && str == "" && (len(subs) == 0 || len(subs[0].Type) == 0 || subs[0].Type.Contains("string")) {
				continue
			}
			if tooLong(subs, member, memberPath) {
				continue
			}
			if len(subs) == 0 {
				out[k] = member
				continue
			}
			out[k] = unsetEmpty(subs[0], member, memberPath, errs, skipped)
		}
		return out
	case []any:
		if s.Items == nil || s.Items.Schema == nil {
			return val
		}
		out := make([]any, len(val))
		for i, item := range val {
			itemPath := fmt.Sprintf("%s[%d]", path, i)
			if tooLong([]*spec.Schema{s.Items.Schema}, item, itemPath) {
				out[i] = ""
				continue
			}
			out[i] = unsetEmpty(s.Items.Schema, item, itemPath, errs, skipped)
		}
		return out
	}
	return value
}

// memberSchemas returns the schemas an object member is validated against,
// as kube-openapi applies them: its property and every matching pattern
// property, or else additionalProperties.
func memberSchemas(s *spec.Schema, key string) []*spec.Schema {
	var out []*spec.Schema
	if p, ok := s.Properties[key]; ok {
		out = append(out, &p)
	}
	for pattern, p := range s.PatternProperties {
		if matched, _ := regexp.MatchString(pattern, key); matched {
			out = append(out, &p)
		}
	}
	if len(out) == 0 && s.AdditionalProperties != nil && s.AdditionalProperties.Schema != nil {
		out = append(out, s.AdditionalProperties.Schema)
	}
	return out
}

// check runs kube-openapi's validator and turns its results into errors
// whose messages never hold the value. Errors for the paths in skipped, left
// out of the data on purpose, are dropped.
func check(s *spec.Schema, data any, root string, skipped map[string]bool) []Error {
	result := validate.NewSchemaValidator(s, nil, root, formats).Validate(data)
	if result == nil {
		return nil
	}
	var out []Error
	untyped := false
	var add func(err error)
	add = func(err error) {
		var composite *openapierrors.CompositeError
		if errors.As(err, &composite) {
			for _, e := range composite.Errors {
				add(e)
			}
			return
		}
		var verr *openapierrors.Validation
		if !errors.As(err, &verr) {
			// kube-openapi adds plain errors next to typed ones for the same
			// problem; they carry no path to report.
			untyped = true
			return
		}
		path, message := describe(verr, root)
		if !skipped[path] {
			out = append(out, Error{Path: path, Message: message})
		}
	}
	for _, err := range result.Errors {
		add(err)
	}
	if untyped && len(out) == 0 {
		out = append(out, Error{Path: root, Message: "does not match the schema"})
	}
	return out
}

// describe returns the path and a message for one kube-openapi error. Its own
// message can hold the value, so only the code, the schema's bounds and the
// type or format name are read from it.
func describe(e *openapierrors.Validation, root string) (string, string) {
	path := e.Name
	if path == "" {
		path = root
	}
	// What follows the path and location in kube-openapi's message.
	rest := strings.TrimPrefix(e.Error(), e.Name)
	if e.In != "" {
		rest = strings.TrimPrefix(rest, " in "+e.In)
	}
	rest = strings.TrimSpace(rest)

	switch e.Code() {
	case openapierrors.RequiredFailCode:
		return path, "is required"
	case openapierrors.InvalidTypeCode:
		name, _, _ := strings.Cut(strings.TrimPrefix(rest, "must be of type "), ":")
		name = strings.TrimSpace(name)
		if msg, ok := formatMessages[name]; ok {
			return path, msg
		}
		return path, "must be " + typeDescription(name)
	case openapierrors.TooLongFailCode:
		return path, fmt.Sprintf("must be at most %v characters", e.Valid)
	case openapierrors.TooShortFailCode:
		return path, fmt.Sprintf("must be at least %v characters", e.Valid)
	case openapierrors.PatternFailCode:
		return path, "must match the required pattern"
	case openapierrors.EnumFailCode:
		return path, "must be one of the allowed values"
	case openapierrors.MaxFailCode, openapierrors.MinFailCode, openapierrors.MultipleOfFailCode:
		// The bound is the schema's, never the value.
		for _, b := range boundPhrases {
			if bound, ok := strings.CutPrefix(rest, b.from); ok {
				return path, b.to + bound
			}
		}
		return path, "is out of range"
	case openapierrors.MaxItemsFailCode:
		return path, fmt.Sprintf("must have at most %v items", e.Valid)
	case openapierrors.MinItemsFailCode:
		return path, fmt.Sprintf("must have at least %v items", e.Valid)
	case openapierrors.UniqueFailCode:
		return path, "must not contain duplicates"
	case openapierrors.TooManyPropertiesCode:
		return path, fmt.Sprintf("must have at most %v properties", e.Valid)
	case openapierrors.TooFewPropertiesCode:
		return path, fmt.Sprintf("must have at least %v properties", e.Valid)
	case openapierrors.UnallowedPropertyCode, openapierrors.FailedAllPatternPropsCode:
		if key, ok := e.Value.(string); ok {
			return path + "." + key, "is not allowed"
		}
		return path, "has a property that is not allowed"
	case openapierrors.NoAdditionalItemsCode:
		return path, "has more items than allowed"
	}
	return path, "does not match the schema"
}

// boundPhrases are tried in order: an inclusive bound's phrase starts with the exclusive one's.
var boundPhrases = []struct{ from, to string }{
	{"should be less than or equal to ", "must be at most "},
	{"should be greater than or equal to ", "must be at least "},
	{"should be less than ", "must be less than "},
	{"should be greater than ", "must be greater than "},
	{"should be a multiple of ", "must be a multiple of "},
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
	case "string":
		return "a string"
	}
	return "of type " + typ
}
