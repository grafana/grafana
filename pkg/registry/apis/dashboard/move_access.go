package dashboard

import (
	"context"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"

	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/folder"
)

// Access checks resolve root-folder permissions only for "general"; an empty folder skips inheritance.
func toAuthzFolderUID(uid string) string {
	if uid == folder.RootFolderUID {
		return folder.GeneralFolderUID
	}
	return uid
}

type dashboardTier int

const (
	dashboardTierNone dashboardTier = iota
	dashboardTierViewer
	dashboardTierEditor
	dashboardTierAdmin
)

var dashboardTierProbes = []struct {
	suffix string
	verb   string
}{
	{"get", utils.VerbGet},
	{"update", utils.VerbUpdate},
	{"delete", utils.VerbDelete},
	{"setperms", utils.VerbSetPermissions},
}

func resolveDashboardTier(allowed map[string]bool) dashboardTier {
	switch {
	case allowed["setperms"]:
		return dashboardTierAdmin
	case allowed["update"] || allowed["delete"]:
		return dashboardTierEditor
	case allowed["get"]:
		return dashboardTierViewer
	default:
		return dashboardTierNone
	}
}

var errMoveAccessEscalation = errors.New("cannot move a dashboard to a folder where you have higher permissions")

// checkMoveAccess refuses a folder change that raises the user's tier on the dashboard.
func (b *DashboardsAPIBuilder) checkMoveAccess(ctx context.Context, namespace, name, oldFolderUID, newFolderUID string) error {
	if b.accessClient == nil {
		return apierrors.NewForbidden(dashv1.DashboardResourceInfo.GroupResource(), name, errors.New("access control is not configured"))
	}

	user, err := identity.GetRequester(ctx)
	if err != nil {
		return err
	}

	const (
		newFolderPrefix = "newFolder-"
		oldFolderPrefix = "oldFolder-"
	)

	// For each verb, check the access for the dashboard in both the new folder and the current folder.
	gvr := dashv1.DashboardResourceInfo.GroupVersionResource()
	now := time.Now()
	checks := make([]authlib.BatchCheckItem, 0, 2*len(dashboardTierProbes))
	for _, p := range dashboardTierProbes {
		checks = append(checks,
			authlib.BatchCheckItem{
				CorrelationID:      newFolderPrefix + p.suffix,
				Verb:               p.verb,
				Group:              gvr.Group,
				Resource:           gvr.Resource,
				Name:               name,
				Folder:             newFolderUID,
				FreshnessTimestamp: now,
			},
			authlib.BatchCheckItem{
				CorrelationID:      oldFolderPrefix + p.suffix,
				Verb:               p.verb,
				Group:              gvr.Group,
				Resource:           gvr.Resource,
				Name:               name,
				Folder:             oldFolderUID,
				FreshnessTimestamp: now,
			},
		)
	}

	resp, err := b.accessClient.BatchCheck(ctx, user, authlib.BatchCheckRequest{
		Namespace: namespace,
		Checks:    checks,
	})
	if err != nil {
		return moveAccessCheckError(ctx, namespace, name, err)
	}

	// Collect which verbs the user holds in each folder.
	newAllowed := make(map[string]bool, len(dashboardTierProbes))
	oldAllowed := make(map[string]bool, len(dashboardTierProbes))
	for _, p := range dashboardTierProbes {
		nf, nfOK := resp.Results[newFolderPrefix+p.suffix]
		of, ofOK := resp.Results[oldFolderPrefix+p.suffix]
		if !nfOK || !ofOK {
			return fmt.Errorf("access escalation check returned no result for verb %q", p.verb)
		}
		if nf.Error != nil {
			return moveAccessCheckError(ctx, namespace, name, nf.Error)
		}
		if of.Error != nil {
			return moveAccessCheckError(ctx, namespace, name, of.Error)
		}
		newAllowed[p.suffix] = nf.Allowed
		oldAllowed[p.suffix] = of.Allowed
	}

	if resolveDashboardTier(newAllowed) > resolveDashboardTier(oldAllowed) {
		return apierrors.NewForbidden(dashv1.DashboardResourceInfo.GroupResource(), name, errMoveAccessEscalation)
	}
	return nil
}

// The apiserver sends an error's text to the client, so the access client's message stays in the log.
func moveAccessCheckError(ctx context.Context, namespace, name string, err error) error {
	logging.FromContext(ctx).Error("dashboard move access check failed",
		"namespace", namespace, "dashboard", name, "err", err)
	return apierrors.NewInternalError(errors.New("dashboard move access could not be checked"))
}
