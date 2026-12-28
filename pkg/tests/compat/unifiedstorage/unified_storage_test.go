// Package unifiedstorage checks that dashboard and folder search, label-selected lists,
// and keys-only snapshots agree across Grafana versions.
package unifiedstorage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	dashboardv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/compat"
)

func TestMain(m *testing.M) {
	compat.Main(m)
}

func TestCompatSetup(t *testing.T) {
	s := startPhase(t, "setup", phaseData{})
	versions := make(map[string]string)
	for _, kind := range fixtureKinds {
		for _, fixture := range kind.before {
			obj := &unstructured.Unstructured{}
			obj.SetAPIVersion(kind.gvr.GroupVersion().String())
			obj.SetKind(kind.name)
			obj.SetName(fixture.name)
			fixture.apply(t, obj)
			obj.SetLabels(map[string]string{fixtureLabel: fixture.labelValue})
			created, err := s.resources(kind.gvr).Create(t.Context(), obj, metav1.CreateOptions{})
			require.NoError(t, err, fixture.name)
			recordVersion(t, versions, created)
		}
	}
	cursors := s.check(t, false, phaseData{Versions: versions})
	s.save(t, phaseData{Versions: versions, Cursors: cursors})
}

func TestCompatUpdate(t *testing.T) {
	previous := loadPhaseData(t)
	s := startPhase(t, "update", previous)
	versions := previous.Versions
	before := s.check(t, false, previous)

	snapshot := keysSnapshot{Versions: maps.Clone(versions), Cursors: make(map[string]listCursor, len(fixtureKinds))}
	for _, kind := range fixtureKinds {
		cursor := before[kind.gvr.Resource].ListKeys
		require.NotEqual(t, kind.changed.name, cursor.FirstName, "the moved key must be on a later page")
		require.NotEqual(t, kind.deleted, cursor.FirstName, "the deleted key must be on a later page")
		snapshot.Cursors[kind.gvr.Resource] = cursor

		client := s.resources(kind.gvr)
		obj, err := client.Get(t.Context(), kind.changed.name, metav1.GetOptions{})
		require.NoError(t, err)
		kind.changed.apply(t, obj)
		updated, err := client.Update(t.Context(), obj, metav1.UpdateOptions{})
		require.NoError(t, err)
		require.NotEqual(t, versions[updated.GetName()], updated.GetResourceVersion(), updated.GetName())
		recordVersion(t, versions, updated)

		require.NoError(t, client.Delete(t.Context(), kind.deleted, metav1.DeleteOptions{}))
		delete(versions, kind.deleted)

		s.checkKeys(t, kind, kind.before, snapshot.Versions, cursor, false)
	}
	cursors := s.check(t, true, phaseData{Versions: versions})
	s.save(t, phaseData{Versions: versions, Cursors: cursors, KeysBeforeUpdate: &snapshot})
}

func TestCompatVerify(t *testing.T) {
	previous := loadPhaseData(t)
	if os.Getenv(compat.EnvSameBuild) == "1" {
		require.NotNil(t, previous.KeysBeforeUpdate, "Update must save a list-keys snapshot before writing")
	}
	s := startPhase(t, "verify", previous)
	s.check(t, true, previous)
	s.requireDiskIndexes(t)

	// Reverse creation order so dashboards and child folders go first.
	for _, kind := range slices.Backward(fixtureKinds) {
		for _, f := range slices.Backward(kind.expected(true)) {
			require.NoError(t, s.resources(kind.gvr).Delete(t.Context(), f.name, metav1.DeleteOptions{}), f.name)
		}
		s.checkKeys(t, kind, nil, nil, listCursor{}, false)
	}
}

const (
	fixtureLabel = "compat.grafana.app/search"
	labelMatch   = "match"
	dashboardTag = "compat-search-tag"

	parentFolder  = "compat-search-ancestor"
	childFolder   = "compat-search-child"
	controlFolder = "compat-search-folder-control"
	deletedFolder = "compat-search-folder-delete"

	movedDashboard   = "compat-search-dashboard-move"
	deletedDashboard = "compat-search-dashboard-delete"
)

// Fixture names and values are shared with older binaries through the database.
// Both surviving matches are needed so every phase exercises a search cursor.
var fixtureKinds = []fixtureKind{
	{
		name: "Folder", gvr: schema.GroupVersionResource{Group: "folder.grafana.app", Version: "v1", Resource: "folders"},
		before: []fixture{
			{name: parentFolder, title: "Compat search parent", labelValue: labelMatch},
			{name: controlFolder, title: "Compat search folder control", labelValue: "control"},
			{name: childFolder, title: "Compat search child", parent: parentFolder, labelValue: labelMatch},
			{name: deletedFolder, title: "Compat search folder delete", parent: parentFolder, labelValue: labelMatch},
		},
		changed: fixture{name: childFolder, title: "Compat search child moved", parent: controlFolder, labelValue: labelMatch},
		deleted: deletedFolder,
	},
	{
		name: "Dashboard", gvr: schema.GroupVersionResource{Group: "dashboard.grafana.app", Version: "v1", Resource: "dashboards"},
		before: []fixture{
			{name: movedDashboard, title: "Compat search dashboard move", parent: childFolder, tags: []string{dashboardTag, "before"}, labelValue: labelMatch},
			{name: "compat-search-dashboard-keep", title: "Compat search dashboard keep", parent: parentFolder, tags: []string{dashboardTag}, labelValue: labelMatch},
			{name: deletedDashboard, title: "Compat search dashboard delete", parent: childFolder, tags: []string{dashboardTag}, labelValue: labelMatch},
			{name: "compat-search-dashboard-control", title: "Compat search dashboard control", parent: parentFolder, tags: []string{"control"}, labelValue: "control"},
		},
		changed: fixture{name: movedDashboard, title: "Compat search dashboard moved", parent: parentFolder, tags: []string{dashboardTag, "after"}, labelValue: labelMatch},
		deleted: deletedDashboard,
	},
}

type fixtureKind struct {
	name    string
	gvr     schema.GroupVersionResource
	before  []fixture
	changed fixture
	deleted string
}

func (kind fixtureKind) expected(afterUpdate bool) []fixture {
	if !afterUpdate {
		return kind.before
	}
	var result []fixture
	for _, f := range kind.before {
		switch f.name {
		case kind.changed.name:
			result = append(result, kind.changed)
		case kind.deleted:
		default:
			result = append(result, f)
		}
	}
	return result
}

type fixture struct {
	name       string
	title      string
	parent     string
	tags       []string
	labelValue string
}

func (f fixture) apply(t *testing.T, obj *unstructured.Unstructured) {
	t.Helper()
	require.NoError(t, unstructured.SetNestedField(obj.Object, f.title, "spec", "title"))
	if obj.GetKind() == "Dashboard" {
		require.NoError(t, unstructured.SetNestedField(obj.Object, int64(41), "spec", "schemaVersion"))
		require.NoError(t, unstructured.SetNestedStringSlice(obj.Object, f.tags, "spec", "tags"))
	}
	if f.parent != "" {
		annotations := obj.GetAnnotations()
		if annotations == nil {
			annotations = make(map[string]string)
		}
		annotations[utils.AnnoKeyFolder] = f.parent
		obj.SetAnnotations(annotations)
	}
}

func recordVersion(t *testing.T, versions map[string]string, obj *unstructured.Unstructured) {
	t.Helper()
	require.NotEmpty(t, obj.GetResourceVersion(), obj.GetName())
	versions[obj.GetName()] = obj.GetResourceVersion()
}

type phaseData struct {
	IndexDir         string
	Versions         map[string]string
	Newer            bool
	Cursors          map[string]collectionCursors
	KeysBeforeUpdate *keysSnapshot `json:",omitempty"`
}

type keysSnapshot struct {
	Versions map[string]string
	Cursors  map[string]listCursor
}

type collectionCursors struct {
	LabelList listCursor
	ListKeys  listCursor
}

type listCursor struct {
	Token           string
	FirstName       string
	ResourceVersion string
}

const phaseDataFile = "unified-storage-phase.json"

func loadPhaseData(t *testing.T) phaseData {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(compat.Dir(t), phaseDataFile))
	require.NoError(t, err)
	var previous phaseData
	require.NoError(t, json.Unmarshal(data, &previous))
	require.NotEmpty(t, previous.IndexDir)
	// Older test binaries may write phase data without cursors.
	if previous.Cursors != nil || os.Getenv(compat.EnvSameBuild) == "1" {
		for _, kind := range fixtureKinds {
			cursors := previous.Cursors[kind.gvr.Resource]
			require.NotEmpty(t, cursors.LabelList.Token, "saved label-list cursor for %s", kind.gvr.Resource)
			require.NotEmpty(t, cursors.ListKeys.Token, "saved list-keys cursor for %s", kind.gvr.Resource)
		}
	}
	return previous
}

type phase struct {
	indexPath string
	namespace string
	dynamic   dynamic.Interface
	rest      *rest.RESTClient
	keys      *keysapi.Handler
}

func startPhase(t *testing.T, name string, producer phaseData) *phase {
	t.Helper()
	dir, err := filepath.Abs(compat.Dir(t))
	require.NoError(t, err)
	s := &phase{namespace: apis.DefaultNamespace}
	// Give Grafana the producer's indexes on upgrade and a fresh path on rollback.
	// When CI only has the newer build, Update gets the indexes and Verify starts fresh.
	usePreviousIndex := producer.IndexDir != "" && compat.IsNewer() && (!producer.Newer || name == "update")
	if usePreviousIndex {
		name = producer.IndexDir
	}
	s.indexPath = filepath.Join(dir, "search-index", name)
	if usePreviousIndex {
		s.requireDiskIndexes(t)
	}
	t.Setenv("GF_UNIFIED_STORAGE_INDEX_PATH", s.indexPath)
	t.Setenv("GF_UNIFIED_STORAGE_INDEX_FILE_THRESHOLD", "0")
	t.Setenv("GF_UNIFIED_STORAGE_INDEX_REBUILD_INTERVAL", "0")
	h := compat.NewHelper(t)
	s.keys = keysapi.NewHandler(h.GetEnv().ResourceClient, noop.NewTracerProvider().Tracer("test"))
	cfg := h.NewAdminRestConfig()
	cfg.Timeout = 5 * time.Second
	s.dynamic, err = dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	searchConfig := dynamic.ConfigFor(cfg)
	searchConfig.GroupVersion = &dashboardv0.GroupVersion
	searchConfig.APIPath = "/apis"
	s.rest, err = rest.RESTClientFor(searchConfig)
	require.NoError(t, err)
	return s
}

func (s *phase) check(t *testing.T, afterUpdate bool, input phaseData) map[string]collectionCursors {
	t.Helper()
	versions := input.Versions
	cursors := make(map[string]collectionCursors, len(fixtureKinds))
	for _, kind := range fixtureKinds {
		want := kind.expected(afterUpdate)
		previous := input.Cursors[kind.gvr.Resource]
		var next collectionCursors
		t.Run(kind.gvr.Resource+"/search", func(t *testing.T) {
			params := url.Values{
				"type":  {strings.ToLower(kind.name)},
				"query": {"Compat search"},
				"field": {resource.SEARCH_FIELD_RV},
			}
			s.checkSearch(t, params, kind.gvr.Resource, want, versions)
			params.Set("query", "control")
			controls := slices.DeleteFunc(slices.Clone(want), func(f fixture) bool {
				return !strings.Contains(f.title, "control")
			})
			s.checkSearch(t, params, kind.gvr.Resource, controls, versions)
			if kind.name == "Dashboard" {
				params.Set("query", "Compat search")
				params.Set("tag", dashboardTag)
				tagged := slices.DeleteFunc(slices.Clone(want), func(f fixture) bool {
					return !slices.Contains(f.tags, dashboardTag)
				})
				s.checkSearch(t, params, kind.gvr.Resource, tagged, versions)
			}
		})
		t.Run(kind.gvr.Resource+"/label-list", func(t *testing.T) {
			if previous.LabelList.Token != "" {
				s.checkSelectorList(t, kind.gvr, want, versions, previous.LabelList)
			}
			next.LabelList = s.checkSelectorList(t, kind.gvr, want, versions, listCursor{})
		})
		t.Run(kind.gvr.Resource+"/list-keys", func(t *testing.T) {
			if snapshot := input.KeysBeforeUpdate; snapshot != nil {
				cursor := snapshot.Cursors[kind.gvr.Resource]
				require.NotEmpty(t, cursor.Token, "list-keys cursor from before Update wrote its changes")
				s.checkKeys(t, kind, kind.before, snapshot.Versions, cursor, true)
			}
			if previous.ListKeys.Token != "" {
				s.checkKeys(t, kind, want, versions, previous.ListKeys, true)
			}
			next.ListKeys = s.checkKeys(t, kind, want, versions, listCursor{}, false)
		})
		cursors[kind.gvr.Resource] = next
	}
	if t.Failed() {
		t.FailNow()
	}
	return cursors
}

// A typed field keeps nanosecond resource versions exact when decoding the wire response.
type searchFields struct {
	ResourceVersion int64 `json:"rv"`
}

type searchHit struct {
	Resource string       `json:"resource"`
	Name     string       `json:"name"`
	Title    string       `json:"title"`
	Folder   string       `json:"folder"`
	Tags     []string     `json:"tags"`
	Field    searchFields `json:"field"`
}

func (s *phase) checkSearch(t *testing.T, params url.Values, resourceName string, fixtures []fixture, versions map[string]string) {
	t.Helper()
	path := fmt.Sprintf("/apis/%s/namespaces/%s/search", dashboardv0.GroupVersion.String(), s.namespace)
	want := make([]searchHit, 0, len(fixtures))
	for _, f := range fixtures {
		rv, err := strconv.ParseInt(versions[f.name], 10, 64)
		require.NoError(t, err, "invalid resource version for %s", f.name)
		require.Positive(t, rv, f.name)
		tags := slices.Clone(f.tags)
		slices.Sort(tags)
		want = append(want, searchHit{Resource: resourceName, Name: f.name, Title: f.title, Folder: f.parent, Tags: tags, Field: searchFields{ResourceVersion: rv}})
	}
	req := s.rest.Get().AbsPath(path)
	for key, values := range params {
		for _, value := range values {
			req.Param(key, value)
		}
	}
	var result struct {
		Hits []searchHit `json:"hits"`
	}
	require.NoError(t, readJSON(t, req, &result))
	for _, hit := range result.Hits {
		slices.Sort(hit.Tags)
	}
	require.ElementsMatch(t, want, result.Hits, params.Encode())
}

func (s *phase) checkSelectorList(t *testing.T, gvr schema.GroupVersionResource, fixtures []fixture, versions map[string]string, cursor listCursor) listCursor {
	t.Helper()
	remaining := make(map[string]fixture)
	for _, f := range fixtures {
		if f.labelValue == labelMatch {
			remaining[f.name] = f
		}
	}
	client := s.resources(gvr)
	list := func(token string) (*unstructured.UnstructuredList, error) {
		return client.List(t.Context(), metav1.ListOptions{LabelSelector: fixtureLabel + "=" + labelMatch, Limit: 1, Continue: token})
	}
	page, ok := openList(t, cursor.Token, true, list)
	if !ok {
		return listCursor{}
	}
	snapshot := page.GetResourceVersion()
	if cursor.Token != "" {
		require.Contains(t, remaining, cursor.FirstName)
		delete(remaining, cursor.FirstName)
		snapshot = cursor.ResourceVersion
	}
	require.NotEmpty(t, snapshot, "label-list snapshot version")
	for range len(remaining) + 1 {
		require.LessOrEqual(t, len(page.Items), 1)
		require.Equal(t, snapshot, page.GetResourceVersion(), "label-list snapshot changed across pages")
		for _, obj := range page.Items {
			name := obj.GetName()
			expected, ok := remaining[name]
			require.True(t, ok, "unexpected or duplicate list item %s", name)
			delete(remaining, name)
			title, _, err := unstructured.NestedString(obj.Object, "spec", "title")
			require.NoError(t, err, name)
			require.Equal(t, expected.title, title, name)
			require.Equal(t, expected.parent, obj.GetAnnotations()[utils.AnnoKeyFolder], name)
			require.Equal(t, versions[name], obj.GetResourceVersion(), name)
			if gvr.Resource == "dashboards" {
				tags, _, err := unstructured.NestedStringSlice(obj.Object, "spec", "tags")
				require.NoError(t, err, name)
				require.ElementsMatch(t, expected.tags, tags, name)
			}
		}
		next := page.GetContinue()
		if next == "" {
			require.NotEmpty(t, cursor.Token, "expected at least one continue token")
			require.Empty(t, remaining, "missing list items")
			return cursor
		}
		token, err := resource.GetContinueToken(next)
		require.NoError(t, err)
		require.NotEmpty(t, token.SearchAfter, "expected a search-backed cursor")
		if cursor.Token == "" {
			require.Len(t, page.Items, 1)
			cursor = listCursor{Token: next, FirstName: page.Items[0].GetName(), ResourceVersion: snapshot}
		}
		page, err = list(next)
		require.NoError(t, err)
	}
	t.Fatal("label-selected list did not finish paging")
	return listCursor{}
}

// Keep the wire fields independent of the server so a renamed field fails here.
type listKeyItem struct {
	Namespace       string `json:"namespace"`
	Name            string `json:"name"`
	ResourceVersion string `json:"resourceVersion"`
	Folder          string `json:"folder"`
}

type listKeyPage struct {
	APIVersion      string        `json:"apiVersion"`
	Kind            string        `json:"kind"`
	ResourceVersion string        `json:"resourceVersion"`
	Continue        string        `json:"continue"`
	Items           []listKeyItem `json:"items"`
}

func (s *phase) checkKeys(t *testing.T, kind fixtureKind, fixtures []fixture, versions map[string]string, cursor listCursor, allowCursorRestart bool) listCursor {
	t.Helper()
	// The cluster-wide route requires an in-process service identity.
	gvr := kind.gvr
	route := s.keys.ListKeysRoute(gvr.Group, gvr.Version, gvr.Resource, kind.name)
	path := "/apis/" + gvr.GroupVersion().String() + "/" + route.Path
	remaining := make(map[string]listKeyItem, len(fixtures))
	for _, f := range fixtures {
		require.NotEmpty(t, versions[f.name], "no recorded write for %s", f.name)
		remaining[f.name] = listKeyItem{Namespace: s.namespace, Name: f.name, ResourceVersion: versions[f.name], Folder: f.parent}
	}
	list := func(token string) (listKeyPage, error) {
		opts := struct {
			Limit    int    `json:"limit"`
			Continue string `json:"continue,omitempty"`
		}{Limit: 1, Continue: token}
		body, err := json.Marshal(opts)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		rec := httptest.NewRecorder()
		route.Handler(rec, req.WithContext(identity.WithServiceIdentityContext(t.Context(), 1)))
		var result listKeyPage
		if rec.Code != http.StatusOK {
			var failure metav1.Status
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failure), rec.Body.String())
			return result, &apierrors.StatusError{ErrStatus: failure}
		}
		err = json.Unmarshal(rec.Body.Bytes(), &result)
		return result, err
	}
	result, ok := openList(t, cursor.Token, allowCursorRestart, list)
	if !ok {
		return listCursor{}
	}
	snapshot := result.ResourceVersion
	if cursor.Token != "" {
		require.Contains(t, remaining, cursor.FirstName)
		delete(remaining, cursor.FirstName)
		snapshot = cursor.ResourceVersion
	}
	snapshotRV, err := strconv.ParseInt(snapshot, 10, 64)
	require.NoError(t, err, "list-keys snapshot version")
	for range len(remaining) + 1 {
		require.LessOrEqual(t, len(result.Items), 1)
		require.Equal(t, "storage.grafana.app/v0alpha1", result.APIVersion)
		require.Equal(t, "ListKeyResponse", result.Kind)
		require.NotNil(t, result.Items)
		require.Equal(t, snapshot, result.ResourceVersion, "list-keys snapshot changed across pages")
		for _, item := range result.Items {
			expected, ok := remaining[item.Name]
			require.True(t, ok, "unexpected or duplicate key %s", item.Name)
			require.Equal(t, expected, item)
			delete(remaining, item.Name)
			rv, err := strconv.ParseInt(item.ResourceVersion, 10, 64)
			require.NoError(t, err, "list-keys version for %s", item.Name)
			require.GreaterOrEqual(t, snapshotRV, rv, "list-keys snapshot predates %s", item.Name)
		}
		if result.Continue == "" {
			require.Empty(t, remaining, "missing list keys")
			if len(fixtures) > 1 {
				require.NotEmpty(t, cursor.Token, "expected a list-keys continue token")
			}
			return cursor
		}
		if cursor.Token == "" {
			require.Len(t, result.Items, 1)
			cursor = listCursor{Token: result.Continue, FirstName: result.Items[0].Name, ResourceVersion: snapshot}
		}
		result, err = list(result.Continue)
		require.NoError(t, err)
	}
	t.Fatal("list-keys did not finish paging")
	return listCursor{}
}

// Allow an explicit rejection of a different build's cursor. The caller
// checks a fresh list even when the resumed list succeeds.
func openList[T any](t *testing.T, token string, allowCursorRestart bool, list func(string) (T, error)) (T, bool) {
	t.Helper()
	page, err := list(token)
	if allowCursorRestart && token != "" && os.Getenv(compat.EnvSameBuild) != "1" && cursorRejected(err) {
		t.Logf("restarting list after the receiving build rejected its cursor: %v", err)
		return page, false
	}
	require.NoError(t, err)
	return page, true
}

func cursorRejected(err error) bool {
	if apierrors.IsResourceExpired(err) {
		return true
	}
	if !apierrors.IsBadRequest(err) && !apierrors.IsGone(err) {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "continue token") ||
		strings.Contains(message, "search cursor does not match the current sort order")
}

func readJSON(t *testing.T, req *rest.Request, result any) error {
	t.Helper()
	var status int
	response := req.Do(t.Context()).StatusCode(&status)
	body, err := response.Raw()
	if err != nil {
		return response.Error()
	}
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, json.Unmarshal(body, result), "%s", body)
	return nil
}

func (s *phase) resources(gvr schema.GroupVersionResource) dynamic.ResourceInterface {
	return s.dynamic.Resource(gvr).Namespace(s.namespace)
}

func (s *phase) save(t *testing.T, data phaseData) {
	t.Helper()
	s.requireDiskIndexes(t)
	data.IndexDir = filepath.Base(s.indexPath)
	data.Newer = compat.IsNewer()
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(compat.Dir(t), phaseDataFile), raw, 0o600))
}

func (s *phase) requireDiskIndexes(t *testing.T) {
	t.Helper()
	for _, kind := range fixtureKinds {
		prefix := filepath.Join(s.indexPath, s.namespace, kind.gvr.GroupResource().String())
		entries, err := os.ReadDir(prefix)
		require.NoError(t, err, "%s must have a file index", prefix)
		require.True(t, slices.ContainsFunc(entries, os.DirEntry.IsDir), "%s must have a file index", prefix)
	}
}
