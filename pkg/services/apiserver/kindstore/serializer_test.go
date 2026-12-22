package kindstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/warning"

	"github.com/grafana/grafana-app-sdk/app"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

type conversionClientFunc func(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error)

func (f conversionClientFunc) ConvertObjects(ctx context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	return f(ctx, req)
}

func TestConversionSerializer(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v2", Kind: "TestKind"}
	raw := []byte(`{"apiVersion":"example-app/v1","kind":"TestKind","metadata":{"name":"test","resourceVersion":"123"},"spec":{"old":"value"}}`)
	converted := []byte(`{"apiVersion":"example-app/v2","kind":"TestKind","metadata":{"name":"test","resourceVersion":"123"},"spec":{"new":"value"}}`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	recorder := &warningRecorder{}
	ctx = warning.WithWarningRecorder(ctx, recorder)
	calls := 0
	client := conversionClientFunc(func(gotCtx context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
		calls++
		require.Same(t, ctx, gotCtx)
		require.Equal(t, gvk.Group, req.GetTarget().GetGroup())
		require.Equal(t, gvk.Version, req.GetTarget().GetVersion())
		require.Equal(t, gvk.Kind, req.GetTarget().GetKind())
		require.NotEmpty(t, req.GetUid())
		require.Len(t, req.GetObjects(), 1)
		require.Equal(t, raw, req.GetObjects()[0])
		return pluginproto.ConvertObjectsResponse_builder{Converted: []*pluginproto.ConvertObjectsResponse_Object{
			pluginproto.ConvertObjectsResponse_Object_builder{Raw: converted, Warnings: []string{"deprecated field"}}.Build(),
		}}.Build(), nil
	})
	opts, scoped := newStoreOpts(t, gvk)
	_, err := New(gvk, app.ManifestVersionKind{Kind: gvk.Kind, Plural: "testkinds", Resource: "testkinds", Conversion: true}, nil, client, opts, nil)
	require.NoError(t, err)
	require.NotNil(t, scoped.Serializer)
	serializer := scoped.Serializer
	for _, into := range []runtime.Object{nil, &unstructured.Unstructured{}} {
		obj, err := serializer.Decode(ctx, raw, into)
		require.NoError(t, err)
		if into != nil {
			require.Same(t, into, obj)
		}
		require.Equal(t, gvk, obj.GetObjectKind().GroupVersionKind())
		u := obj.(*unstructured.Unstructured)
		require.Equal(t, "test", u.GetName())
		require.Equal(t, "123", u.GetResourceVersion())
		require.Equal(t, map[string]any{"new": "value"}, u.Object["spec"])
		encoded, err := serializer.Encode(ctx, obj)
		require.NoError(t, err)
		require.JSONEq(t, string(converted), string(encoded))
	}
	require.Equal(t, 2, calls)
	require.Equal(t, []string{"deprecated field", "deprecated field"}, recorder.warnings)
	for _, into := range []runtime.Object{nil, &unstructured.Unstructured{Object: map[string]any{"stale": true}}} {
		obj, err := serializer.Decode(ctx, converted, into)
		require.NoError(t, err)
		if into != nil {
			require.Same(t, into, obj)
		}
		encoded, err := serializer.Encode(ctx, obj)
		require.NoError(t, err)
		require.JSONEq(t, string(converted), string(encoded))
	}
	require.Equal(t, 2, calls, "same-version objects do not need conversion")
	_, err = serializer.Decode(ctx, []byte(`{`), nil)
	require.Error(t, err)
	require.Equal(t, 2, calls)

	opts, scoped = newStoreOpts(t, gvk)
	_, err = New(gvk, app.ManifestVersionKind{Kind: gvk.Kind, Plural: "testkinds", Resource: "testkinds"}, nil, nil, opts, nil)
	require.NoError(t, err)
	require.Nil(t, scoped.Serializer)
}

func TestConversionSerializerNamespace(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v2", Kind: "TestKind"}
	for _, tc := range []struct {
		name       string
		namespaces []string
		want       string
	}{
		{name: "single object", namespaces: []string{"default"}, want: "default"},
		{name: "same namespace", namespaces: []string{"default", "default"}, want: "default"},
		{name: "mixed namespaces", namespaces: []string{"default", "other", "default"}},
		{name: "cluster scoped", namespaces: []string{"", ""}},
		{name: "cluster and namespace scoped", namespaces: []string{"", "default"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := make([][]byte, 0, len(tc.namespaces))
			converted := make([]*pluginproto.ConvertObjectsResponse_Object, 0, len(tc.namespaces))
			for _, namespace := range tc.namespaces {
				obj := &unstructured.Unstructured{}
				obj.SetGroupVersionKind(gvk)
				obj.SetNamespace(namespace)
				raw, err := obj.MarshalJSON()
				require.NoError(t, err)
				converted = append(converted, pluginproto.ConvertObjectsResponse_Object_builder{Raw: raw}.Build())
				obj.SetAPIVersion("example-app/v1")
				raw, err = obj.MarshalJSON()
				require.NoError(t, err)
				data = append(data, raw)
			}
			calls := 0
			serializer := &conversionSerializer{gvk: gvk, client: conversionClientFunc(func(_ context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
				calls++
				require.Equal(t, tc.want, req.GetNamespace())
				require.Equal(t, tc.want != "", req.HasNamespace())
				return pluginproto.ConvertObjectsResponse_builder{Converted: converted}.Build(), nil
			})}
			_, err := serializer.DecodeBatch(t.Context(), data)
			require.NoError(t, err)
			require.Equal(t, 1, calls)
		})
	}
}

func TestConversionSerializerErrors(t *testing.T) {
	failure := errors.New("unavailable")
	status := &pluginproto.StatusResult{}
	status.SetMessage("unsupported version")
	for _, tc := range []struct {
		name     string
		response *pluginproto.ConvertObjectsResponse
		err      error
		want     string
	}{
		{name: "transport", err: failure, want: "unavailable"},
		{name: "plugin", response: pluginproto.ConvertObjectsResponse_builder{Error: status}.Build(), want: "unsupported version"},
		{name: "nil response", want: "returned 0 objects"},
		{name: "empty response", response: &pluginproto.ConvertObjectsResponse{}, want: "returned 0 objects"},
		{name: "extra objects", response: pluginproto.ConvertObjectsResponse_builder{Converted: []*pluginproto.ConvertObjectsResponse_Object{{}, {}}}.Build(), want: "returned 2 objects"},
		{name: "invalid JSON", response: pluginproto.ConvertObjectsResponse_builder{Converted: []*pluginproto.ConvertObjectsResponse_Object{pluginproto.ConvertObjectsResponse_Object_builder{Raw: []byte(`{`)}.Build()}}.Build(), want: "unexpected end"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gvk := schema.GroupVersionKind{Group: "example-app", Version: "v2", Kind: "TestKind"}
			opts, scoped := newStoreOpts(t, gvk)
			client := conversionClientFunc(func(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
				return tc.response, tc.err
			})
			_, err := New(gvk, app.ManifestVersionKind{Kind: gvk.Kind, Plural: "testkinds", Resource: "testkinds"}, nil, client, opts, nil)
			require.NoError(t, err)
			_, err = scoped.Serializer.Decode(t.Context(), []byte(`{"apiVersion":"example-app/v1","kind":"TestKind"}`), nil)
			require.ErrorContains(t, err, tc.want)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
			}
		})
	}
}

func TestConversionSerializerValidatesResponse(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v2", Kind: "TestKind"}
	raw := []byte(`{"apiVersion":"example-app/v1","kind":"TestKind","metadata":{"name":"test","namespace":"default","uid":"original"}}`)
	for _, tc := range []struct {
		name  string
		path  []string
		value any
		want  string
	}{
		{name: "wrong group", path: []string{"apiVersion"}, value: "other/v2", want: "unexpected GVK"},
		{name: "wrong version", path: []string{"apiVersion"}, value: "example-app/v1", want: "unexpected GVK"},
		{name: "missing version", path: []string{"apiVersion"}, want: "unexpected GVK"},
		{name: "wrong kind", path: []string{"kind"}, value: "OtherKind", want: "unexpected GVK"},
		{name: "missing kind", path: []string{"kind"}, want: "invalid object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var converted unstructured.Unstructured
			require.NoError(t, json.Unmarshal(raw, &converted))
			converted.SetGroupVersionKind(gvk)
			if tc.value == nil {
				unstructured.RemoveNestedField(converted.Object, tc.path...)
			} else {
				require.NoError(t, unstructured.SetNestedField(converted.Object, tc.value, tc.path...))
			}
			payload, err := json.Marshal(&converted)
			require.NoError(t, err)
			serializer := &conversionSerializer{
				gvk: gvk,
				client: conversionClientFunc(func(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
					return pluginproto.ConvertObjectsResponse_builder{Converted: []*pluginproto.ConvertObjectsResponse_Object{
						pluginproto.ConvertObjectsResponse_Object_builder{Raw: payload}.Build(),
					}}.Build(), nil
				}),
			}
			for _, into := range []runtime.Object{nil, &unstructured.Unstructured{Object: map[string]any{"untouched": true}}} {
				var before runtime.Object
				if into != nil {
					before = into.DeepCopyObject()
				}
				obj, err := serializer.Decode(t.Context(), raw, into)
				require.ErrorContains(t, err, tc.want)
				require.Nil(t, obj)
				require.Equal(t, before, into)
			}
		})
	}
}

func TestConversionSerializerPreservesMetadata(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v2", Kind: "TestKind"}
	raw := []byte(`{"apiVersion":"example-app/v1","kind":"TestKind","metadata":{"name":"test","namespace":"default","uid":"original","resourceVersion":"123","generation":3,"finalizers":["example-app/cleanup"],"creationTimestamp":"2026-10-01T00:00:00Z","deletionTimestamp":"2026-10-02T00:00:00Z","deletionGracePeriodSeconds":30,"ownerReferences":[{"apiVersion":"example-app/v1","kind":"Owner","name":"parent","uid":"parent-uid"}],"labels":{"old":"label"},"annotations":{"old":"annotation","grafana.app/managedBy":"repo","grafana.app/managerId":"repository","grafana.app/folder":"folder"}},"spec":{"old":"value"}}`)
	for _, mode := range []string{"altered", "removed", "empty", "null", "invalid", "null labels and annotations", "invalid labels and annotations"} {
		t.Run(mode, func(t *testing.T) {
			var original unstructured.Unstructured
			require.NoError(t, json.Unmarshal(raw, &original))
			converted := original.DeepCopy()
			converted.SetGroupVersionKind(gvk)
			metadata := converted.Object["metadata"].(map[string]any)
			switch mode {
			case "altered":
				for key := range metadata {
					metadata[key] = "altered"
				}
				converted.SetLabels(map[string]string{"new": "label"})
				converted.SetAnnotations(map[string]string{"new": "annotation"})
			case "removed":
				delete(converted.Object, "metadata")
			case "empty":
				converted.Object["metadata"] = map[string]any{}
			case "null":
				converted.Object["metadata"] = nil
			case "invalid":
				converted.Object["metadata"] = "invalid"
			case "null labels and annotations":
				metadata["labels"] = nil
				metadata["annotations"] = nil
			case "invalid labels and annotations":
				metadata["labels"] = map[string]any{"label": int64(1)}
				metadata["annotations"] = map[string]any{"annotation": int64(1)}
			}
			converted.Object["spec"] = map[string]any{"new": "value"}
			converted.Object["status"] = map[string]any{"state": "converted"}
			payload, err := json.Marshal(converted)
			require.NoError(t, err)
			serializer := &conversionSerializer{
				gvk: gvk,
				client: conversionClientFunc(func(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
					return pluginproto.ConvertObjectsResponse_builder{Converted: []*pluginproto.ConvertObjectsResponse_Object{
						pluginproto.ConvertObjectsResponse_Object_builder{Raw: payload}.Build(),
					}}.Build(), nil
				}),
			}
			expected := original.DeepCopy()
			expected.SetGroupVersionKind(gvk)
			expected.Object["spec"] = map[string]any{"new": "value"}
			expected.Object["status"] = map[string]any{"state": "converted"}
			for _, into := range []runtime.Object{nil, &unstructured.Unstructured{Object: map[string]any{"stale": true}}} {
				obj, err := serializer.Decode(t.Context(), raw, into)
				require.NoError(t, err)
				require.Equal(t, expected, obj)
				if into != nil {
					require.Same(t, into, obj)
				}
			}
		})
	}
}

func conversionTestSerializer(t *testing.T, converted *unstructured.Unstructured) *conversionSerializer {
	t.Helper()
	payload, err := converted.MarshalJSON()
	require.NoError(t, err)
	return &conversionSerializer{
		gvk: converted.GroupVersionKind(),
		client: conversionClientFunc(func(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
			return pluginproto.ConvertObjectsResponse_builder{Converted: []*pluginproto.ConvertObjectsResponse_Object{
				pluginproto.ConvertObjectsResponse_Object_builder{Raw: payload, Warnings: []string{"converted"}}.Build(),
			}}.Build(), nil
		}),
	}
}

func conversionTestObject(t *testing.T) *unstructured.Unstructured {
	t.Helper()
	obj := &unstructured.Unstructured{}
	require.NoError(t, obj.UnmarshalJSON([]byte(`{"apiVersion":"example-app/v1","kind":"TestKind","metadata":{"name":"test","namespace":"default","uid":"original","managedFields":[{"manager":"first","operation":"Apply","apiVersion":"example-app/v1","time":"2026-10-01T00:00:00Z","fieldsType":"FieldsV1","fieldsV1":{"f:spec":{"f:old":{}}}}]},"spec":{"old":"value"}}`)))
	return obj
}

func TestConversionSerializerDropsManagedFields(t *testing.T) {
	original := conversionTestObject(t)
	raw, err := original.MarshalJSON()
	require.NoError(t, err)
	for _, version := range []string{"example-app/v1", "example-app/v2"} {
		t.Run(version, func(t *testing.T) {
			converted := original.DeepCopy()
			converted.SetAPIVersion("example-app/v2")
			fields := converted.GetManagedFields()
			fields[0].APIVersion = version
			converted.SetManagedFields(fields)
			obj, err := conversionTestSerializer(t, converted).Decode(t.Context(), raw, nil)
			require.NoError(t, err)
			result := obj.(*unstructured.Unstructured)
			require.NotContains(t, result.Object["metadata"], "managedFields")
			require.Equal(t, original.GetUID(), result.GetUID())
		})
	}
}

func TestConversionSerializerDoesNotInventMetadata(t *testing.T) {
	for _, metadata := range []string{"", `,"metadata":{}`, `,"metadata":null`} {
		t.Run(metadata, func(t *testing.T) {
			raw := []byte(`{"apiVersion":"example-app/v1","kind":"TestKind"` + metadata + `}`)
			converted := conversionTestObject(t)
			converted.SetAPIVersion("example-app/v2")
			converted.Object["metadata"].(map[string]any)["fieldManager"] = map[string]any{"manager": "unexpected"}
			obj, err := conversionTestSerializer(t, converted).Decode(t.Context(), raw, nil)
			require.NoError(t, err)
			result := obj.(*unstructured.Unstructured)
			require.Empty(t, result.GetName())
			require.Empty(t, result.GetManagedFields())
			value, _, err := unstructured.NestedFieldNoCopy(result.Object, "metadata", "fieldManager")
			require.NoError(t, err)
			require.Nil(t, value)
		})
	}
}

func TestConversionSerializerBatch(t *testing.T) {
	recorder := &warningRecorder{}
	ctx := warning.WithWarningRecorder(t.Context(), recorder)
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v2", Kind: "TestKind"}
	data := make([][]byte, 0, 5)
	for i, version := range []string{"v1", "v2", "v0", "v2", "v1"} {
		obj := conversionTestObject(t)
		obj.SetAPIVersion("example-app/" + version)
		obj.SetName(fmt.Sprintf("item-%d", i))
		raw, err := obj.MarshalJSON()
		require.NoError(t, err)
		data = append(data, raw)
	}
	calls := 0
	s := &conversionSerializer{gvk: gvk, client: conversionClientFunc(func(got context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
		calls++
		require.Same(t, ctx, got)
		require.Len(t, req.GetObjects(), 3)
		require.Equal(t, "v2", req.GetTarget().GetVersion())
		require.Equal(t, "example-app", req.GetTarget().GetGroup())
		require.Equal(t, "TestKind", req.GetTarget().GetKind())
		require.NotEmpty(t, req.GetUid())
		converted := make([]*pluginproto.ConvertObjectsResponse_Object, 0, 3)
		for i, idx := range []int{0, 2, 4} {
			require.Equal(t, data[idx], req.GetObjects()[i])
			obj := &unstructured.Unstructured{}
			require.NoError(t, obj.UnmarshalJSON(req.GetObjects()[i]))
			obj.SetGroupVersionKind(gvk)
			obj.Object["spec"] = map[string]any{"new": "converted"}
			raw, err := obj.MarshalJSON()
			require.NoError(t, err)
			converted = append(converted, pluginproto.ConvertObjectsResponse_Object_builder{Raw: raw, Warnings: []string{obj.GetName()}}.Build())
		}
		return pluginproto.ConvertObjectsResponse_builder{Converted: converted}.Build(), nil
	})}
	objects, err := s.DecodeBatch(ctx, data)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Len(t, objects, len(data))
	for i, obj := range objects {
		result := obj.(*unstructured.Unstructured)
		require.Equal(t, fmt.Sprintf("item-%d", i), result.GetName())
		require.Equal(t, gvk, result.GroupVersionKind())
		if i%2 == 0 {
			require.Empty(t, result.GetManagedFields())
			require.Equal(t, map[string]any{"new": "converted"}, result.Object["spec"])
		} else {
			raw, err := result.MarshalJSON()
			require.NoError(t, err)
			require.JSONEq(t, string(data[i]), string(raw), "matching GVK must preserve the entire object")
		}
	}
	s.client = nil // Matching objects must decode even when conversion is unavailable.
	matching, err := s.DecodeBatch(ctx, [][]byte{data[1], data[3]})
	require.NoError(t, err)
	require.Len(t, matching, 2)
	for i, idx := range []int{1, 3} {
		obj, err := s.Decode(ctx, data[idx], nil)
		require.NoError(t, err)
		require.Equal(t, matching[i], obj)
	}
	_, err = s.DecodeBatch(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, 1, calls, "same-version and empty batches must not call the plugin")
	require.Equal(t, []string{"item-0", "item-2", "item-4"}, recorder.warnings)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = s.DecodeBatch(canceled, data)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, calls)
}

func TestConversionSerializerBatchRejectsPartialResults(t *testing.T) {
	original := conversionTestObject(t)
	raw, err := original.MarshalJSON()
	require.NoError(t, err)
	converted := original.DeepCopy()
	converted.SetAPIVersion("example-app/v2")
	good, err := converted.MarshalJSON()
	require.NoError(t, err)
	for _, mode := range []string{"too few", "too many", "invalid second object", "wrong second GVK"} {
		t.Run(mode, func(t *testing.T) {
			s := &conversionSerializer{gvk: converted.GroupVersionKind(), client: conversionClientFunc(func(context.Context, *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
				objects := []*pluginproto.ConvertObjectsResponse_Object{pluginproto.ConvertObjectsResponse_Object_builder{Raw: good, Warnings: []string{"first"}}.Build()}
				switch mode {
				case "too many":
					objects = append(objects, objects[0], objects[0])
				case "invalid second object":
					objects = append(objects, pluginproto.ConvertObjectsResponse_Object_builder{Raw: []byte(`{`)}.Build())
				case "wrong second GVK":
					objects = append(objects, pluginproto.ConvertObjectsResponse_Object_builder{Raw: raw}.Build())
				}
				return pluginproto.ConvertObjectsResponse_builder{Converted: objects}.Build(), nil
			})}
			recorder := &warningRecorder{}
			objects, err := s.DecodeBatch(warning.WithWarningRecorder(t.Context(), recorder), [][]byte{raw, raw})
			require.Error(t, err)
			require.Nil(t, objects)
			require.Empty(t, recorder.warnings)
		})
	}
}
