package migrate

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

type fakeTakeoverMarker struct {
	calls [][]resources.ResourceIdentifier
	err   error
}

func (f *fakeTakeoverMarker) MarkForTakeover(_ context.Context, _ *provisioning.Repository, ids []resources.ResourceIdentifier) error {
	f.calls = append(f.calls, ids)
	return f.err
}

func TestMigrationWorker_MarksResourcesOnBranchMigration(t *testing.T) {
	folder := resources.ResourceIdentifier{Name: "folder-1", Group: resources.FolderKind.Group, Kind: resources.FolderKind.Kind}

	// run migrates one dashboard and one folder and returns the marker calls.
	run := func(t *testing.T, target provisioning.SyncTargetType, skipDeletion bool, markErr error) (*fakeTakeoverMarker, error) {
		marker := &fakeTakeoverMarker{err: markErr}
		exportWorker := jobs.NewMockWorker(t)
		syncWorker := jobs.NewMockWorker(t)
		nc := NewMockNamespaceCleaner(t)
		pr := jobs.NewMockJobProgressRecorder(t)
		repo := repository.NewMockRepository(t)

		repo.On("Config").Return(&provisioning.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: "test-repo", Namespace: "test-ns"},
			Spec: provisioning.RepositorySpec{
				Type: provisioning.GitRepositoryType,
				Git:  &provisioning.GitRepositoryConfig{Branch: "main"},
				Sync: provisioning.SyncOptions{Target: target},
			},
		})
		pr.On("SetMessage", mock.Anything, mock.Anything).Return().Maybe()
		pr.On("StrictMaxErrors", 1).Return()
		pr.On("Record", mock.Anything, mock.Anything).Return().Maybe()
		pr.On("WarningSummaries").Return(nil).Maybe()
		pr.On("ResetResults", false).Return().Maybe()
		pr.On("RestoreWarnings", mock.Anything).Return().Maybe()

		exportWorker.On("Process", mock.Anything, repo, mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
			recorder := args.Get(3).(jobs.JobProgressRecorder)
			ctx := args.Get(0).(context.Context)
			recorder.Record(ctx, jobs.NewGVKResult("dash-1", dashboardGVK).WithAction(repository.FileActionCreated).Build())
			recorder.Record(ctx, jobs.NewGVKResult("folder-1", resources.FolderKind).WithAction(repository.FileActionCreated).Build())
		}).Return(nil)
		nc.On("CleanResources", mock.Anything, "test-ns", mock.Anything, pr).Return(nil).Maybe()
		nc.On("Clean", mock.Anything, "test-ns", pr).Return(nil).Maybe()
		syncWorker.On("Process", mock.Anything, repo, mock.Anything, pr).Return(nil).Maybe()

		migrator := NewMigrationWorker(nc, marker, exportWorker, syncWorker)
		err := migrator.migrate(t.Context(), repo, provisioning.Job{Spec: provisioning.JobSpec{
			Migrate: &provisioning.MigrateJobOptions{Branch: "feature-x", SkipResourceDeletion: skipDeletion},
		}}, pr)
		return marker, err
	}

	t.Run("marks the exported folders, not the other resources", func(t *testing.T) {
		marker, err := run(t, provisioning.SyncTargetTypeFolder, false, nil)
		require.NoError(t, err)
		require.Equal(t, [][]resources.ResourceIdentifier{{folder}}, marker.calls)
	})

	t.Run("marks the exported folders of a folderless repository", func(t *testing.T) {
		marker, err := run(t, provisioning.SyncTargetTypeFolderless, false, nil)
		require.NoError(t, err)
		require.Equal(t, [][]resources.ResourceIdentifier{{folder}}, marker.calls)
	})

	t.Run("marks every exported resource when the resources stay on the instance", func(t *testing.T) {
		marker, err := run(t, provisioning.SyncTargetTypeFolder, true, nil)
		require.NoError(t, err)
		dash := resources.ResourceIdentifier{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"}
		require.Equal(t, [][]resources.ResourceIdentifier{{dash, folder}}, marker.calls)
	})

	t.Run("stops when marking fails", func(t *testing.T) {
		_, err := run(t, provisioning.SyncTargetTypeFolder, false, errors.New("boom"))
		require.ErrorContains(t, err, "mark resources for takeover: boom")
	})
}
