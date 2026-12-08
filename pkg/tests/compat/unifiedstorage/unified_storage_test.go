// Package unifiedstorage checks that dashboard and folder search, label-selected lists,
// and keys-only snapshots agree across Grafana versions.
package unifiedstorage

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	dashboardv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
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
			if fixture.labeled {
				obj.SetLabels(map[string]string{fixtureLabel: "match"})
			}
			created, err := s.resources(kind.gvr).Create(t.Context(), obj, metav1.CreateOptions{})
			require.NoError(t, err, fixture.name)
			recordVersion(t, versions, created)
		}
	}
	s.check(t, false, versions)
	s.save(t, versions)
}

func TestCompatUpdate(t *testing.T) {
	previous := loadPhaseData(t)
	s := startPhase(t, "update", previous)
	versions := previous.Versions
	s.check(t, false, versions)
	s.checkIndexHandoff(t)

	for _, kind := range fixtureKinds {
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
	}
	s.check(t, true, versions)
	s.save(t, versions)
}

func TestCompatVerify(t *testing.T) {
	previous := loadPhaseData(t)
	s := startPhase(t, "verify", previous)
	s.check(t, true, previous.Versions)
	s.checkIndexHandoff(t)

	// Reverse creation order so dashboards and child folders go first.
	for _, kind := range slices.Backward(fixtureKinds) {
		for _, f := range slices.Backward(kind.expected(true)) {
			require.NoError(t, s.resources(kind.gvr).Delete(t.Context(), f.name, metav1.DeleteOptions{}), f.name)
		}
		s.checkKeys(t, kind.gvr, nil, nil)
	}
}

const (
	fixtureLabel = "compat.grafana.app/search"
	dashboardTag = "compat-search-tag"

	parentFolder  = "compat-search-parent"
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
			{name: parentFolder, title: "Compat search parent", labeled: true},
			{name: controlFolder, title: "Compat search folder control"},
			{name: childFolder, title: "Compat search child", parent: parentFolder, labeled: true},
			{name: deletedFolder, title: "Compat search folder delete", parent: parentFolder, labeled: true},
		},
		changed: fixture{name: childFolder, title: "Compat search child moved", parent: controlFolder, labeled: true},
		deleted: deletedFolder,
	},
	{
		name: "Dashboard", gvr: schema.GroupVersionResource{Group: "dashboard.grafana.app", Version: "v1", Resource: "dashboards"},
		before: []fixture{
			{name: movedDashboard, title: "Compat search dashboard move", parent: childFolder, tags: []string{dashboardTag, "before"}, labeled: true},
			{name: "compat-search-dashboard-keep", title: "Compat search dashboard keep", parent: parentFolder, tags: []string{dashboardTag}, labeled: true},
			{name: deletedDashboard, title: "Compat search dashboard delete", parent: childFolder, tags: []string{dashboardTag}, labeled: true},
			{name: "compat-search-dashboard-control", title: "Compat search dashboard control", parent: parentFolder, tags: []string{"control"}},
		},
		changed: fixture{name: movedDashboard, title: "Compat search dashboard moved", parent: parentFolder, tags: []string{dashboardTag, "after"}, labeled: true},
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
	name    string
	title   string
	parent  string
	tags    []string
	labeled bool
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
	IndexDir string
	Versions map[string]string
	Newer    bool
}

const phaseDataFile = "unified-storage-phase.json"

func loadPhaseData(t *testing.T) phaseData {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(compat.Dir(t), phaseDataFile))
	require.NoError(t, err)
	var previous phaseData
	require.NoError(t, json.Unmarshal(data, &previous))
	require.NotEmpty(t, previous.IndexDir)
	return previous
}

type phase struct {
	indexPath string
	previous  map[string]indexHandoff
	namespace string
	dynamic   dynamic.Interface
	rest      *rest.RESTClient
}

type indexHandoff struct {
	file  os.FileInfo
	reuse bool
}

func (s *phase) save(t *testing.T, versions map[string]string) {
	t.Helper()
	s.diskIndexes(t)
	data, err := json.Marshal(phaseData{
		IndexDir: filepath.Base(s.indexPath),
		Versions: versions,
		Newer:    compat.IsNewer(),
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(compat.Dir(t), phaseDataFile), data, 0o600))
}

func startPhase(t *testing.T, name string, producer phaseData) *phase {
	t.Helper()
	dir, err := filepath.Abs(compat.Dir(t))
	require.NoError(t, err)
	s := &phase{namespace: apis.DefaultNamespace}
	// Upgrade opens the producer's index and rollback starts with an empty path.
	// When CI only has the newer build, Update reopens and Verify starts fresh.
	upgrade := producer.IndexDir != "" && compat.IsNewer() && (!producer.Newer || name == "update")
	if upgrade {
		name = producer.IndexDir
	}
	s.indexPath = filepath.Join(dir, "search-index", name)
	if upgrade {
		sameBuild := os.Getenv(compat.EnvSameBuild) == "1"
		s.previous = make(map[string]indexHandoff)
		for prefix, before := range s.diskIndexes(t) {
			s.previous[prefix] = indexHandoff{
				file:  before,
				reuse: sameBuild || expectIndexReuse(t, filepath.Join(prefix, before.Name())),
			}
		}
	}
	t.Setenv("GF_GRAFANA_APISERVER_ENABLE_KEYS_API", "true")
	t.Setenv("GF_UNIFIED_STORAGE_INDEX_PATH", s.indexPath)
	t.Setenv("GF_UNIFIED_STORAGE_INDEX_FILE_THRESHOLD", "0")
	t.Setenv("GF_UNIFIED_STORAGE_INDEX_REBUILD_INTERVAL", "0")
	h := compat.NewHelper(t)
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

func (s *phase) resources(gvr schema.GroupVersionResource) dynamic.ResourceInterface {
	return s.dynamic.Resource(gvr).Namespace(s.namespace)
}

func (s *phase) check(t *testing.T, afterUpdate bool, versions map[string]string) {
	t.Helper()
	for _, kind := range fixtureKinds {
		want := kind.expected(afterUpdate)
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
			s.checkSelectorList(t, kind.gvr, want, versions)
		})
		t.Run(kind.gvr.Resource+"/list-keys", func(t *testing.T) {
			s.checkKeys(t, kind.gvr, want, versions)
		})
	}
	if t.Failed() {
		t.FailNow()
	}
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
	readJSON(t, req, &result)
	for _, hit := range result.Hits {
		slices.Sort(hit.Tags)
	}
	require.ElementsMatch(t, want, result.Hits, params.Encode())
}

func (s *phase) checkSelectorList(t *testing.T, gvr schema.GroupVersionResource, fixtures []fixture, versions map[string]string) {
	t.Helper()
	remaining := make(map[string]fixture)
	for _, f := range fixtures {
		if f.labeled {
			remaining[f.name] = f
		}
	}
	client := s.resources(gvr)
	opts := metav1.ListOptions{LabelSelector: fixtureLabel + "=match", Limit: 1}
	maxPages := len(remaining) + 1
	for i := 0; i < maxPages; i++ {
		page, err := client.List(t.Context(), opts)
		require.NoError(t, err)
		require.LessOrEqual(t, len(page.Items), 1)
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
			require.Positive(t, i, "expected at least one continue token")
			require.Empty(t, remaining, "missing list items")
			return
		}
		token, err := resource.GetContinueToken(next)
		require.NoError(t, err)
		require.NotEmpty(t, token.SearchAfter, "expected a search-backed cursor")
		opts.Continue = next
	}
	t.Fatal("label-selected list did not finish paging")
}

// Keep the wire fields independent of the server so a renamed field fails here.
type listKeyItem struct {
	Namespace       string `json:"namespace"`
	Name            string `json:"name"`
	ResourceVersion string `json:"resourceVersion"`
	Folder          string `json:"folder"`
}

func (s *phase) checkKeys(t *testing.T, gvr schema.GroupVersionResource, fixtures []fixture, versions map[string]string) {
	t.Helper()
	path := fmt.Sprintf("/apis/%s/namespaces/%s/%s/list-keys", gvr.GroupVersion().String(), s.namespace, gvr.Resource)
	want := make([]listKeyItem, 0, len(fixtures))
	for _, f := range fixtures {
		require.NotEmpty(t, versions[f.name], "no recorded write for %s", f.name)
		want = append(want, listKeyItem{Namespace: s.namespace, Name: f.name, ResourceVersion: versions[f.name], Folder: f.parent})
	}
	opts := struct {
		Limit    int    `json:"limit"`
		Continue string `json:"continue,omitempty"`
	}{Limit: 1}
	var items []listKeyItem
	var snapshot string
	var snapshotRV int64
	for page := 0; page <= len(want); page++ {
		body, err := json.Marshal(opts)
		require.NoError(t, err)
		var result struct {
			APIVersion      string        `json:"apiVersion"`
			Kind            string        `json:"kind"`
			ResourceVersion string        `json:"resourceVersion"`
			Continue        string        `json:"continue"`
			Items           []listKeyItem `json:"items"`
		}
		req := s.rest.Post().AbsPath(path).SetHeader("Content-Type", "application/json").Body(body)
		readJSON(t, req, &result)
		require.LessOrEqual(t, len(result.Items), opts.Limit)
		require.Equal(t, "storage.grafana.app/v0alpha1", result.APIVersion)
		require.Equal(t, "ListKeyResponse", result.Kind)
		require.NotNil(t, result.Items)
		if page == 0 {
			snapshot = result.ResourceVersion
			snapshotRV, err = strconv.ParseInt(snapshot, 10, 64)
			require.NoError(t, err, "list-keys snapshot version")
		}
		require.Equal(t, snapshot, result.ResourceVersion, "list-keys snapshot changed across pages")
		for _, item := range result.Items {
			rv, err := strconv.ParseInt(item.ResourceVersion, 10, 64)
			require.NoError(t, err, "list-keys version for %s", item.Name)
			require.GreaterOrEqual(t, snapshotRV, rv, "list-keys snapshot predates %s", item.Name)
		}
		items = append(items, result.Items...)
		opts.Continue = result.Continue
		if opts.Continue == "" {
			require.ElementsMatch(t, want, items)
			return
		}
	}
	t.Fatal("list-keys did not finish paging")
}

func readJSON(t *testing.T, req *rest.Request, result any) {
	t.Helper()
	var status int
	body, err := req.Do(t.Context()).StatusCode(&status).Raw()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.NoError(t, json.Unmarshal(body, result), "%s", body)
}

// Bleve keeps the kind's parent directory in place when replacing an index,
// so capture the inner directory that holds the index itself.
func (s *phase) diskIndexes(t *testing.T) map[string]os.FileInfo {
	t.Helper()
	indexes := make(map[string]os.FileInfo)
	for _, kind := range fixtureKinds {
		prefix := filepath.Join(s.indexPath, s.namespace, kind.gvr.GroupResource().String())
		entries, err := os.ReadDir(prefix)
		require.NoError(t, err, "%s must have a file index", prefix)
		for _, entry := range entries {
			if entry.IsDir() {
				path := filepath.Join(prefix, entry.Name())
				info, err := entry.Info()
				require.NoError(t, err, path)
				require.NotContains(t, indexes, prefix, "multiple indexes under %s", prefix)
				indexes[prefix] = info
			}
		}
		require.Contains(t, indexes, prefix, "%s must have a file index", prefix)
	}
	return indexes
}

func (s *phase) checkIndexHandoff(t *testing.T) {
	t.Helper()
	current := s.diskIndexes(t)
	for prefix, before := range s.previous {
		require.Equal(t, before.reuse, os.SameFile(before.file, current[prefix]), "file index reuse under %s", prefix)
	}
}

func expectIndexReuse(t *testing.T, path string) bool {
	t.Helper()
	// Let Grafana be the first writer to the producer's index.
	index, err := bleve.OpenUsing(path, map[string]any{"read_only": true, "bolt_timeout": "1s"})
	if err != nil {
		t.Logf("expecting a rebuild of %s because Bleve could not open it: %v", path, err)
		return false
	}
	defer func() { require.NoError(t, index.Close()) }()

	raw, err := index.GetInternal([]byte("build_info"))
	var info struct {
		Features           []resource.IndexFeature `json:"features"`
		ReaderRequirements []resource.IndexFeature `json:"reader_requirements"`
	}
	if err == nil && len(raw) > 0 {
		err = json.Unmarshal(raw, &info)
	}
	if err != nil {
		t.Logf("expecting a rebuild of %s because its build info could not be read: %v", path, err)
		return false
	}
	missing := resource.MissingFeatures(info.Features, resource.RequiredIndexFeatures())
	unknown := resource.UnknownIndexRequirements(info.ReaderRequirements)
	reuse := len(missing) == 0 && len(unknown) == 0
	t.Logf("handoff for %s: reuse=%t, missing features=%v, unknown reader requirements=%v", path, reuse, missing, unknown)
	return reuse
}
