package cascadedelete

import (
	"context"
	"errors"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	dashboardsearch "github.com/grafana/grafana/pkg/services/dashboards/service/search"
	"github.com/grafana/grafana/pkg/services/libraryelements/model"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

var panelMigration = map[schema.GroupResource]string{libraryPanelGVR.GroupResource(): "librarypanels migration"}

type libraryPanels struct {
	provider                   legacysql.LegacyDatabaseProvider
	cfg                        *setting.Cfg
	search                     resourcepb.ResourceIndexClient
	unified                    ChildDeleter
	folders                    FolderGetter
	listTimeout, deleteTimeout time.Duration
}

func NewLibraryPanelHandler(provider legacysql.LegacyDatabaseProvider, cfg *setting.Cfg, search resourcepb.ResourceIndexClient, clients *DynamicClients, listTimeout, deleteTimeout time.Duration) KindHandler {
	h := &libraryPanels{provider: provider, cfg: cfg, search: search, unified: clients, folders: clients, listTimeout: listTimeout, deleteTimeout: deleteTimeout}
	return KindHandler{Kind: ChildLibraryPanel, Lister: h, Deleter: h}
}

func panelContext(ctx context.Context, timeout time.Duration, name string) (context.Context, context.CancelFunc) {
	ctx = sqldriver.WithQueryName(ctx, "folder.cascade.library_panels."+name)
	if timeout > 0 {
		return context.WithTimeout(ctx, timeout)
	}
	return ctx, func() {}
}

func (h *libraryPanels) resolve(ctx context.Context) (*legacysql.LegacyDatabaseHelper, contract.StorageMode, error) {
	if h.provider == nil {
		return nil, 0, errors.New("tenant legacy database required to resolve library panel storage")
	}
	db, err := h.provider(ctx)
	// If the stack was removed, only unified resources can remain. An unavailable stack is not empty.
	if errors.Is(err, legacysql.ErrNamespaceDeleted) {
		return nil, contract.StorageModeUnified, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var mode contract.StorageMode
	err = db.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
		reader := migrations.NewSessionStatusReader(sess, db, h.cfg, panelMigration)
		var err error
		mode, err = reader.GetStorageMode(ctx, libraryPanelGVR.GroupResource())
		return err
	})
	return db, mode, err
}

// folder_id predates folder_uid. A panel moved on older Grafana versions can still carry its previous folder_uid.
// Include candidates under either key, but never delete on contradictory membership.
const panelScope = "org_id = ? AND kind = ? AND (folder_uid = ? OR (folder_id <> 0 AND folder_id = ?))"

type legacyPanel struct {
	ID        int64  `xorm:"id"`
	UID       string `xorm:"uid"`
	FolderID  int64  `xorm:"folder_id"`
	FolderUID string `xorm:"folder_uid"`
	Version   int64  `xorm:"version"`
}

func (p legacyPanel) checkParent(folder string, id int64) error {
	// panelScope already matched at least one key. A missing numeric ID on either side is not a contradiction.
	if (p.FolderID != 0 && id != 0 && p.FolderID != id) || (p.FolderUID != "" && p.FolderUID != folder) {
		return fmt.Errorf("library panel %q has conflicting legacy folder identifiers; repair folder_uid before deleting", p.UID)
	}
	return nil
}

func (h *libraryPanels) folderID(ctx context.Context, ns, folder string) (int64, error) {
	f, err := h.folders.Get(ctx, ns, folder)
	if err != nil {
		return 0, err
	}
	meta, err := utils.MetaAccessor(f)
	if err != nil {
		return 0, err
	}
	return meta.GetDeprecatedInternalID(), nil // nolint:staticcheck
}

func (h *libraryPanels) ListChildren(ctx context.Context, ns, folder string, kind ChildKind, offset, limit int64) ([]Child, int64, error) {
	ctx, _, org, err := tenantContext(ctx, ns)
	if err != nil {
		return nil, 0, err
	}
	ctx, cancel := panelContext(ctx, h.listTimeout, "list")
	defer cancel()
	db, mode, err := h.resolve(ctx)
	if err != nil {
		return nil, 0, err
	}
	if mode == contract.StorageModeUnified {
		return NewSearchChildLister(h.search).ListChildren(ctx, ns, folder, kind, offset, limit)
	}
	id, err := h.folderID(ctx, ns, folder)
	if err != nil {
		return nil, 0, err
	}
	var rows []legacyPanel
	var total int64
	err = db.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
		var err error
		total, err = sess.Table(db.Table("library_element")).Where(panelScope, org, model.PanelElement, folder, id).Asc("id").Limit(int(limit), int(offset)).FindAndCount(&rows)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	children := make([]Child, 0, len(rows))
	for _, row := range rows {
		if err := row.checkParent(folder, id); err != nil {
			return nil, 0, err
		}
		children = append(children, Child{Kind: kind, Name: row.UID})
	}
	return children, total, nil
}

func (h *libraryPanels) Delete(ctx context.Context, ns, folder string, child Child) (DeleteOutcome, error) {
	ctx, _, org, err := tenantContext(ctx, ns)
	if err != nil {
		return 0, err
	}
	ctx, cancel := panelContext(ctx, h.deleteTimeout, "delete")
	defer cancel()
	db, mode, err := h.resolve(ctx)
	if err != nil {
		return 0, err
	}
	if mode == contract.StorageModeUnified {
		return h.unified.Delete(ctx, ns, folder, child)
	}
	id, err := h.folderID(ctx, ns, folder)
	if err != nil {
		return 0, err
	}
	table := db.Table("library_element")
	var panels []legacyPanel
	err = db.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
		return sess.Table(table).Where(panelScope+" AND uid = ?", org, model.PanelElement, folder, id, child.Name).Find(&panels)
	})
	if err != nil {
		return 0, err
	}
	if len(panels) == 0 {
		return DeleteOutcomeGone, nil
	}
	p := panels[0]
	if err := p.checkParent(folder, id); err != nil {
		return 0, err
	}
	if err := h.checkReferences(ctx, ns, child.Name); err != nil {
		return 0, err
	}
	if mode == contract.StorageModeDualWrite {
		// Keep the discoverable (legacy) row until the mirror is gone so a partial failure can be retried.
		outcome, err := h.unified.Delete(ctx, ns, folder, child)
		if err != nil {
			return 0, err
		}
		if outcome == DeleteOutcomePending || outcome == DeleteOutcomeTerminating {
			return DeleteOutcomePending, nil
		}
	}
	var deleted int64
	err = db.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
		var err error
		deleted, err = sess.Table(table).Where("org_id = ? AND kind = ? AND id = ? AND uid = ? AND version = ? AND folder_id = ? AND COALESCE(folder_uid, '') = ?",
			org, model.PanelElement, p.ID, p.UID, p.Version, p.FolderID, p.FolderUID).Delete(&legacyPanel{})
		return err
	})
	if err != nil {
		return 0, err
	}
	if deleted == 0 {
		return DeleteOutcomeGone, nil
	}
	return DeleteOutcomeDeleted, nil
}

func (h *libraryPanels) checkReferences(ctx context.Context, namespace, uid string) error {
	req := dashboardsearch.LibraryPanelDashboardsRequest(uid, 1)
	req.Options.Key = &resourcepb.ResourceKey{Namespace: namespace, Group: dashboardGVR.Group, Resource: dashboardGVR.Resource}
	req.Fields = []string{resource.SEARCH_FIELD_NAME}
	resp, err := h.search.Search(ctx, req)
	if err != nil {
		return resource.StatusErrorFromGRPC(err)
	}
	if resp == nil {
		return errors.New("empty dashboard reference search response")
	}
	if resp.TotalHits > 0 {
		return model.ErrLibraryElementHasConnections
	}
	return nil
}
