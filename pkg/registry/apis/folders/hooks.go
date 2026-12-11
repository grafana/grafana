package folders

import (
	"context"
	"errors"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/util/dryrun"

	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardpreferences"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/util"
)

// K8S docs say "Almost nobody should use this hook" about the "begin" hooks, but we do because we only need to
// propagate if unistore write is successful.  It also allows us to be a bit smarter about when to propagate, e.g.
// skipping root-level folders, skipping updates that don't change parent, etc.

func (b *FolderAPIBuilder) beginCreate(ctx context.Context, obj runtime.Object, _ *metav1.CreateOptions) (registry.FinishFunc, error) {
	log := logging.FromContext(ctx)
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		log.Error("Failed to access new folder object metadata", "error", err)
		return nil, err
	}

	if folder.IsRootFolderUID(meta.GetFolder()) {
		// Zanzana only cares about parent-child folder relationships; nothing to do if folder is at root.
		log.Info("Skipping Zanzana folder propagation for new root-level folder", "folder", meta.GetName())
		return func(ctx context.Context, success bool) {}, nil
	}

	return func(ctx context.Context, success bool) {
		if success {
			log.Info("Propagating new folder to Zanzana", "folder", meta.GetName(), "parent", meta.GetFolder())
			b.writeFolderToZanzana(ctx, meta)
		} else {
			log.Info("Got success=false in folder create hook", "folder", meta.GetName())
		}
	}, nil
}

func (b *FolderAPIBuilder) beginUpdate(ctx context.Context, obj runtime.Object, old runtime.Object, _ *metav1.UpdateOptions) (registry.FinishFunc, error) {
	log := logging.FromContext(ctx)
	updatedMeta, err := utils.MetaAccessor(obj)
	if err != nil {
		log.Error("Failed to access updated folder object metadata", "error", err)
		return nil, err
	}
	oldMeta, err := utils.MetaAccessor(old)
	if err != nil {
		log.Error("Failed to access existing folder object metadata", "error", err)
		return nil, err
	}

	if folder.ToLegacyFolderUID(updatedMeta.GetFolder()) == folder.ToLegacyFolderUID(oldMeta.GetFolder()) {
		// No change to parent folder, nothing to do.
		log.Info("Skipping Zanzana folder propagation; no change in parent", "folder", oldMeta.GetName())
		return func(ctx context.Context, success bool) {}, nil
	}

	return func(ctx context.Context, success bool) {
		if success {
			log.Info("Propagating updated folder to Zanzana", "folder", oldMeta.GetName(), "oldParent", oldMeta.GetFolder(), "newParent", updatedMeta.GetFolder())
			b.writeFolderToZanzana(ctx, updatedMeta)
		} else {
			log.Info("Got success=false in folder update hook", "folder", oldMeta.GetName())
		}
	}, nil
}

// afterDelete runs inside the delete request, which the apiserver times out at 34 s.
const afterDeleteTimeout = 5 * time.Second

func (b *FolderAPIBuilder) afterDelete(obj runtime.Object, options *metav1.DeleteOptions) {
	ctx := context.Background()
	log := logging.DefaultLogger
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		log.Error("Failed to access deleted folder object metadata", "error", err)
		return
	}

	b.deleteDashboardPreferencesAfterDelete(meta.GetNamespace(), meta.GetName(), options)

	if b.useZanzana {
		log.Info("Propagating deleted folder to Zanzana", "folder", meta.GetName(), "parent", meta.GetFolder())
		err = b.permissionStore.DeleteFolderParents(ctx, meta.GetNamespace(), meta.GetName())
		if err != nil {
			log.Warn("failed to propagate folder to zanzana", "err", err)
		}
	}

	if b.resourcePermissions != nil {
		log.Debug("deleting folder permissions", "uid", meta.GetName(), "namespace", meta.GetNamespace())
		if err := b.resourcePermissions.DeletePermissions(ctx, meta.GetNamespace(), meta.GetName()); err != nil {
			log.Error("failed to delete folder permissions", "error", err)
		}
		return
	}

	// TODO: once the feature flag kubernetesAuthzResourcePermissionApis is removed, the legacy service path below can be removed.
	if !util.IsInterfaceNil(b.folderPermissionsSvc) {
		ns, err := claims.ParseNamespace(meta.GetNamespace())
		if err != nil {
			log.Error("failed to parse namespace", "error", err)
			return
		}
		if accessErr := b.folderPermissionsSvc.DeleteResourcePermissions(ctx, ns.OrgID, meta.GetName()); accessErr != nil {
			log.Warn("failed to delete folder permission after successfully deleting folder resource", "folder", meta.GetName(), "error", accessErr)
		}
	}
}

// deleteDashboardPreferencesAfterDelete deletes the folder tier of a deleted folder. No-op for a
// dry-run delete or when no client is configured. A failure is logged, at Warn when the dashboard API
// doesn't serve dashboard preferences and at Error otherwise.
func (b *FolderAPIBuilder) deleteDashboardPreferencesAfterDelete(namespace, folderUID string, options *metav1.DeleteOptions) {
	if options != nil && dryrun.IsDryRun(options.DryRun) {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), afterDeleteTimeout)
	defer cancel()

	log := logging.DefaultLogger
	client, err := b.dashboardPreferencesClient(ctx)
	if err != nil {
		log.Error("failed to get dashboard preferences client", "namespace", namespace, "folder", folderUID, "error", err)
		return
	}
	if client == nil {
		return
	}
	switch err := dashboardpreferences.DeleteFolderPreferences(ctx, *client, namespace, folderUID, metav1.DeleteOptions{}); {
	case errors.Is(err, dashboardpreferences.ErrNotServed):
		log.Warn("failed to delete folder dashboard preferences", "namespace", namespace, "folder", folderUID, "error", err)
	case err != nil:
		log.Error("failed to delete folder dashboard preferences", "namespace", namespace, "folder", folderUID, "error", err)
	}
}

func (b *FolderAPIBuilder) writeFolderToZanzana(ctx context.Context, meta utils.GrafanaMetaAccessor) {
	err := b.permissionStore.SetFolderParent(ctx, meta.GetNamespace(), meta.GetName(), folder.ToLegacyFolderUID(meta.GetFolder()))
	if err != nil {
		logging.FromContext(ctx).Warn("failed to propagate folder to zanzana", "err", err)
	}
}
