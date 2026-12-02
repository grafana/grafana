package folders

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/grafana/authlib/authz"
	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/dbproxy/sqldriver"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/federated"
	"github.com/grafana/grafana/pkg/storage/unified/migrations/contract"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

// WithLibraryPanelCount wires the tenant's effective storage settings and SQL session. Neither
// a multi-tenant server's own config nor an absent SQL count identifies the authoritative store.
func WithLibraryPanelCount(db legacysql.LegacyDatabaseProvider, cfg func(context.Context) (*setting.Cfg, error), store resourcepb.ResourceStoreClient) APIServiceOption {
	return func(b *FolderAPIBuilder) { b.panelCount = &panelCounts{db, cfg, store} }
}

type panelCounts struct {
	db    legacysql.LegacyDatabaseProvider
	cfg   func(context.Context) (*setting.Cfg, error)
	store resourcepb.ResourceStoreClient
}

type panelReadMode struct {
	helper *legacysql.LegacyDatabaseHelper
	cfg    func(context.Context) (*setting.Cfg, error)
}

func (s panelReadMode) ReadFromUnified(ctx context.Context, gr schema.GroupResource) (bool, error) {
	// Read the migration log first: a migrated tenant doesn't need a settings-service
	// round trip. On a miss, fetch its config outside the database session.
	var mode contract.StorageMode
	err := s.helper.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
		var err error
		mode, err = federated.NewFolderSessionStatusReader(sess, s.helper, nil).GetStorageMode(ctx, gr)
		return err
	})
	if err != nil || mode == contract.StorageModeUnified {
		return mode == contract.StorageModeUnified, err
	}
	cfg, err := s.cfg(ctx)
	if err != nil {
		return false, err
	}
	if cfg == nil {
		return false, errors.New("tenant library panel storage config unavailable")
	}
	mode, err = dualwrite.NewConfigBasedMigrationStatusReader(cfg).GetStorageMode(ctx, gr)
	return mode == contract.StorageModeUnified, err
}

func (p *panelCounts) count(ctx context.Context, folder string) (int64, error) {
	ns, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return 0, err
	}
	ctx = identity.WithServiceIdentityForSingleNamespaceContext(ctx, ns.Value)
	ctx = sqldriver.WithQueryName(ctx, "folder.cascade.library_panels.count")
	helper, err := p.db(ctx)
	if err != nil {
		return 0, err
	}
	legacy := func() (int64, error) {
		var n int64
		err := helper.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
			var err error
			n, err = sess.Table(helper.Table("library_element")).Where("org_id = ? AND folder_uid = ?", ns.OrgID, folder).Count()
			return err
		})
		return n, err
	}
	unified := func() (int64, error) { return countUnifiedPanels(ctx, p.store, ns.Value, folder) }
	type backend struct{ count func() (int64, error) }
	selector := dualwrite.NewSelector(panelReadMode{helper, p.cfg}, dashv0.LibraryPanelResourceInfo.GroupResource(), &backend{legacy}, &backend{unified})
	owner, err := selector.Resolve(ctx)
	if err != nil {
		return 0, err
	}
	n, err := owner.count()
	if err != nil || n != 0 {
		return n, err
	}
	// Listing unified storage can span multiple pages. An empty result for a store
	// that lost ownership during the read is not permission to release the folder.
	current, err := selector.Resolve(ctx)
	if err != nil {
		return 0, err
	}
	if current != owner {
		return 0, errors.New("library panel storage changed during verification")
	}
	return 0, nil
}

func countUnifiedPanels(ctx context.Context, store resourcepb.ResourceStoreClient, namespace, folder string) (int64, error) {
	// A field selector can be served by the lagging search index. Page the store itself
	// before declaring a folder empty; keys-only pages do not load panel specs.
	req := &resourcepb.ListRequest{KeysOnly: true, Limit: 500, Options: &resourcepb.ListOptions{Key: &resourcepb.ResourceKey{Namespace: namespace, Group: dashv0.GROUP, Resource: dashv0.LIBRARY_PANEL_RESOURCE}}}
	var n int64
	for {
		page, err := store.List(ctx, req)
		if err != nil {
			return 0, err
		}
		if page == nil {
			return 0, errors.New("missing library panel list response")
		}
		for _, item := range page.Items {
			ns, name, parent := item.GetNamespace(), item.GetName(), item.GetFolder()
			if name == "" && len(item.GetValue()) > 0 {
				// Storage servers predating keys-only lists return the full object instead.
				var obj metav1.PartialObjectMetadata
				if err := json.Unmarshal(item.Value, &obj); err != nil {
					return 0, err
				}
				ns, name, parent = obj.Namespace, obj.Name, obj.Annotations[utils.AnnoKeyFolder]
			}
			if name == "" || ns != namespace {
				return 0, errors.New("unexpected library panel list item")
			}
			if parent == folder {
				n++
			}
		}
		if page.NextPageToken == "" {
			return n, nil
		}
		if page.NextPageToken == req.NextPageToken {
			return 0, errors.New("library panel list did not advance")
		}
		req.NextPageToken = page.NextPageToken
	}
}

type subLibraryPanelCount struct {
	getter rest.Getter
	counts *panelCounts
}

func (*subLibraryPanelCount) New() runtime.Object               { return &folders.DescendantCounts{} }
func (*subLibraryPanelCount) Destroy()                          {}
func (*subLibraryPanelCount) ConnectMethods() []string          { return []string{"GET"} }
func (*subLibraryPanelCount) ProducesMIMETypes(string) []string { return nil }
func (*subLibraryPanelCount) ProducesObject(string) interface{} { return &folders.DescendantCounts{} }
func (*subLibraryPanelCount) NewConnectOptions() (runtime.Object, bool, string) {
	return nil, false, ""
}
func (r *subLibraryPanelCount) Connect(ctx context.Context, name string, _ runtime.Object, responder rest.Responder) (http.Handler, error) {
	gr := folders.FolderResourceInfo.GroupResource()
	if !identity.IsServiceIdentity(ctx) {
		info, ok := types.AuthInfoFrom(ctx)
		if !ok || info.GetIdentityType() != types.TypeAccessPolicy || !authz.CheckServicePermissions(info, gr.Group, gr.Resource, "get").Allowed {
			return nil, apierrors.NewForbidden(gr, name, errors.New("authoritative panel counts require an authorized internal service"))
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		obj, err := r.getter.Get(ctx, name, &metav1.GetOptions{})
		if err != nil {
			responder.Error(err)
			return
		}
		f, ok := obj.(*folders.Folder)
		if !ok || f.DeletionTimestamp == nil {
			responder.Error(apierrors.NewBadRequest("folder is not terminating"))
			return
		}
		n, err := r.counts.count(ctx, name)
		if err != nil {
			logging.FromContext(ctx).Error("Failed to verify library panel count", "folder", name, "err", err)
			responder.Error(apierrors.NewServiceUnavailable("cannot verify authoritative library panel count"))
			return
		}
		responder.Object(http.StatusOK, &folders.DescendantCounts{Counts: []folders.ResourceStats{{Group: dashv0.GROUP, Resource: dashv0.LIBRARY_PANEL_RESOURCE, Count: n}}})
	}), nil
}
