package appplugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/watch"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// manifestWithSelectableFields is the test app's manifest with Thing's spec.foo
// and spec.count declared as selectable fields. spec.foo is declared with a
// leading dot, as the app-sdk's codegen writes it.
func manifestWithSelectableFields(t *testing.T) []byte {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(thisFile), "testdata", "app-sdk-manifest.json")) //nolint:gosec // a testdata file
	require.NoError(t, err)

	var manifest map[string]any
	require.NoError(t, json.Unmarshal(raw, &manifest))
	versions := manifest["spec"].(map[string]any)["versions"].([]any)
	found := false
	for _, v := range versions {
		for _, k := range v.(map[string]any)["kinds"].([]any) {
			kind := k.(map[string]any)
			if kind["kind"] == "Thing" {
				kind["selectableFields"] = []any{".spec.foo", "spec.count"}
				found = true
			}
		}
	}
	require.True(t, found, "the test manifest declares Thing")
	raw, err = json.Marshal(manifest)
	require.NoError(t, err)
	return raw
}

// TestIntegrationPluginManifestSelectableFields covers field selectors on a
// manifest kind's selectable fields: lists and watches return only the objects
// that match, and a field the kind doesn't declare is refused.
func TestIntegrationPluginManifestSelectableFields(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := setupHelperWithPlugin(t, rest.Mode5, testAppSetup{manifest: manifestWithSelectableFields(t)},
		featuremgmt.FlagGrafanaUseRouterMiddleware)
	client := thingsClient(t, helper)
	ctx := t.Context()

	for name, spec := range map[string]map[string]any{
		"thing-a": {"foo": "bar", "count": 1},
		"thing-b": {"foo": "baz", "count": 2},
		"thing-c": {"foo": "bar", "count": 2},
		"thing-d": {"foo": ""},
	} {
		_, err := client.Create(ctx, newThing(name, spec), metav1.CreateOptions{})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = client.Delete(context.WithoutCancel(ctx), name, metav1.DeleteOptions{})
		})
	}

	names := func(selector string) ([]string, error) {
		list, err := client.List(ctx, metav1.ListOptions{FieldSelector: selector})
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			out = append(out, item.GetName())
		}
		slices.Sort(out)
		return out, nil
	}

	t.Run("lists return the objects that match", func(t *testing.T) {
		for selector, want := range map[string][]string{
			"spec.foo=bar":              {"thing-a", "thing-c"},
			"spec.foo!=bar":             {"thing-b", "thing-d"},
			"spec.foo=":                 {"thing-d"},
			"spec.foo==":                {"thing-d"},
			"spec.foo!=":                {"thing-a", "thing-b", "thing-c"},
			"spec.count=":               {"thing-d"},
			"spec.count==":              {"thing-d"},
			"spec.count!=":              {"thing-a", "thing-b", "thing-c"},
			"spec.foo=,spec.count=":     {"thing-d"},
			"spec.count=2":              {"thing-b", "thing-c"},
			"spec.foo=bar,spec.count=2": {"thing-c"},
			"spec.foo=none":             {},
			".spec.foo=bar":             {"thing-a", "thing-c"},
			"metadata.name=thing-b":     {"thing-b"},
		} {
			// A list may be answered from the search index, which catches up
			// with writes shortly after they're made.
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				got, err := names(selector)
				require.NoError(c, err, selector)
				assert.Equal(c, want, got, selector)
			}, 30*time.Second, 200*time.Millisecond, selector)
		}
	})

	t.Run("a field the kind doesn't declare is refused", func(t *testing.T) {
		_, err := names("spec.other=x")
		require.True(t, apierrors.IsBadRequest(err), "got %v", err)
		require.ErrorContains(t, err, "field label not supported")
	})

	t.Run("watches send only the objects that match", func(t *testing.T) {
		list, err := client.List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		watcher, err := client.Watch(ctx, metav1.ListOptions{
			FieldSelector:   "spec.foo=watched",
			ResourceVersion: list.GetResourceVersion(),
		})
		require.NoError(t, err)
		t.Cleanup(watcher.Stop)

		// The object that doesn't match is written first, so it would arrive
		// first if it were sent.
		for _, obj := range []struct{ name, foo string }{{"thing-skipped", "other"}, {"thing-watched", "watched"}} {
			_, err := client.Create(ctx, newThing(obj.name, map[string]any{"foo": obj.foo}), metav1.CreateOptions{})
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = client.Delete(context.WithoutCancel(ctx), obj.name, metav1.DeleteOptions{})
			})
		}
		expectEvent := func(name string, eventType watch.EventType) {
			t.Helper()
			timeout := time.After(30 * time.Second)
			for {
				select {
				case event, ok := <-watcher.ResultChan():
					require.True(t, ok, "watch closed before the matching object arrived")
					require.NotEqual(t, watch.Error, event.Type, "watch error: %v", event.Object)
					if event.Type == watch.Bookmark {
						continue
					}
					object, ok := event.Object.(*unstructured.Unstructured)
					require.True(t, ok, "unexpected %T in watch event", event.Object)
					require.Equal(t, name, object.GetName(), "only the matching object is sent")
					require.Equal(t, eventType, event.Type)
					foo, _, err := unstructured.NestedString(object.Object, "spec", "foo")
					require.NoError(t, err)
					require.Equal(t, "watched", foo)
					return
				case <-timeout:
					require.FailNow(t, "the matching object never arrived")
				}
			}
		}
		expectEvent("thing-watched", watch.Added)

		obj, err := client.Get(ctx, "thing-skipped", metav1.GetOptions{})
		require.NoError(t, err)
		require.NoError(t, unstructured.SetNestedField(obj.Object, "watched", "spec", "foo"))
		obj, err = client.Update(ctx, obj, metav1.UpdateOptions{})
		require.NoError(t, err)
		expectEvent("thing-skipped", watch.Added)

		require.NoError(t, unstructured.SetNestedField(obj.Object, int64(3), "spec", "count"))
		obj, err = client.Update(ctx, obj, metav1.UpdateOptions{})
		require.NoError(t, err)
		expectEvent("thing-skipped", watch.Modified)

		require.NoError(t, unstructured.SetNestedField(obj.Object, "other", "spec", "foo"))
		_, err = client.Update(ctx, obj, metav1.UpdateOptions{})
		require.NoError(t, err)
		expectEvent("thing-skipped", watch.Deleted)
	})
}
