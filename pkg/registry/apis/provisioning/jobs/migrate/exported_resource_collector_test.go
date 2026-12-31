package migrate

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

var dashboardGVK = schema.GroupVersionKind{Group: "dashboard.grafana.app", Version: "v1", Kind: "Dashboard"}

func TestExportedResourceCollector(t *testing.T) {
	ctx := t.Context()

	t.Run("captures successfully exported resources", func(t *testing.T) {
		// Build each result once and use it for both the expectation and the call:
		// the result carries a construction timestamp, so a freshly rebuilt copy
		// would not compare equal.
		dash1 := jobs.NewGVKResult("dash-1", dashboardGVK).
			WithAction(repository.FileActionCreated).Build()
		dash2 := jobs.NewGVKResult("dash-2", dashboardGVK).
			WithAction(repository.FileActionCreated).Build()

		inner := jobs.NewMockJobProgressRecorder(t)
		inner.EXPECT().Record(ctx, dash1)
		inner.EXPECT().Record(ctx, dash2)

		collector := newExportedResourceCollector(inner)

		collector.Record(ctx, dash1)
		collector.Record(ctx, dash2)

		allowlist := collector.ExportedResources()
		require.NotNil(t, allowlist)
		assert.True(t, allowlist.Contains(resources.ResourceIdentifier{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"}))
		assert.True(t, allowlist.Contains(resources.ResourceIdentifier{Name: "dash-2", Group: "dashboard.grafana.app", Kind: "Dashboard"}))
		assert.False(t, allowlist.Contains(resources.ResourceIdentifier{Name: "dash-3", Group: "dashboard.grafana.app", Kind: "Dashboard"}))
	})

	t.Run("lists every exported resource in a stable order", func(t *testing.T) {
		folder := jobs.NewGVKResult("folder-1", resources.FolderKind).
			WithAction(repository.FileActionCreated).Build()
		dash := jobs.NewGVKResult("dash-1", dashboardGVK).
			WithAction(repository.FileActionCreated).Build()

		inner := jobs.NewMockJobProgressRecorder(t)
		inner.EXPECT().Record(ctx, folder)
		inner.EXPECT().Record(ctx, dash)

		collector := newExportedResourceCollector(inner)

		collector.Record(ctx, folder)
		collector.Record(ctx, dash)

		require.Equal(t, []resources.ResourceIdentifier{
			{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"},
			{Name: "folder-1", Group: resources.FolderKind.Group, Kind: resources.FolderKind.Kind},
		}, collector.ResourcesToMark())
	})

	t.Run("lists the exported folders in a stable order", func(t *testing.T) {
		dash := jobs.NewGVKResult("dash-1", dashboardGVK).
			WithAction(repository.FileActionCreated).Build()
		folderB := jobs.NewGVKResult("folder-b", resources.FolderKind).
			WithAction(repository.FileActionCreated).Build()
		folderA := jobs.NewGVKResult("folder-a", resources.FolderKind).
			WithAction(repository.FileActionCreated).Build()

		inner := jobs.NewMockJobProgressRecorder(t)
		inner.EXPECT().Record(ctx, dash)
		inner.EXPECT().Record(ctx, folderA)
		inner.EXPECT().Record(ctx, folderB)

		collector := newExportedResourceCollector(inner)

		collector.Record(ctx, dash)
		collector.Record(ctx, folderB)
		collector.Record(ctx, folderA)

		require.Equal(t, []resources.ResourceIdentifier{
			{Name: "folder-a", Group: resources.FolderKind.Group, Kind: resources.FolderKind.Kind},
			{Name: "folder-b", Group: resources.FolderKind.Group, Kind: resources.FolderKind.Kind},
		}, collector.FoldersToMark())
	})

	t.Run("ignores failed exports", func(t *testing.T) {
		dash1 := jobs.NewGVKResult("dash-1", dashboardGVK).
			WithAction(repository.FileActionIgnored).
			WithError(assert.AnError).Build()

		inner := jobs.NewMockJobProgressRecorder(t)
		inner.EXPECT().Record(ctx, dash1)

		collector := newExportedResourceCollector(inner)

		collector.Record(ctx, dash1)

		allowlist := collector.ExportedResources()
		assert.False(t, allowlist.Contains(resources.ResourceIdentifier{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"}))
	})

	t.Run("ignores ignored resources", func(t *testing.T) {
		dash1 := jobs.NewGVKResult("dash-1", dashboardGVK).
			WithAction(repository.FileActionIgnored).Build()

		inner := jobs.NewMockJobProgressRecorder(t)
		inner.EXPECT().Record(ctx, dash1)

		collector := newExportedResourceCollector(inner)

		collector.Record(ctx, dash1)

		allowlist := collector.ExportedResources()
		assert.False(t, allowlist.Contains(resources.ResourceIdentifier{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"}))
	})

	t.Run("marks resources that the repository already holds without allowlisting them", func(t *testing.T) {
		existingFolder := jobs.NewGVKResult("folder-1", resources.FolderKind).
			WithAction(repository.FileActionIgnored).WithReason(provisioning.ReasonAlreadyInRepository).Build()
		existingDash := jobs.NewGVKResult("dash-1", dashboardGVK).
			WithAction(repository.FileActionIgnored).WithReason(provisioning.ReasonAlreadyInRepository).Build()
		createdDash := jobs.NewGVKResult("dash-2", dashboardGVK).
			WithAction(repository.FileActionCreated).Build()
		managedDash := jobs.NewGVKResult("dash-3", dashboardGVK).
			WithAction(repository.FileActionIgnored).Build()

		inner := jobs.NewMockJobProgressRecorder(t)
		inner.EXPECT().Record(ctx, existingFolder)
		inner.EXPECT().Record(ctx, existingDash)
		inner.EXPECT().Record(ctx, createdDash)
		inner.EXPECT().Record(ctx, managedDash)

		collector := newExportedResourceCollector(inner)

		collector.Record(ctx, existingFolder)
		collector.Record(ctx, existingDash)
		collector.Record(ctx, createdDash)
		collector.Record(ctx, managedDash)

		require.Equal(t, []resources.ResourceIdentifier{
			{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"},
			{Name: "dash-2", Group: "dashboard.grafana.app", Kind: "Dashboard"},
			{Name: "folder-1", Group: resources.FolderKind.Group, Kind: resources.FolderKind.Kind},
		}, collector.ResourcesToMark())
		require.Equal(t, []resources.ResourceIdentifier{
			{Name: "folder-1", Group: resources.FolderKind.Group, Kind: resources.FolderKind.Kind},
		}, collector.FoldersToMark())

		allowlist := collector.ExportedResources()
		assert.True(t, allowlist.Contains(resources.ResourceIdentifier{Name: "dash-2", Group: "dashboard.grafana.app", Kind: "Dashboard"}))
		assert.False(t, allowlist.Contains(resources.ResourceIdentifier{Name: "dash-1", Group: "dashboard.grafana.app", Kind: "Dashboard"}))
		assert.False(t, allowlist.Contains(resources.ResourceIdentifier{Name: "folder-1", Group: resources.FolderKind.Group, Kind: resources.FolderKind.Kind}))
		require.Len(t, collector.ExportedNonFolderResources(), 1, "only the exported resource is deleted")
	})

	t.Run("ignores results without a name", func(t *testing.T) {
		noName := jobs.NewResourceResult().
			WithAction(repository.FileActionCreated).Build()

		inner := jobs.NewMockJobProgressRecorder(t)
		inner.EXPECT().Record(ctx, noName)

		collector := newExportedResourceCollector(inner)

		collector.Record(ctx, noName)

		allowlist := collector.ExportedResources()
		assert.False(t, allowlist.Contains(resources.ResourceIdentifier{Name: "", Group: "", Kind: ""}))
	})
}
