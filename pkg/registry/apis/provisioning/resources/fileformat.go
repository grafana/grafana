package resources

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"

	"go.yaml.in/yaml/v3"

	"github.com/grafana/grafana-app-sdk/logging"
	dashboard "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/util"
)

var (
	ErrUnableToReadResourceBytes        = errors.New("unable to read bytes as a resource")
	ErrUnableToReadPanelsMissing        = errors.New("panels property is required")
	ErrUnableToReadSchemaVersionMissing = errors.New("schemaVersion property is required")
	ErrUnableToReadTagsMissing          = errors.New("tags property is required")
	ErrClassicResourceIsAlreadyK8sForm  = errors.New("classic resource is already structured with apiVersion and kind")
)

// This reads a "classic" file format and will convert it to an unstructured k8s resource
// The file path may determine how the resource is parsed
//
// The context and logger are both only used for logging purposes. They do not control any logic.
func ReadClassicResource(ctx context.Context, info *repository.FileInfo) (*unstructured.Unstructured, *schema.GroupVersionKind, provisioning.ClassicFileType, error) {
	var value map[string]any

	// Strip BOMs from file data before parsing
	cleanData := util.StripBOMFromBytes(info.Data)
	if len(cleanData) == 0 {
		return nil, nil, "", ErrUnableToReadResourceBytes
	}

	// Try parsing as JSON
	if cleanData[0] == '{' {
		err := json.Unmarshal(cleanData, &value)
		if err != nil {
			return nil, nil, "", err
		}
		// Strip BOMs from all string values in the parsed JSON
		stripped, ok := util.StripBOMFromInterface(value).(map[string]any)
		if !ok {
			return nil, nil, "", fmt.Errorf("unexpected type after BOM stripping")
		}
		value = stripped
	} else {
		return nil, nil, "", fmt.Errorf("unable to read file")
	}

	// regular version headers exist
	// TODO: do we intend on this checking Kind or kind? document reasoning.
	if value["apiVersion"] != nil {
		if value["kind"] != nil {
			return nil, nil, "", ErrClassicResourceIsAlreadyK8sForm
		}

		logging.FromContext(ctx).Debug("TODO... likely a provisioning",
			"apiVersion", value["apiVersion"],
			"kind", value["Kind"])
		apiVersion, ok := value["apiVersion"].(string)
		if !ok {
			return nil, nil, "", fmt.Errorf("invalid apiVersion: not a string")
		}
		gv, err := schema.ParseGroupVersion(apiVersion)
		if err != nil {
			return nil, nil, "", fmt.Errorf("invalid apiVersion")
		}
		kind, ok := value["Kind"].(string)
		if !ok {
			return nil, nil, "", fmt.Errorf("invalid Kind: not a string")
		}
		gvk := gv.WithKind(kind)
		return &unstructured.Unstructured{Object: value}, &gvk, "", nil
	}

	// If this is a dashboard, convert it
	if value["panels"] != nil &&
		value["schemaVersion"] != nil &&
		value["tags"] != nil {
		gvk := &schema.GroupVersionKind{
			Group:   dashboard.GROUP,
			Version: "v0alpha1", // no schema
			Kind:    "Dashboard"}
		return &unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": gvk.GroupVersion().String(),
				"kind":       gvk.Kind,
				"metadata": map[string]any{
					"name": value["uid"],
				},
				"spec": value,
			},
		}, gvk, provisioning.ClassicDashboard, nil
	}

	return nil, nil, "", ErrUnableToReadResourceBytes
}

// ParseFileResource parses repository file data into a Kubernetes resource. It first tries the
// standard K8s YAML/JSON decoder, then falls back to classic Grafana formats (e.g. dashboards
// with panels/schemaVersion/tags but no apiVersion/kind).
//
// On success the returned object and GVK are guaranteed to be non-nil.
// Returns a ResourceValidationError when the file does not contain a recognised resource format.
func ParseFileResource(ctx context.Context, info *repository.FileInfo) (*unstructured.Unstructured, *schema.GroupVersionKind, provisioning.ClassicFileType, error) {
	obj, gvk, err := DecodeYAMLObject(bytes.NewReader(info.Data))
	if err == nil && obj != nil && gvk != nil {
		return obj, gvk, "", nil
	}

	logging.FromContext(ctx).Debug("failed to decode as k8s resource, trying classic format", "error", err)
	obj, gvk, classic, classicErr := ReadClassicResource(ctx, info)
	if classicErr == nil && obj != nil && gvk != nil {
		return obj, gvk, classic, nil
	}

	// Neither decoder recognised the file — return a validation error so callers
	// can treat this as a "not a resource" rather than a transient failure.
	if classicErr != nil {
		return nil, nil, "", NewResourceValidationError(fmt.Errorf("file does not contain a valid resource: %w", classicErr))
	}
	return nil, nil, "", NewResourceValidationError(fmt.Errorf("file does not contain a valid resource: %w", err))
}

// DecodeYAMLObject reads the input as YAML and outputs its Kubernetes resource, if it is one.
// Note that all JSON is also valid YAML, so this can also be used for JSON data.
func DecodeYAMLObject(input io.Reader) (*unstructured.Unstructured, *schema.GroupVersionKind, error) {
	data, err := io.ReadAll(input)
	if err != nil {
		return nil, nil, err
	}

	// Strip BOMs before decoding YAML
	data = util.StripBOMFromBytes(data)

	// Convert YAML using YAML 1.2 (yaml/v3) so bare keys/values like y, Y, n, N, yes, no, on, off
	// remain strings rather than being coerced to booleans as in YAML 1.1.
	jsonData, err := yamlToJSON(data)
	if err != nil {
		return nil, nil, err
	}

	obj, gvk, err := unstructured.UnstructuredJSONScheme.Decode(jsonData, nil, nil)
	if err != nil {
		return nil, gvk, err
	}

	// The decoder should put it directly into an unstructured object
	val, ok := obj.(*unstructured.Unstructured)
	if ok {
		// Strip BOMs from all string values in the parsed object
		strippedObj, ok := util.StripBOMFromInterface(val.Object).(map[string]any)
		if !ok {
			return nil, gvk, fmt.Errorf("unexpected type after BOM stripping")
		}
		val.Object = strippedObj
		return val, gvk, err
	}

	unstructuredMap, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return nil, gvk, err
	}
	// Strip BOMs from all string values in the converted object
	strippedMap, ok := util.StripBOMFromInterface(unstructuredMap).(map[string]any)
	if !ok {
		return nil, gvk, fmt.Errorf("unexpected type after BOM stripping")
	}
	unstructuredMap = strippedMap
	return &unstructured.Unstructured{Object: unstructuredMap}, gvk, err
}

func yamlToJSON(data []byte) ([]byte, error) {
	if k8syaml.IsJSONBuffer(data) {
		return data, nil
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	normalizeYAMLMappingKeys(&doc)
	var raw any
	if err := doc.Decode(&raw); err != nil {
		return nil, err
	}

	return json.Marshal(normalizeYAMLKeys(raw))
}

// Preserve the previous decoder's last-key-wins behavior before yaml/v3
// checks uniqueness. Visit anchored values even if their key is overwritten.
func normalizeYAMLMappingKeys(node *yaml.Node) {
	for _, child := range node.Content {
		normalizeYAMLMappingKeys(child)
	}
	if node.Kind != yaml.MappingNode {
		return
	}

	last := make(map[string]int)
	var merges []*yaml.Node
	for i := len(node.Content) - 2; i >= 0; i -= 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Kind != yaml.ScalarNode {
			continue
		}
		if _, ok := last[key.Value]; !ok {
			last[key.Value] = i
		}
		// Earlier entries in a YAML merge sequence take precedence, so
		// collect repeated merge directives from last to first.
		if key.ShortTag() == "!!merge" {
			if value.Kind == yaml.SequenceNode {
				merges = append(merges, value.Content...)
			} else {
				merges = append(merges, value)
			}
		}
	}
	out := node.Content[:0]
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Kind == yaml.ScalarNode && last[key.Value] != i {
			continue
		}
		if key.ShortTag() == "!!merge" && len(merges) > 1 {
			value = &yaml.Node{Kind: yaml.SequenceNode, Content: merges}
		}
		out = append(out, key, value)
	}
	node.Content = out
}

func normalizeYAMLKeys(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			x[k] = normalizeYAMLKeys(val)
		}
		return x
	case map[any]any:
		res := make(map[string]any, len(x))
		for k, val := range x {
			res[fmt.Sprint(k)] = normalizeYAMLKeys(val)
		}
		return res
	case []any:
		for i, val := range x {
			x[i] = normalizeYAMLKeys(val)
		}
		return x
	default:
		return v
	}
}
