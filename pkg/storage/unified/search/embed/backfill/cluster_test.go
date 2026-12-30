package backfill

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
)

func TestClusterBackfillReopensStaleJobAtStorageRevision(t *testing.T) {
	f := setupClusterBackfillTest(t)
	f.storage.latestRV = 200
	f.seedFolders(makeFolderListItem("", "cluster-object", 150))
	f.vec.jobs = []vector.BackfillJob{{
		ID: 1, Model: "test-model", Resource: "folders", StoppingRV: 100, ContentVersion: 1,
		IsComplete: true, LastSeenKey: encodeCursor("folders", "tok-stale"), LastError: "old error",
	}}

	f.run(t, backfillIteration{upserts: 1, completedJobs: []int64{1}})

	assert.Equal(t, []reopenCall{{Model: "test-model", Resource: "folders", Version: 2, StoppingRV: 200}}, f.vec.reopenCalls)
	assert.Empty(t, f.vec.jobs[0].LastSeenKey)
	assert.Empty(t, f.vec.jobs[0].LastError)
	assert.Equal(t, 2, f.vec.jobs[0].ContentVersion)
	assert.Equal(t, int64(150), f.vec.upserts[0][0].ResourceVersion)
}

func TestClusterBackfillJobSelectionAndScope(t *testing.T) {
	for _, tc := range []struct {
		name      string
		partition string
		revision  int
		want      backfillIteration
	}{
		{name: "catch-all skips cluster collection", revision: 2, want: backfillIteration{completedJobs: []int64{1}}},
		{name: "older job waits for reopen", partition: "folders", revision: 1},
		{name: "newer job waits for matching manifest", partition: "folders", revision: 3},
		{name: "matching job writes only cluster objects", partition: "folders", revision: 2, want: backfillIteration{upserts: 1, completedJobs: []int64{1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupClusterBackfillTest(t)
			f.seedFolders(
				makeFolderListItem("", "cluster-object", 50),
				makeFolderListItem("stacks-1", "tenant-object", 60),
			)
			f.vec.jobs = []vector.BackfillJob{{
				ID: 1, Model: "test-model", Resource: tc.partition, StoppingRV: 100, ContentVersion: tc.revision,
			}}

			f.run(t, tc.want)

			assert.Empty(t, f.vec.reopenCalls)
			if tc.want.upserts == 0 {
				assert.Empty(t, f.storage.listCalls)
				return
			}
			assert.Equal(t, []resource.NamespacedResource{{Group: "folder.grafana.app", Resource: "folders"}}, f.storage.listKeys)
			require.Len(t, f.vec.replaceCalls, 1)
			assert.Equal(t, resource.ClusterNamespace, f.vec.replaceCalls[0].Namespace)
			require.Len(t, f.vec.upserts[0], 1)
			row := f.vec.upserts[0][0]
			assert.Equal(t, resource.ClusterNamespace, row.Namespace)
			assert.Equal(t, "cluster-object", row.UID)
			assert.Equal(t, "title: cluster-object-title", row.Content)
			assert.Equal(t, tc.revision, row.ContentVersion)
		})
	}
}

func setupClusterBackfillTest(t *testing.T) *enrollmentBackfillTest {
	t.Helper()
	const collection = "folder.grafana.app/folders"
	f := setupEnrollmentBackfillTest(t, []string{collection}, nil)
	manifest := folderManifest(2, app.ManifestVersionKindEmbedField{Name: "title", Path: "spec.title"})
	manifest.Versions[0].Kinds[0].Scope = "Cluster"
	f.configs.Reload([]*app.ManifestData{manifest})
	f.vec.collections = map[string]vector.Collection{
		collection: {Group: "folder.grafana.app", Resource: "folders", PartitionKey: "folders", Scope: vector.ScopeCluster},
	}
	return f
}
