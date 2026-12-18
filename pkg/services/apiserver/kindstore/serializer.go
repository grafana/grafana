package kindstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/managedfields"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apiserver/pkg/warning"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"
	"sigs.k8s.io/structured-merge-diff/v6/typed"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
)

type conversionSerializer struct {
	// Target
	gvk schema.GroupVersionKind

	// The callback
	client        clientv3.ConversionClient
	typeConverter managedfields.TypeConverter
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
	fields := readManagedFields(&result)

	// List selectors and repository checks use stored metadata before decoding.
	// Only field ownership may change with the converted payload.
	if found {
		result.Object["metadata"] = runtime.DeepCopyJSONValue(metadata)
	} else {
		delete(result.Object, "metadata")
	}
	result.SetManagedFields(s.convertedManagedFields(&result, fields))
	return &result, nil
}

// Copied entries must match stored ownership exactly. Only the plugin can
// translate renamed paths into the destination version.
func (s *conversionSerializer) convertedManagedFields(result *unstructured.Unstructured, fields []metav1.ManagedFieldsEntry) []metav1.ManagedFieldsEntry {
	apiVersion := result.GetAPIVersion()
	stored := readManagedFields(result)
	type owner struct {
		manager     string
		operation   metav1.ManagedFieldsOperationType
		subresource string
	}
	key := func(entry metav1.ManagedFieldsEntry) owner {
		return owner{entry.Manager, entry.Operation, entry.Subresource}
	}
	owners := make(map[owner]metav1.ManagedFieldsEntry, len(stored))
	for _, entry := range stored {
		id := key(entry)
		previous, found := owners[id]
		if !found || (entry.Time != nil && (previous.Time == nil || previous.Time.Before(entry.Time))) {
			owners[id] = entry
		}
	}
	type versionedOwner struct {
		owner
		apiVersion string
	}
	identity := func(entry metav1.ManagedFieldsEntry) versionedOwner {
		id := versionedOwner{owner: key(entry)}
		if entry.Operation == metav1.ManagedFieldsOperationUpdate {
			id.apiVersion = entry.APIVersion
		}
		return id
	}
	destinationPaths := sync.OnceValue(func() *fieldpath.Set {
		return s.destinationFieldPaths(result)
	})
	var cleaned []metav1.ManagedFieldsEntry
	seen := make(map[versionedOwner]bool, len(fields))
	duplicates := make(map[versionedOwner]bool)
	for _, entry := range fields {
		id := key(entry)
		previous, found := owners[id]
		if !found {
			continue
		}
		if entry.APIVersion != apiVersion {
			var paths fieldpath.Set
			if err := paths.FromJSON(bytes.NewReader(entry.FieldsV1.GetRawBytes())); err != nil {
				continue
			}
			unchanged := false
			for _, candidate := range stored {
				if key(candidate) != id || candidate.APIVersion != entry.APIVersion {
					continue
				}
				var storedPaths fieldpath.Set
				if err := storedPaths.FromJSON(bytes.NewReader(candidate.FieldsV1.GetRawBytes())); err == nil && paths.Equals(&storedPaths) {
					previous = candidate
					unchanged = true
					break
				}
			}
			if !unchanged {
				continue
			}
			// If the live object cannot be typed, we cannot tell which fields
			// disappeared. Keep only the ownership already verified against storage.
			retained := &paths
			if destination := destinationPaths(); destination != nil {
				retained = paths.Intersection(destination)
			}
			if retained.Empty() {
				continue
			}
			if retained.Size() != paths.Size() {
				raw, err := retained.ToJSON()
				if err != nil {
					continue
				}
				entry.FieldsV1 = metav1.NewFieldsV1(string(raw))
			}
		}
		versionedID := identity(entry)
		if seen[versionedID] {
			duplicates[versionedID] = true
			continue
		}
		seen[versionedID] = true
		entry.Time = previous.Time
		cleaned = append(cleaned, entry)
	}
	// Duplicate entries would silently overwrite each other's ownership on apply.
	cleaned = slices.DeleteFunc(cleaned, func(entry metav1.ManagedFieldsEntry) bool { return duplicates[identity(entry)] })
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

// Ownership paths must use the same list/map topology as the field manager.
func (s *conversionSerializer) destinationFieldPaths(result *unstructured.Unstructured) *fieldpath.Set {
	converter := s.typeConverter
	if converter == nil {
		converter = managedfields.NewDeducedTypeConverter()
	}
	// Match the field manager's handling of duplicates in live objects.
	obj, err := converter.ObjectToTyped(result, typed.AllowDuplicates)
	if err != nil {
		return nil
	}
	paths, err := obj.ToFieldSet()
	if err != nil {
		return nil
	}
	return paths
}

func readManagedFields(obj *unstructured.Unstructured) []metav1.ManagedFieldsEntry {
	value, _, err := unstructured.NestedFieldNoCopy(obj.Object, "metadata", "managedFields")
	if err != nil {
		return nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	var entries []metav1.ManagedFieldsEntry
	for _, item := range items {
		raw, ok := item.(map[string]any)
		if !ok {
			continue
		}
		var entry metav1.ManagedFieldsEntry
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &entry); err != nil {
			continue
		}
		if entry.FieldsV1 == nil {
			continue
		}
		if err := managedfields.ValidateManagedFields([]metav1.ManagedFieldsEntry{entry}); err != nil {
			continue
		}
		entries = append(entries, entry)
	}
	return entries
}
