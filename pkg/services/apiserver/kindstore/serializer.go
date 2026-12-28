package kindstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apiserver/pkg/warning"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
)

type conversionSerializer struct {
	// Target
	gvk schema.GroupVersionKind

	// The callback
	client clientv3.ConversionClient
}

func (c *conversionSerializer) Encode(ctx context.Context, obj runtime.Object) (json.RawMessage, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(obj); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *conversionSerializer) Decode(ctx context.Context, data []byte, into runtime.Object) (runtime.Object, error) {
	var target *unstructured.Unstructured
	if into != nil {
		var ok bool
		target, ok = into.(*unstructured.Unstructured)
		if !ok {
			return nil, fmt.Errorf("expected *unstructured.Unstructured, found %T", into)
		}
	}
	objects, err := s.DecodeBatch(ctx, [][]byte{data})
	if err != nil {
		return nil, err
	}
	obj := objects[0].(*unstructured.Unstructured)
	if target != nil {
		*target = *obj
		return target, nil
	}
	return obj, nil
}

// DecodeBatch converts only items that differ from the target GVK, then
// restores their positions so storage can apply resource versions and predicates.
func (s *conversionSerializer) DecodeBatch(ctx context.Context, data [][]byte) ([]runtime.Object, error) {
	results := make([]runtime.Object, len(data))
	var indices []int
	var objects [][]byte
	var namespace string
	for i, raw := range data {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		original := &unstructured.Unstructured{}
		if err := original.UnmarshalJSON(raw); err != nil {
			return nil, err
		}
		results[i] = original
		source := original.GroupVersionKind()
		if source == s.gvk {
			continue
		}
		if len(objects) == 0 {
			namespace = original.GetNamespace()
		} else if namespace != original.GetNamespace() {
			namespace = ""
		}
		objects = append(objects, raw)
		indices = append(indices, i)
	}
	if len(objects) == 0 {
		return results, nil
	}
	target := &pluginproto.GroupVersionKind{}
	target.SetGroup(s.gvk.Group)
	target.SetVersion(s.gvk.Version)
	target.SetKind(s.gvk.Kind)
	req := &pluginproto.ConvertObjectsRequest{}
	req.SetTarget(target)
	if namespace != "" {
		req.SetNamespace(namespace)
	}
	req.SetUid(string(uuid.NewUUID()))
	req.SetObjects(objects)
	rsp, err := s.client.ConvertObjects(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("conversion to %s failed: %w", s.gvk, err)
	}
	if status := rsp.GetError(); status != nil {
		return nil, fmt.Errorf("conversion to %s failed: %s", s.gvk, status.GetMessage())
	}
	converted := rsp.GetConverted()
	if len(converted) != len(objects) {
		return nil, fmt.Errorf("conversion to %s returned %d objects, expected %d", s.gvk, len(converted), len(objects))
	}
	for offset, idx := range indices {
		obj, err := s.finishConversion(results[idx].(*unstructured.Unstructured), converted[offset].GetRaw())
		if err != nil {
			return nil, err
		}
		results[idx] = obj
	}
	for _, obj := range converted {
		for _, w := range obj.GetWarnings() {
			warning.AddWarning(ctx, "", w)
		}
	}
	return results, nil
}

func (s *conversionSerializer) finishConversion(original *unstructured.Unstructured, data []byte) (*unstructured.Unstructured, error) {
	var result unstructured.Unstructured
	if err := result.UnmarshalJSON(data); err != nil {
		return nil, fmt.Errorf("conversion to %s returned an invalid object: %w", s.gvk, err)
	}
	if got := result.GroupVersionKind(); got != s.gvk {
		return nil, fmt.Errorf("conversion to %s returned unexpected GVK %s", s.gvk, got)
	}

	metadata, found := original.Object["metadata"]
	if metadata != nil {
		if _, ok := metadata.(map[string]any); !ok {
			return nil, fmt.Errorf("invalid stored metadata: expected an object, found %T", metadata)
		}
	}

	// List selectors and repository checks use stored metadata before decoding.
	if found {
		result.Object["metadata"] = runtime.DeepCopyJSONValue(metadata)
	} else {
		delete(result.Object, "metadata")
	}
	// Field paths can change across versions and the plugin may copy stale ownership.
	result.SetManagedFields(nil)
	return &result, nil
}
