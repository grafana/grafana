package dashboard

import (
	"context"
	"errors"
	"net/http"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/authlib/authz"
	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/libraryelements/model"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/util/errhttp"
)

type folderPanelOwner struct {
	installed libraryPanelStorage
	unified   libraryPanelStorage
}

// A server installed with a single store keeps serving it until restart. Only the
// dual writer follows migration status on each request.
func (p *folderPanelOwner) writes(ctx context.Context, dual dualwrite.Service) (legacy, unified bool, err error) {
	if p == nil {
		return false, false, errors.New("library panel storage unavailable")
	}
	if _, ok := p.installed.(*LibraryPanelStore); ok {
		return true, false, nil
	}
	if p.installed == p.unified {
		return false, true, nil
	}
	status, err := dual.Status(ctx, dashv0.LibraryPanelResourceInfo.GroupResource())
	if err != nil {
		return false, false, err
	}
	return !status.ReadUnified, true, nil
}

func (b *DashboardsAPIBuilder) folderPanelCleanupRoute() builder.APIRouteHandler {
	param := func(name string) *spec3.Parameter {
		return &spec3.Parameter{ParameterProps: spec3.ParameterProps{Name: name, In: "query", Required: true, Schema: spec.StringProperty()}}
	}
	operation := spec3.OperationProps{
		OperationId: "cleanupTerminatingFolderLibraryPanels",
		Description: "Reconcile library panels for a terminating folder. Folder controller only.",
		Parameters:  []*spec3.Parameter{param("folder"), param("uid")},
		Responses: &spec3.Responses{ResponsesProps: spec3.ResponsesProps{StatusCodeResponses: map[int]*spec3.Response{
			http.StatusNoContent: {ResponseProps: spec3.ResponseProps{Description: "Panel cleanup completed"}},
		}}},
	}
	return builder.APIRouteHandler{Path: "folderpanelcleanups", Spec: &spec3.PathProps{Post: &spec3.Operation{OperationProps: operation}}, Handler: func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		ctx := r.Context()
		if err := b.cleanupFolderPanels(ctx, r.URL.Query().Get("folder"), r.URL.Query().Get("uid")); err != nil {
			if _, ok := err.(apierrors.APIStatus); !ok {
				logging.FromContext(ctx).Error("Folder panel cleanup failed", "err", err)
				err = apierrors.NewServiceUnavailable("library panel cleanup failed")
			}
			errhttp.Write(ctx, err, w)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}}
}

func (b *DashboardsAPIBuilder) cleanupFolderPanels(ctx context.Context, name, uid string) error {
	ns, err := request.NamespaceInfoFrom(ctx, true)
	if err != nil {
		return apierrors.NewBadRequest(err.Error())
	}
	info, ok := types.AuthInfoFrom(ctx)
	if !ok || info.GetIdentityType() != types.TypeAccessPolicy || !types.NamespaceMatches(info.GetNamespace(), ns.Value) ||
		b.namespacer(ns.OrgID) != ns.Value || !authz.CheckServicePermissions(info, dashv0.GROUP, "folderpanelcleanups", "create").Allowed {
		return apierrors.NewForbidden(dashv0.LibraryPanelResourceInfo.GroupResource(), name, errors.New("tenant controller permission required"))
	}
	if name == "" || uid == "" {
		return apierrors.NewBadRequest("folder name and UID required")
	}
	ctx, svc := identity.WithServiceIdentityForSingleNamespace(ctx, ns.Value)
	f, err := b.folderClientProvider.GetOrCreateHandler(ns.Value).Get(ctx, name, ns.OrgID, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if string(f.GetUID()) != uid || f.GetNamespace() != ns.Value || f.GetDeletionTimestamp() == nil || !slices.Contains(f.GetFinalizers(), folders.CascadeDeleteFinalizer) {
		return apierrors.NewConflict(folders.FolderResourceInfo.GroupResource(), name, errors.New("folder is not pending cascade deletion"))
	}
	legacy, unified, err := b.panelOwner.writes(ctx, b.dualWriter)
	if err != nil {
		return err
	}
	if legacy {
		marked := folder.WithUncheckedDeleteAuthorized(ctx, ns.OrgID, svc, []string{name}, true)
		if err := b.libraryPanels.DeleteLibraryElementsInFolderUnchecked(marked, ns.OrgID, svc, name); err != nil {
			if errors.Is(err, model.ErrFolderHasConnectedLibraryElements) {
				return apierrors.NewConflict(folders.FolderResourceInfo.GroupResource(), name, err)
			}
			return err
		}
	}
	if !unified {
		return nil
	}
	return b.cleanupUnifiedPanels(ctx, ns.Value, name)
}

// Mode 1 mirrors ordinary deletes in the background. Reconcile unified storage independently
// so a retry can finish even after the authoritative SQL row has gone.
func (b *DashboardsAPIBuilder) cleanupUnifiedPanels(ctx context.Context, namespace, name string) error {
	opts := &internalversion.ListOptions{Limit: 100}
	for {
		obj, err := b.panelOwner.unified.List(ctx, opts)
		if err != nil {
			return err
		}
		list, ok := obj.(*dashv0.LibraryPanelList)
		if !ok {
			return errors.New("unexpected library panel list")
		}
		for i := range list.Items {
			p := &list.Items[i]
			if p.Annotations[utils.AnnoKeyFolder] != name {
				continue
			}
			if p.Namespace != namespace || p.ResourceVersion == "" || p.UID == "" {
				return errors.New("missing panel identity")
			}
			if err := b.validateLibraryPanelDelete(ctx, p.Name, namespace); err != nil {
				return err
			}
			_, done, err := b.panelOwner.unified.Delete(ctx, p.Name, nil, &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion}})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			if !done {
				return apierrors.NewConflict(dashv0.LibraryPanelResourceInfo.GroupResource(), p.Name, errors.New("panel deletion pending"))
			}
		}
		if list.Continue == "" {
			return nil
		}
		if list.Continue == opts.Continue {
			return errors.New("panel list did not advance")
		}
		opts.Continue = list.Continue
	}
}
