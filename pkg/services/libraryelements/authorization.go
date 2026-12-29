package libraryelements

import (
	"context"
	"errors"

	authlib "github.com/grafana/authlib/types"

	dashboardV0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
)

// CheckLibraryPanelAccess checks the requester against a panel and its stored parent.
// The folder must come from trusted resource metadata, never from a client-supplied hint.
func CheckLibraryPanelAccess(ctx context.Context, client authlib.AccessClient, requester identity.Requester, namespace, verb, uid, folderUID string) (bool, error) {
	if client == nil {
		return false, errors.New("library panel authorization is not configured")
	}
	if folderUID == "" {
		folderUID = accesscontrol.GeneralFolderUID
	}
	gvr := dashboardV0.LibraryPanelResourceInfo.GroupVersionResource()
	result, err := client.Check(ctx, requester, authlib.CheckRequest{
		Group:     gvr.Group,
		Resource:  gvr.Resource,
		Namespace: namespace,
		Verb:      verb,
		Name:      uid,
	}, folderUID)
	return err == nil && result.Allowed, err
}

func (l *LibraryElementService) checkLibraryPanelAccess(ctx context.Context, requester identity.Requester, verb, uid, folderUID string) (bool, error) {
	return CheckLibraryPanelAccess(ctx, l.accessClient, requester, request.GetNamespaceMapper(l.Cfg)(requester.GetOrgID()), verb, uid, folderUID)
}
