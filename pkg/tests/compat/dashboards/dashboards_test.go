// Package dashboards checks that dashboard history, trash, and restore survive a round
// trip between Grafana versions: each version reads the versions and trash entries the
// other one wrote, and restores what the other one deleted, for dashboards stored in the
// v1 and in the v2 schema.
package dashboards

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/client-go/dynamic"
	"k8s.io/utils/ptr"

	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	searchv0 "github.com/grafana/grafana/pkg/apis/search/v0alpha1"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/compat"
	"github.com/grafana/grafana/pkg/util"
)

func TestMain(m *testing.M) {
	compat.Main(m)
}

// TestCompatSetup creates the folder and the dashboards, saves history twice, and
// deletes trashed-by-setup.
func TestCompatSetup(t *testing.T) {
	h := compat.NewHelper(t)
	versions := dashboardVersions(t, h)
	ctx := context.Background()

	_, err := resource(h, folderGVR).Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": folderGVR.GroupVersion().String(),
		"kind":       "Folder",
		"metadata":   map[string]any{"name": folder},
		"spec":       map[string]any{"title": "Compat dashboard folder"},
	}}, metav1.CreateOptions{})
	require.NoError(t, err)

	writes := make(map[string]fixtureWrites, len(roundTrips))
	for _, trip := range roundTrips {
		t.Run(trip.name, func(t *testing.T) {
			c := client{roundTrip: trip, h: h, served: versions}
			w := c.withWriter(t, trip.setup)
			c.writes.Setup = w.apiGroupVersion()
			w.create(t, history, revision(1))
			w.save(t, history, revision(2))
			w.create(t, trashedBySetup, savedRevision{content: trashed[trashedBySetup]})
			w.create(t, trashedByUpdate, savedRevision{content: trashed[trashedByUpdate]})
			editor := c.withWriter(t, trip.edit)
			editor.writes.SetupTrash = editor.deleteToTrash(t, trashedBySetup)

			editor.checkHistory(t, revision(1), revision(2))
			editor.checkTrashed(t, trashedBySetup)
			writes[trip.name] = editor.writes
		})
	}
	saveFixtureWrites(t, writes)
}

// TestCompatUpdate runs on the other version: it reads the history and the trash the
// setup version wrote, saves and rolls back history, restores trashed-by-setup, and
// deletes trashed-by-update.
func TestCompatUpdate(t *testing.T) {
	writes := readFixtureWrites(t)
	require.NoError(t, validateSetupFixtures(writes, compat.IsNewer()))

	h := compat.NewHelper(t)
	versions := dashboardVersions(t, h)
	for _, trip := range roundTrips {
		written, exists := writes[trip.name]
		if !exists {
			// Setup may have run a release from before this fixture was added.
			continue
		}
		t.Run(trip.name, func(t *testing.T) {
			requireWriterVersion(t, versions, written.Setup)
			c := client{roundTrip: trip, h: h, served: versions, writes: written}.withWriter(t, trip.edit)
			c.writes.Update = c.apiGroupVersion()
			c.checkHistory(t, revision(1), revision(2))
			converted := trip.setup.version != trip.edit.version
			if converted {
				c.saveConvertedV2(t, history, revision(3))
			} else {
				c.save(t, history, revision(3))
			}
			rollback := rolledBackRevision()
			c.rollBack(t, history, 1, rollback.message)
			c.checkHistory(t, revision(1), revision(2), revision(3), rollback)

			c.restore(t, trashedBySetup)

			if converted {
				c.saveConvertedV2(t, trashedByUpdate, editedBeforeDelete)
			}
			c.writes.UpdateTrash = c.deleteToTrash(t, trashedByUpdate)
			c.checkTrashed(t, trashedByUpdate)
			writes[trip.name] = c.writes
		})
	}
	saveFixtureWrites(t, writes)
}

// TestCompatVerify runs on the setup version again: it reads what the other version
// wrote, restores trashed-by-update, and deletes everything.
func TestCompatVerify(t *testing.T) {
	h := compat.NewHelper(t)
	versions := dashboardVersions(t, h)
	writes := readFixtureWrites(t)
	ctx := context.Background()
	for _, trip := range roundTrips {
		t.Run(trip.name, func(t *testing.T) {
			written, exists := writes[trip.name]
			require.True(t, exists, "setup did not record fixture %s", trip.name)
			c := client{roundTrip: trip, h: h, served: versions, writes: written}.withWriter(t, trip.edit)
			live := []string{history, trashedByUpdate}
			if written.Update == "" {
				// The other release may predate this fixture.
				c.checkHistory(t, revision(1), revision(2))
				c.checkTrashed(t, trashedBySetup)
				for _, view := range c.views() {
					view.checkLive(t, trashedByUpdate, trashed[trashedByUpdate])
				}
			} else {
				requireWriterVersion(t, versions, written.Update)
				c.checkHistory(t, revision(1), revision(2), revision(3), rolledBackRevision())
				c.checkRestored(t, trashedBySetup, written.Update)
				c.restore(t, trashedByUpdate)
				live = append(live, trashedBySetup)
			}
			for _, name := range live {
				require.NoError(t, c.Delete(ctx, c.fixture(name), metav1.DeleteOptions{}), name)
			}
		})
	}
	require.NoError(t, resource(h, folderGVR).Delete(ctx, folder, metav1.DeleteOptions{}))
}

var (
	dashboardGR = schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}
	folderGVR   = schema.GroupVersionResource{Group: "folder.grafana.app", Version: "v1", Resource: "folders"}
)

// Fixture names and values are a contract with older versions: they verify them as
// written here, so change or remove them only together with those versions.
//
// Setup creates these fixtures for v1, v2 with a grid,
// and v1 then edited through v2 as the default UI does.
//
//	history          saved twice, as revision 1 and 2
//	trashed-by-setup deleted right away
//	trashed-by-update
//
// Update saves history as revision 3 and then rolls it back to revision 1, restores
// trashed-by-setup, and deletes trashed-by-update after a v2 edit in the mixed case.
// Verify restores trashed-by-update.
// Every revision changes the title, the panel title, and the panel's query, and every
// panel names its visualization and Prometheus datasource, so a version that drops the
// panel or its plugin bindings while reading history or trash fails.
const (
	folder          = "compat-dashboard-folder"
	history         = "history"
	trashedBySetup  = "trashed-by-setup"
	trashedByUpdate = "trashed-by-update"
	panelWidth      = 12
	panelHeight     = 8
)

// content is what each check expects a dashboard to hold.
type content struct {
	Title, Panel, Query string
	// Viz is the panel plugin, Datasource the datasource type and UID of the query.
	Viz, DatasourceType, DatasourceUID string
}

func panel(title, panelTitle, query string) content {
	return content{
		Title: title, Panel: panelTitle, Query: query,
		Viz: "timeseries", DatasourceType: "prometheus", DatasourceUID: "compat-prometheus",
	}
}

type savedRevision struct {
	content
	message string
}

func revision(n int) savedRevision {
	return savedRevision{
		content: panel(fmt.Sprintf("History %d", n), fmt.Sprintf("Panel %d", n), fmt.Sprintf(`up{revision="%d"}`, n)),
		message: fmt.Sprintf("Save revision %d", n),
	}
}

func rolledBackRevision() savedRevision {
	return savedRevision{content: revision(1).content, message: "Restore revision 1"}
}

var trashed = map[string]content{
	trashedBySetup:  panel("Compat trashed by setup", "Trashed by setup", `up{trashed="setup"}`),
	trashedByUpdate: panel("Compat trashed by update", "Trashed by update", `up{trashed="update"}`),
}

var editedBeforeDelete = savedRevision{
	content: panel("Compat trashed after v2 edit", "Edited before deletion", `up{trashed="after-v2-edit"}`),
	message: "Edit before deleting",
}

// schemaFamily describes how to write fixtures through the stable API version.
type schemaFamily struct {
	version string
	spec    func(*testing.T, content) map[string]any
	// fieldValidation is what the family's editor sends on save.
	fieldValidation string
}

type roundTrip struct {
	name        string
	setup, edit schemaFamily
}

// fixtureWrites carries the selected API versions and trash metadata from
// the writing phase to the next phase.
type fixtureWrites struct {
	Setup  string
	Update string

	SetupTrash  trashMetadata `json:",omitzero"`
	UpdateTrash trashMetadata `json:",omitzero"`
}

type trashMetadata struct {
	LegacyID        string
	DeletedBy       string
	DeletedAtMillis int64
}

func readFixtureWrites(t *testing.T) map[string]fixtureWrites {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(compat.Dir(t), fixtureManifestFile))
	require.NoError(t, err)
	var writes map[string]fixtureWrites
	require.NoError(t, json.Unmarshal(data, &writes))
	require.NotEmpty(t, writes, "setup fixture manifest")
	return writes
}

func saveFixtureWrites(t *testing.T, writes map[string]fixtureWrites) {
	t.Helper()
	data, err := json.Marshal(writes)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(compat.Dir(t), fixtureManifestFile), data, 0o600))
}

func validateSetupFixtures(writes map[string]fixtureWrites, newer bool) error {
	if !newer {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(writes)) {
		if !slices.ContainsFunc(roundTrips, func(trip roundTrip) bool { return trip.name == name }) {
			return fmt.Errorf("newer Update does not recognize Setup fixture %q", name)
		}
	}
	return nil
}

func TestValidateSetupFixtures(t *testing.T) {
	writes := map[string]fixtureWrites{"v1": {}}
	require.NoError(t, validateSetupFixtures(writes, true), "newer Update can have extra fixtures")

	writes["unrecognized"] = fixtureWrites{}
	require.ErrorContains(t, validateSetupFixtures(writes, true), `newer Update does not recognize Setup fixture "unrecognized"`)
	require.NoError(t, validateSetupFixtures(writes, false), "older Update may predate the fixture")
}

const fixtureManifestFile = "dashboard-write-versions.json"

var (
	v1Family = schemaFamily{version: "v1", spec: v1Spec, fieldValidation: metav1.FieldValidationIgnore}
	v2Family = schemaFamily{version: "v2", spec: v2Spec}

	roundTrips = []roundTrip{
		{name: "v1", setup: v1Family, edit: v1Family},
		{name: "v2", setup: v2Family, edit: v2Family},
		{name: "v1v2", setup: v1Family, edit: v2Family},
	}
)

func TestFixtureUIDs(t *testing.T) {
	seen := make(map[string]bool)
	for _, trip := range roundTrips {
		for _, name := range []string{history, trashedBySetup, trashedByUpdate} {
			uid := trip.fixture(name)
			require.NoError(t, util.ValidateUID(uid), "%s", uid)
			require.False(t, seen[uid], "duplicate fixture UID %s", uid)
			seen[uid] = true
		}
	}
}

func (r roundTrip) fixture(name string) string {
	if r.name == "v1" {
		return "compat-dashboard-" + name
	}
	return "compat-dashboard-" + r.name + "-" + name
}

// client reads or writes a round trip's fixtures in one dashboard API version.
type client struct {
	roundTrip
	writer  schemaFamily
	h       *apis.K8sTestHelper
	version string
	served  []string
	writes  fixtureWrites
	dynamic.ResourceInterface
}

func dashboardVersions(t *testing.T, h *apis.K8sTestHelper) []string {
	t.Helper()
	res, ok := compat.Served(t, h)[dashboardGR]
	require.True(t, ok, "dashboards are not served")
	return res.Versions
}

func requireWriterVersion(t *testing.T, served []string, apiVersion string) {
	t.Helper()
	if !compat.IsNewer() {
		return
	}
	gv, err := schema.ParseGroupVersion(apiVersion)
	require.NoError(t, err)
	require.Equal(t, dashboardGR.Group, gv.Group, "dashboard writer API group in %q", apiVersion)
	require.Contains(t, served, gv.Version, "older Grafana wrote dashboards in %s, which newer Grafana must still serve", apiVersion)
}

func (c client) withWriter(t *testing.T, writer schemaFamily) client {
	t.Helper()
	require.Contains(t, c.served, writer.version, "dashboard fixture writer API version")
	c.writer = writer
	return c.withVersion(writer.version)
}

// views reads each fixture through every served version, including new versions that
// do not have a fixture writer or content parser yet.
func (c client) views() []client {
	views := make([]client, 0, len(c.served))
	for _, version := range c.served {
		views = append(views, c.withVersion(version))
	}
	return views
}

func (c client) withVersion(version string) client {
	c.version = version
	c.ResourceInterface = resource(c.h, dashboardGR.WithVersion(version))
	return c
}

func (c client) create(t *testing.T, name string, want savedRevision) {
	t.Helper()
	annotations := map[string]any{utils.AnnoKeyFolder: folder}
	if want.message != "" {
		annotations[utils.AnnoKeyMessage] = want.message
	}
	_, err := c.Create(context.Background(), &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": c.apiGroupVersion(),
		"kind":       "Dashboard",
		"metadata":   map[string]any{"name": c.fixture(name), "annotations": annotations},
		"spec":       c.writeSpec(t, want.content),
	}}, metav1.CreateOptions{})
	require.NoError(t, err, "create %s in %s", c.fixture(name), c.version)
}

// save replaces the dashboard's content with another revision of the same schema.
func (c client) save(t *testing.T, name string, want savedRevision) {
	t.Helper()
	c.saveSpec(t, c.getDashboard(t, name), c.writeSpec(t, want.content), want.message)
}

func (c client) writeSpec(t *testing.T, want content) map[string]any {
	t.Helper()
	return c.writer.spec(t, want)
}

// saveConvertedV2 edits the spec fetched by the v2 editor while the dashboard is
// still stored in v1. Keep every field supplied by the API's conversion.
func (c client) saveConvertedV2(t *testing.T, name string, want savedRevision) {
	t.Helper()
	live := c.getDashboard(t, name)
	spec := c.dashboardSpec(t, name, live)
	require.NoError(t, unstructured.SetNestedField(spec, want.Title, "title"))
	require.NoError(t, unstructured.SetNestedField(spec, want.Panel, "elements", "panel-1", "spec", "title"))

	queryPath := []string{"elements", "panel-1", "spec", "data", "spec", "queries"}
	queries, _, err := unstructured.NestedSlice(spec, queryPath...)
	require.NoError(t, err)
	require.Len(t, queries, 1, "queries in converted %s", c.fixture(name))
	query, ok := queries[0].(map[string]any)
	require.True(t, ok, "query in converted %s must be an object", c.fixture(name))
	require.NoError(t, unstructured.SetNestedField(query, want.Query, "spec", "query", "spec", "expr"))
	require.NoError(t, unstructured.SetNestedSlice(spec, queries, queryPath...))
	c.saveSpec(t, live, spec, want.message)
}

// saveSpec sends the update the dashboard editor sends: it keeps the folder, sets the
// spec, and leaves out the resourceVersion, so the save does not depend on it.
func (c client) saveSpec(t *testing.T, live *unstructured.Unstructured, spec map[string]any, message string) {
	t.Helper()
	_, err := c.Update(context.Background(), &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": c.apiGroupVersion(),
		"kind":       "Dashboard",
		"metadata": map[string]any{"name": live.GetName(), "annotations": map[string]any{
			utils.AnnoKeyFolder:           live.GetAnnotations()[utils.AnnoKeyFolder],
			utils.AnnoKeyGrantPermissions: "default",
			utils.AnnoKeyMessage:          message,
		}},
		"spec": spec,
	}}, metav1.UpdateOptions{FieldValidation: c.writer.fieldValidation})
	require.NoError(t, err, "save %s in %s", live.GetName(), c.version)
}

// rollBack saves the spec of an earlier revision as a new one, as the version history
// view does.
func (c client) rollBack(t *testing.T, name string, generation int64, message string) {
	t.Helper()
	var oldSpec map[string]any
	for _, item := range c.listRevisions(t, name, utils.LabelKeyGetHistory) {
		spec := c.dashboardSpec(t, name, &item)
		if item.GetGeneration() == generation {
			oldSpec = spec
		}
	}
	require.NotNil(t, oldSpec, "revision %d of %s in its history", generation, c.fixture(name))
	c.saveSpec(t, c.getDashboard(t, name), oldSpec, message)
}

// restore recreates a deleted dashboard from its trash entry, as the recently deleted
// view does.
func (c client) restore(t *testing.T, name string) {
	t.Helper()
	obj := c.checkTrashed(t, name)
	metadata, _, err := unstructured.NestedMap(obj.Object, "metadata")
	require.NoError(t, err, "trash metadata for %s", c.fixture(name))
	metadata["resourceVersion"] = ""
	require.NoError(t, unstructured.SetNestedField(metadata, "default", "annotations", utils.AnnoKeyGrantPermissions))
	body, err := json.Marshal(map[string]any{"metadata": metadata, "spec": obj.Object["spec"]})
	require.NoError(t, err, "restore payload for %s", c.fixture(name))
	raw := c.post(t, c.version, body, http.StatusCreated)
	var restored unstructured.Unstructured
	require.NoError(t, json.Unmarshal(raw, &restored), "decode restored %s in %s", c.fixture(name), c.version)
	require.Equal(t, c.fixture(name), restored.GetName(), "restored dashboard in %s", c.version)
	c.checkRestored(t, name, c.apiGroupVersion())
}

// checkHistory checks every saved revision of history, given oldest first, in the order
// the API returns them, and that the live dashboard is the last one, in its folder.
func (c client) checkHistory(t *testing.T, want ...savedRevision) {
	t.Helper()
	for _, v := range c.views() {
		items := v.listRevisions(t, history, utils.LabelKeyGetHistory)
		read := func(obj *unstructured.Unstructured) (content, bool) {
			return v.readContent(t, history, obj)
		}
		require.NoError(t, historyError(items, read, want...), "%s in %s", v.fixture(history), v.version)

		live := v.checkLive(t, history, want[len(want)-1].content)
		require.EqualValues(t, len(want), live.GetGeneration(), "%s in %s", v.fixture(history), v.version)
	}

	// Public reads convert the spec. Read the versions directly from storage to check
	// that revisions 1 and 2 kept Setup's version and later revisions kept Update's.
	var versions []string
	for gen := len(want); gen >= 1; gen-- {
		version := c.writes.Setup
		if gen > 2 {
			version = c.writes.Update
		}
		require.NotEmpty(t, version, "writer API version for revision %d of %s", gen, c.fixture(history))
		versions = append(versions, version)
	}
	require.Equal(t, versions, c.storedAPIVersions(t, history, resourcepb.ListRequest_HISTORY), "stored API version of each revision of %s, newest first", c.fixture(history))
}

// historyError compares the history entries, which the API returns newest first, with
// the expected revisions, oldest first. The reader reports whether it knows the schema.
func historyError(items []unstructured.Unstructured, read func(*unstructured.Unstructured) (content, bool), want ...savedRevision) error {
	if len(items) != len(want) {
		return fmt.Errorf("want %d history revisions, got %d", len(want), len(items))
	}
	for i := range items {
		generation := len(want) - i
		if got := items[i].GetGeneration(); got != int64(generation) {
			return fmt.Errorf("history, newest first: want generation %d at index %d, got %d", generation, i, got)
		}
		expected := want[generation-1]
		if message := items[i].GetAnnotations()[utils.AnnoKeyMessage]; message != expected.message {
			return fmt.Errorf("history generation %d: want message %q, got %q", generation, expected.message, message)
		}
		if got, known := read(&items[i]); known && got != expected.content {
			return fmt.Errorf("history generation %d: want %+v, got %+v", generation, expected.content, got)
		}
	}
	return nil
}

// The history API returns revisions newest first, and the version history view shows
// them in that order, so a revision out of order, repeated, or with other content is a
// broken history.
func TestHistoryError(t *testing.T) {
	entry := func(generation int64, rev savedRevision) unstructured.Unstructured {
		obj := unstructured.Unstructured{Object: map[string]any{"spec": v1Spec(t, rev.content)}}
		obj.SetGeneration(generation)
		obj.SetAnnotations(map[string]string{utils.AnnoKeyMessage: rev.message})
		return obj
	}
	v1, v2 := entry(1, revision(1)), entry(2, revision(2))
	read := func(obj *unstructured.Unstructured) (content, bool) {
		got, err := parseV1(obj.Object["spec"].(map[string]any))
		require.NoError(t, err)
		return got, true
	}
	for _, tc := range []struct {
		name string
		read func(*unstructured.Unstructured) (content, bool)
	}{
		{name: "known schema", read: read},
		{name: "unknown schema", read: func(*unstructured.Unstructured) (content, bool) { return content{}, false }},
	} {
		require.NoError(t, historyError([]unstructured.Unstructured{v2, v1}, tc.read, revision(1), revision(2)), tc.name)
		require.Error(t, historyError([]unstructured.Unstructured{v1, v2}, tc.read, revision(1), revision(2)), "oldest first for %s", tc.name)
		require.Error(t, historyError([]unstructured.Unstructured{v2, v2}, tc.read, revision(1), revision(2)), "repeated revision for %s", tc.name)
		require.Error(t, historyError([]unstructured.Unstructured{v2}, tc.read, revision(1), revision(2)), "missing revision for %s", tc.name)
	}

	emptied := revision(2)
	emptied.Query = ""
	require.Error(t, historyError([]unstructured.Unstructured{v2, v2, v1}, read, revision(1), revision(2)), "repeated revision")
	require.Error(t, historyError([]unstructured.Unstructured{entry(2, emptied), v1}, read, revision(1), revision(2)), "lost query")
	for _, change := range []func(*content){
		func(c *content) { c.Viz = "table" },
		func(c *content) { c.DatasourceType = "" },
		func(c *content) { c.DatasourceUID = "other" },
	} {
		rebound := revision(2)
		change(&rebound.content)
		require.Error(t, historyError([]unstructured.Unstructured{entry(2, rebound), v1}, read, revision(1), revision(2)), "changed plugin binding %+v", rebound)
	}

	rollback := rolledBackRevision()
	want := []savedRevision{revision(1), revision(2), revision(3), rollback}
	items := []unstructured.Unstructured{entry(4, rollback), entry(3, revision(3)), v2, v1}
	require.NoError(t, historyError(items, read, want...))
	items[1].SetAnnotations(nil)
	require.ErrorContains(t, historyError(items, read, want...), `generation 3: want message "Save revision 3", got ""`)
	items[1] = entry(3, revision(3))
	items[0] = entry(4, revision(1))
	require.ErrorContains(t, historyError(items, read, want...), `generation 4: want message "Restore revision 1", got "Save revision 1"`)
}

func (c client) deleteToTrash(t *testing.T, name string) trashMetadata {
	t.Helper()
	live := c.getDashboard(t, name)
	legacyID := live.GetLabels()[utils.LabelKeyDeprecatedInternalID] //nolint:staticcheck // The restore must preserve this legacy ID.
	require.NotEmpty(t, legacyID, "legacy ID of %s before delete", c.fixture(name))
	require.NoError(t, c.Delete(context.Background(), c.fixture(name), metav1.DeleteOptions{}))
	obj := c.trashEntry(t, name)
	require.NotNil(t, obj, "%s in the trash in %s", c.fixture(name), c.version)
	deletedAt := obj.GetDeletionTimestamp()
	require.NotNil(t, deletedAt, "deletion timestamp of %s", c.fixture(name))
	require.False(t, deletedAt.IsZero(), "deletion timestamp of %s", c.fixture(name))
	return trashMetadata{
		LegacyID:        legacyID,
		DeletedBy:       c.h.Org1.Admin.Identity.GetUID(),
		DeletedAtMillis: deletedAt.UnixMilli(),
	}
}

// checkTrashed returns the validated trash entry in the editing API's version for restore.
func (c client) checkTrashed(t *testing.T, name string) *unstructured.Unstructured {
	t.Helper()
	want, writerAPIVersion := c.expectedTrash(name)
	wantTrash := c.expectedTrashMetadata(name)
	require.NotEmpty(t, wantTrash.LegacyID, "manifest legacy ID for %s", c.fixture(name))
	var forRestore *unstructured.Unstructured
	for _, v := range c.views() {
		_, err := v.Get(context.Background(), v.fixture(name), metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "%s after delete: expected not found, got %v", v.fixture(name), err)
		obj := v.trashEntry(t, name)
		require.NotNil(t, obj, "%s in the trash in %s", v.fixture(name), v.version)
		v.checkDashboard(t, name, obj, want)
		require.Equal(t, wantTrash.LegacyID, obj.GetLabels()[utils.LabelKeyDeprecatedInternalID], //nolint:staticcheck
			"legacy ID of %s in the trash in %s", v.fixture(name), v.version)
		require.Equal(t, wantTrash.DeletedBy, obj.GetAnnotations()[utils.AnnoKeyUpdatedBy],
			"deleter of %s in the trash in %s", v.fixture(name), v.version)
		deletedAt := obj.GetDeletionTimestamp()
		require.NotNil(t, deletedAt, "deletion timestamp of %s in %s", v.fixture(name), v.version)
		require.Equal(t, wantTrash.DeletedAtMillis, deletedAt.UnixMilli(),
			"deletion timestamp of %s in %s", v.fixture(name), v.version)
		if v.version == c.version {
			forRestore = obj
		}
	}
	require.NotEmpty(t, writerAPIVersion, "writer API version for %s", c.fixture(name))
	require.Equal(t, []string{writerAPIVersion}, c.storedAPIVersions(t, name, resourcepb.ListRequest_TRASH), "stored API version of %s in the trash", c.fixture(name))
	require.NotNil(t, forRestore, "%s in the trash in %s", c.fixture(name), c.version)
	row := c.trashRow(t, name)
	require.NotNil(t, row, "%s on the recently deleted page", c.fixture(name))
	require.NotNil(t, row.Fields, "trash row fields for %s", c.fixture(name))
	require.Equal(t, want.Title, row.Fields.Object["title"], "trash row title for %s", c.fixture(name))
	require.Equal(t, folder, row.Fields.Object["folder"], "trash row folder for %s", c.fixture(name))
	require.Equal(t, wantTrash.DeletedBy, row.Fields.Object["deleted_by"], "trash row deleter for %s", c.fixture(name))
	require.Equal(t, float64(wantTrash.DeletedAtMillis), row.Fields.Object["deletion_time"], "trash row deletion timestamp for %s", c.fixture(name))
	return forRestore
}

func (c client) expectedTrash(name string) (content, string) {
	if name == trashedByUpdate && c.setup.version != c.edit.version && c.writes.Update != "" {
		return editedBeforeDelete.content, c.writes.Update
	}
	return trashed[name], c.writes.Setup
}

func TestExpectedTrashAfterV2Edit(t *testing.T) {
	const setupVersion = "dashboard.grafana.app/v1"
	const updateVersion = "dashboard.grafana.app/v2"
	c := client{
		roundTrip: roundTrip{setup: v1Family, edit: v2Family},
		writes:    fixtureWrites{Setup: setupVersion},
	}
	want, version := c.expectedTrash(trashedByUpdate)
	require.Equal(t, trashed[trashedByUpdate], want)
	require.Equal(t, setupVersion, version)

	c.writes.Update = updateVersion
	want, version = c.expectedTrash(trashedByUpdate)
	require.Equal(t, editedBeforeDelete.content, want)
	require.Equal(t, updateVersion, version)

	want, version = c.expectedTrash(trashedBySetup)
	require.Equal(t, trashed[trashedBySetup], want)
	require.Equal(t, setupVersion, version)
}

func (c client) expectedTrashMetadata(name string) trashMetadata {
	if name == trashedByUpdate {
		return c.writes.UpdateTrash
	}
	return c.writes.SetupTrash
}

// checkRestored checks a restored dashboard: it is back in its folder with its content,
// and no longer in the trash.
func (c client) checkRestored(t *testing.T, name, writerAPIVersion string) {
	t.Helper()
	want, _ := c.expectedTrash(name)
	legacyID := c.expectedTrashMetadata(name).LegacyID
	require.NotEmpty(t, legacyID, "manifest legacy ID for %s", c.fixture(name))
	for _, v := range c.views() {
		obj := v.checkLive(t, name, want)
		require.Equal(t, legacyID, obj.GetLabels()[utils.LabelKeyDeprecatedInternalID], //nolint:staticcheck
			"legacy ID of restored %s in %s", v.fixture(name), v.version)
		require.Nil(t, v.trashEntry(t, name), "%s in the trash after restore in %s", v.fixture(name), v.version)
	}
	require.NotEmpty(t, writerAPIVersion, "restore API version for %s", c.fixture(name))
	require.Equal(t, writerAPIVersion, c.storedAPIVersions(t, name, resourcepb.ListRequest_HISTORY)[0], "stored API version of restored %s", c.fixture(name))
	require.Nil(t, c.trashRow(t, name), "%s on the recently deleted page after restore", c.fixture(name))
}

// storedAPIVersions reads the apiVersion of each persisted entry of name from storage, newest
// first, as written and without conversion.
func (c client) storedAPIVersions(t *testing.T, name string, source resourcepb.ListRequest_Source) []string {
	t.Helper()
	ctx := identity.WithRequester(t.Context(), c.h.Org1.Admin.Identity)
	key := &resourcepb.ResourceKey{
		Namespace: c.h.Namespacer(c.h.Org1.Admin.Identity.GetOrgID()),
		Group:     dashboardGR.Group,
		Resource:  dashboardGR.Resource,
		Name:      c.fixture(name),
	}
	rsp, err := c.h.GetEnv().ResourceClient.List(ctx, &resourcepb.ListRequest{Source: source, Options: &resourcepb.ListOptions{Key: key}})
	require.NoError(t, err)
	var versions []string
	for _, item := range rsp.Items {
		var obj metav1.PartialObjectMetadata
		require.NoError(t, json.Unmarshal(item.Value, &obj))
		if obj.Name != c.fixture(name) {
			continue
		}
		versions = append(versions, obj.APIVersion)
	}
	require.NotEmpty(t, versions, "%s in storage", c.fixture(name))
	return versions
}

// trashRow looks up the dashboard through the recently deleted page's search endpoint.
func (c client) trashRow(t *testing.T, name string) *searchv0.ResultItem {
	t.Helper()
	body, err := json.Marshal(searchv0.TrashQuery{
		TypeMeta: metav1.TypeMeta{APIVersion: searchv0.APIVERSION, Kind: searchv0.KindTrashQuery},
		Fields:   []string{"title", "folder", "tags", "deleted_by", "deletion_time"},
		Limit:    100,
	})
	require.NoError(t, err)
	raw := c.post(t, v1Family.version, body, http.StatusOK, "trash")
	page, err := decodeTrashResults(raw)
	require.NoError(t, err, "decode trash page for %s: %s", c.fixture(name), raw)
	for _, item := range page.Items {
		if item.Resource.Name == c.fixture(name) {
			return &item
		}
	}
	return nil
}

func (c client) post(t *testing.T, version string, body []byte, wantStatus int, subresources ...string) []byte {
	t.Helper()
	gv := dashboardGR.WithVersion(version).GroupVersion()
	admin := c.h.Org1.Admin
	client := admin.RESTClient(t, &gv)
	t.Cleanup(func() { utilnet.CloseIdleConnectionsFor(client.Client.Transport) })
	request := client.Post().
		Namespace(c.h.Namespacer(admin.Identity.GetOrgID())).
		Resource(dashboardGR.Resource).
		SubResource(subresources...).
		SetHeader("Content-Type", "application/json").
		Body(body)
	result := request.Do(t.Context())
	raw, err := result.Raw()
	require.NoError(t, err, "POST %s: %s", request.URL().Path, raw)
	var status int
	result.StatusCode(&status)
	require.Equal(t, wantStatus, status, "POST %s: %s", request.URL().Path, raw)
	return raw
}

func decodeTrashResults(data []byte) (searchv0.TrashResults, error) {
	var page searchv0.TrashResults
	if err := json.Unmarshal(data, &page); err != nil {
		return searchv0.TrashResults{}, err
	}
	if page.APIVersion != searchv0.APIVERSION || page.Kind != searchv0.KindTrashResults {
		return searchv0.TrashResults{}, fmt.Errorf("expected %s %s, got %q %q", searchv0.APIVERSION, searchv0.KindTrashResults, page.APIVersion, page.Kind)
	}
	if page.Items == nil {
		return searchv0.TrashResults{}, fmt.Errorf("expected a trash items array")
	}
	for i, item := range page.Items {
		if item.Resource.Name == "" {
			return searchv0.TrashResults{}, fmt.Errorf("trash item %d has no resource name", i)
		}
	}
	return page, nil
}

func TestDecodeTrashResults(t *testing.T) {
	const header = `{"apiVersion":"search.grafana.app/v0alpha1","kind":"TrashResults"`
	for _, tc := range []struct {
		name string
		body string
		rows int
		err  string
	}{
		{name: "empty page", body: header + `,"items":[]}`},
		{name: "one row", body: header + `,"items":[{"resource":{"name":"dashboard"}}]}`, rows: 1},
		{name: "wrong kind", body: `{"apiVersion":"search.grafana.app/v0alpha1","kind":"Status","items":[]}`, err: "expected search.grafana.app/v0alpha1 TrashResults"},
		{name: "missing items", body: header + `}`, err: "expected a trash items array"},
		{name: "null items", body: header + `,"items":null}`, err: "expected a trash items array"},
		{name: "object instead of items", body: header + `,"items":{}}`, err: "cannot unmarshal"},
		{name: "null row", body: header + `,"items":[null]}`, err: "has no resource name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := decodeTrashResults([]byte(tc.body))
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			require.Len(t, page.Items, tc.rows)
		})
	}
}

func (c client) getDashboard(t *testing.T, name string) *unstructured.Unstructured {
	t.Helper()
	obj, err := c.Get(context.Background(), c.fixture(name), metav1.GetOptions{})
	require.NoError(t, err, "get %s in %s", c.fixture(name), c.version)
	require.Equal(t, c.fixture(name), obj.GetName(), "get dashboard in %s", c.version)
	return obj
}

func (c client) checkLive(t *testing.T, name string, want content) *unstructured.Unstructured {
	t.Helper()
	obj := c.getDashboard(t, name)
	c.checkDashboard(t, name, obj, want)
	return obj
}

func (c client) checkDashboard(t *testing.T, name string, obj *unstructured.Unstructured, want content) {
	t.Helper()
	if got, known := c.readContent(t, name, obj); known {
		require.Equal(t, want, got, "%s in %s", c.fixture(name), c.version)
	}
	require.Equal(t, folder, obj.GetAnnotations()[utils.AnnoKeyFolder], "folder of %s in %s", c.fixture(name), c.version)
}

func (c client) readContent(t *testing.T, name string, obj *unstructured.Unstructured) (content, bool) {
	t.Helper()
	spec := c.dashboardSpec(t, name, obj)
	var got content
	var err error
	switch c.version {
	case "v0alpha1", "v1", "v1beta1":
		got, err = parseV1(spec)
	case "v2alpha1":
		got, err = parseV2Alpha1(spec)
	case "v2", "v2beta1":
		got, err = parseV2(spec, c.version)
	default:
		return content{}, false
	}
	require.NoError(t, err, "%s in %s", c.fixture(name), c.version)
	return got, true
}

// dashboardSpec validates the common response before returning the version-specific spec.
func (c client) dashboardSpec(t *testing.T, name string, obj *unstructured.Unstructured) map[string]any {
	t.Helper()
	require.Equal(t, c.fixture(name), obj.GetName(), "dashboard in %s", c.version)
	require.Equal(t, c.apiGroupVersion(), obj.GetAPIVersion(), "%s", c.fixture(name))
	require.Equal(t, "Dashboard", obj.GetKind(), "%s in %s", c.fixture(name), c.version)
	failed, _, err := unstructured.NestedBool(obj.Object, "status", "conversion", "failed")
	require.NoError(t, err, "%s in %s", c.fixture(name), c.version)
	if failed {
		msg, _, _ := unstructured.NestedString(obj.Object, "status", "conversion", "error")
		t.Fatalf("%s in %s: conversion failed: %s", c.fixture(name), c.version, msg)
	}
	spec, _, err := unstructured.NestedMap(obj.Object, "spec")
	require.NoError(t, err, "%s in %s", c.fixture(name), c.version)
	require.NotEmpty(t, spec, "%s spec in %s", c.fixture(name), c.version)
	return spec
}

func (c client) apiGroupVersion() string {
	return dashboardGR.WithVersion(c.version).GroupVersion().String()
}

func (c client) trashEntry(t *testing.T, name string) *unstructured.Unstructured {
	t.Helper()
	for _, item := range c.listRevisions(t, name, utils.LabelKeyGetTrash) {
		if item.GetName() == c.fixture(name) {
			return &item
		}
	}
	return nil
}

func (c client) listRevisions(t *testing.T, name, label string) []unstructured.Unstructured {
	t.Helper()
	list, err := c.List(context.Background(), metav1.ListOptions{
		LabelSelector: label + "=true",
		FieldSelector: "metadata.name=" + c.fixture(name),
	})
	require.NoError(t, err, "%s in %s with %s", c.fixture(name), c.version, label)
	require.Equal(t, c.apiGroupVersion(), list.GetAPIVersion(), "%s list with %s", c.fixture(name), label)
	return list.Items
}

func v1Spec(_ *testing.T, c content) map[string]any {
	return map[string]any{
		"title":         c.Title,
		"schemaVersion": int64(41),
		"panels": []any{map[string]any{
			"id":      int64(1),
			"title":   c.Panel,
			"gridPos": classicGridPosition(0, panelWidth, panelHeight),
			"type":    c.Viz,
			"targets": []any{map[string]any{
				"refId":      "A",
				"expr":       c.Query,
				"datasource": map[string]any{"type": c.DatasourceType, "uid": c.DatasourceUID},
			}},
		}},
	}
}

func parseV1(spec map[string]any) (content, error) {
	if err := checkV1Wire(spec); err != nil {
		return content{}, err
	}

	type binding struct {
		Type string `json:"type"`
		UID  string `json:"uid"`
	}
	var dashboard struct {
		Title  string `json:"title"`
		Panels []struct {
			Title   string `json:"title"`
			Type    string `json:"type"`
			Targets []struct {
				Expr       string  `json:"expr"`
				Datasource binding `json:"datasource"`
				Hide       bool    `json:"hide"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(spec, &dashboard); err != nil {
		return content{}, err
	}
	panel := dashboard.Panels[len(dashboard.Panels)-1]
	target := panel.Targets[0]
	if target.Hide {
		return content{}, fmt.Errorf("classic panel's only query is hidden")
	}
	return content{
		Title: dashboard.Title, Panel: panel.Title, Query: target.Expr, Viz: panel.Type,
		DatasourceType: target.Datasource.Type, DatasourceUID: target.Datasource.UID,
	}, nil
}

func TestParseV1ChecksQueryVisibility(t *testing.T) {
	want := revision(1).content
	spec := v1Spec(t, want)
	panel := spec["panels"].([]any)[0].(map[string]any)
	target := panel["targets"].([]any)[0].(map[string]any)

	got, err := parseV1(spec)
	require.NoError(t, err)
	require.Equal(t, want, got)

	target["hide"] = false
	got, err = parseV1(spec)
	require.NoError(t, err)
	require.Equal(t, want, got)

	target["hide"] = true
	_, err = parseV1(spec)
	require.ErrorContains(t, err, "only query is hidden")
}

func checkV1Wire(spec map[string]any) error {
	panel := map[string]any{
		"id":      1,
		"targets": []any{map[string]any{"refId": "A", "datasource": map[string]any{}}},
	}
	panel["gridPos"] = classicGridPosition(0, panelWidth, panelHeight)
	return checkWireProjection([]any{panel}, spec["panels"], "spec.panels")
}

func classicGridPosition(y, width, height int) map[string]any {
	return map[string]any{"x": int64(0), "y": int64(y), "w": int64(width), "h": int64(height)}
}

// A projection checks every listed field, including empty objects and arrays. Maps
// may have additional fields, while array order and membership are part of the fixture.
func checkWireProjection(want, got any, path string) error {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok || g == nil {
			return fmt.Errorf("%s: expected an object, got %v", path, got)
		}
		for _, key := range slices.Sorted(maps.Keys(w)) {
			if err := checkWireProjection(w[key], g[key], path+"."+key); err != nil {
				return err
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok || g == nil || len(w) != len(g) {
			return fmt.Errorf("%s: expected an array of %d items, got %v", path, len(w), got)
		}
		for i := range w {
			if err := checkWireProjection(w[i], g[i], fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	default:
		// The client may represent the same wire integer as an int64 or float64.
		wJSON, err := json.Marshal(want)
		if err != nil {
			return err
		}
		gJSON, err := json.Marshal(got)
		if err != nil {
			return err
		}
		if string(wJSON) != string(gJSON) {
			return fmt.Errorf("%s: expected %s, got %s", path, wJSON, gJSON)
		}
	}
	return nil
}

func v2Spec(t *testing.T, c content) map[string]any {
	t.Helper()
	query := dashv2.NewDashboardPanelQueryKind()
	query.Spec.Query.Group = c.DatasourceType
	query.Spec.Query.Datasource = &dashv2.DashboardV2DataQueryKindDatasource{Name: &c.DatasourceUID}
	query.Spec.Query.Spec["expr"] = c.Query

	panel := dashv2.NewDashboardPanelKind()
	panel.Spec.Id = 1
	panel.Spec.Title = c.Panel
	panel.Spec.Description = ptr.To("")
	panel.Spec.Data.Spec.Queries = []dashv2.DashboardPanelQueryKind{*query}
	panel.Spec.VizConfig.Group = c.Viz

	spec := dashv2.NewDashboardSpec()
	spec.Title = c.Title
	spec.Elements["panel-1"] = dashv2.DashboardElement{PanelKind: panel}
	spec.Layout = fixtureLayout()
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(spec)
	require.NoError(t, err)
	return obj
}

func fixtureLayout() dashv2.DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind {
	item := dashv2.NewDashboardGridLayoutItemKind()
	item.Spec.Width = panelWidth
	item.Spec.Height = panelHeight
	item.Spec.Element.Name = "panel-1"
	grid := dashv2.NewDashboardGridLayoutKind()
	grid.Spec.Items = []dashv2.DashboardGridLayoutItemKind{*item}
	return dashv2.DashboardGridLayoutKindOrRowsLayoutKindOrAutoGridLayoutKindOrTabsLayoutKind{GridLayoutKind: grid}
}

// checkV2Wire checks the layout and the fields that panel rendering depends on before
// the generated Go types can turn missing fields into zero values.
func checkV2Wire(spec map[string]any, version string) error {
	raw, err := json.Marshal(fixtureLayout())
	if err != nil {
		return err
	}
	var layout map[string]any
	if err := json.Unmarshal(raw, &layout); err != nil {
		return err
	}
	if err := checkWireProjection(layout, spec["layout"], "layout"); err != nil {
		return err
	}

	query := map[string]any{"spec": map[string]any{}}
	queryOptions := map[string]any{}
	fieldDefaults := map[string]any{}
	viz := map[string]any{"spec": map[string]any{
		"fieldConfig": map[string]any{"defaults": fieldDefaults, "overrides": []any{}},
	}}
	if version != "v2alpha1" {
		query["kind"] = "DataQuery"
		viz["kind"] = "VizConfig"
	}
	data := map[string]any{
		"queryOptions":    queryOptions,
		"transformations": []any{},
		"queries": []any{map[string]any{
			"kind": "PanelQuery",
			"spec": map[string]any{"refId": "A", "hidden": false, "query": query},
		}},
	}
	panel := map[string]any{
		"kind": "Panel",
		"spec": map[string]any{
			"id":    1,
			"links": []any{},
			"data": map[string]any{
				"kind": "QueryGroup",
				"spec": data,
			},
			"vizConfig": viz,
		},
	}
	return checkWireProjection(map[string]any{
		"elements":     map[string]any{"panel-1": panel},
		"links":        []any{},
		"timeSettings": map[string]any{},
	}, spec, "spec")
}

func parseV2(spec map[string]any, version string) (content, error) {
	if err := checkV2Wire(spec, version); err != nil {
		return content{}, err
	}
	var dashboard dashv2.DashboardSpec
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(spec, &dashboard); err != nil {
		return content{}, err
	}
	panel := dashboard.Elements["panel-1"].PanelKind
	if len(dashboard.Elements) != 1 || panel == nil {
		return content{}, fmt.Errorf("want panel-1 as the sole Panel element")
	}
	queries := panel.Spec.Data.Spec.Queries
	if len(queries) != 1 {
		return content{}, fmt.Errorf("want one panel query, got %d", len(queries))
	}
	query := queries[0].Spec.Query
	expr, _ := query.Spec["expr"].(string)
	got := content{
		Title: dashboard.Title, Panel: panel.Spec.Title, Query: expr,
		Viz: panel.Spec.VizConfig.Group, DatasourceType: query.Group,
	}
	if query.Datasource != nil {
		got.DatasourceUID = ptr.Deref(query.Datasource.Name, "")
	}
	return got, nil
}

func parseV2Alpha1(spec map[string]any) (content, error) {
	if err := checkV2Wire(spec, "v2alpha1"); err != nil {
		return content{}, err
	}
	var dashboard dashv2alpha1.DashboardSpec
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(spec, &dashboard); err != nil {
		return content{}, err
	}
	panel := dashboard.Elements["panel-1"].PanelKind
	if len(dashboard.Elements) != 1 || panel == nil {
		return content{}, fmt.Errorf("want panel-1 as the sole Panel element")
	}
	queries := panel.Spec.Data.Spec.Queries
	if len(queries) != 1 {
		return content{}, fmt.Errorf("want one panel query, got %d", len(queries))
	}
	query := queries[0].Spec
	expr, _ := query.Query.Spec["expr"].(string)
	got := content{
		Title: dashboard.Title, Panel: panel.Spec.Title, Query: expr,
		Viz: panel.Spec.VizConfig.Kind, DatasourceType: query.Query.Kind,
	}
	if query.Datasource != nil {
		got.DatasourceUID = ptr.Deref(query.Datasource.Uid, "")
		if dsType := query.Datasource.Type; dsType != nil && *dsType != got.DatasourceType {
			return content{}, fmt.Errorf("datasource type %q disagrees with query kind %q", *dsType, got.DatasourceType)
		}
	}
	return got, nil
}

func resource(h *apis.K8sTestHelper, gvr schema.GroupVersionResource) dynamic.ResourceInterface {
	return h.GetResourceClient(apis.ResourceClientArgs{User: h.Org1.Admin, GVR: gvr}).Resource
}
