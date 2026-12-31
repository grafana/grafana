package folder

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationFolderCreateWithHiddenAncestors(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	if !db.IsTestDbSQLite() {
		t.Skip("test only on sqlite for now")
	}

	helper := newFolderEnvironment(t, apiserver.Options{}).withSecondOrg(t)
	ctx := t.Context()
	maxDepth := helper.Cfg.MaxNestedFolderDepth
	require.Greater(t, maxDepth, 1)

	makeFolder := func(name, parent string) *unstructured.Unstructured {
		obj := &unstructured.Unstructured{Object: map[string]any{
			"spec": map[string]any{"title": name},
		}}
		obj.SetName(name)
		obj.SetAnnotations(map[string]string{utils.AnnoKeyFolder: parent})
		return obj
	}

	adminClient := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.OrgB.Admin, GVR: gvr})

	parents := make([]string, 0, maxDepth+1)
	parent := ""
	for depth := 0; depth <= maxDepth; depth++ {
		name := fmt.Sprintf("depth-%d", depth)
		created, err := adminClient.Create(ctx, makeFolder(name, parent), metav1.CreateOptions{})
		require.NoError(t, err)
		parent = created.GetName()
		parents = append(parents, parent)
	}

	for _, tc := range []struct {
		name         string
		parentIndex  int
		wantDepthErr bool
	}{
		{name: "at-limit", parentIndex: maxDepth - 1},
		{name: "over-limit", parentIndex: maxDepth, wantDepthErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := parents[tc.parentIndex]
			restricted := helper.createUser(t, tc.name, helper.OrgB.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
				{
					Actions:           []string{"folders:read", "folders:create"},
					Resource:          "folders",
					ResourceAttribute: "uid",
					ResourceID:        parent,
				},
			})
			restrictedClient := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: restricted, GVR: gvr})
			_, err := restrictedClient.Get(ctx, parent, metav1.GetOptions{})
			require.NoError(t, err, "the immediate parent must be readable")
			for _, ancestor := range parents[:tc.parentIndex] {
				_, err := restrictedClient.Get(ctx, ancestor, metav1.GetOptions{})
				require.Truef(t, apierrors.IsForbidden(err), "ancestor %s must be unreadable: %v", ancestor, err)
			}

			for _, account := range []struct {
				name   string
				client dynamic.ResourceInterface
			}{
				{name: "admin", client: adminClient},
				{name: "restricted", client: restrictedClient},
			} {
				for _, dryRun := range []bool{true, false} {
					t.Run(fmt.Sprintf("%s/dryRun=%t", account.name, dryRun), func(t *testing.T) {
						name := tc.name + "-" + account.name
						options := metav1.CreateOptions{}
						if dryRun {
							options.DryRun = []string{metav1.DryRunAll}
						}
						_, err := account.client.Create(ctx, makeFolder(name, parent), options)
						if tc.wantDepthErr {
							var statusErr *apierrors.StatusError
							require.ErrorAs(t, err, &statusErr)
							require.Equal(t, int32(http.StatusBadRequest), statusErr.ErrStatus.Code)
							require.NotNil(t, statusErr.ErrStatus.Details)
							require.Equal(t, "folder.maximum-depth-reached", string(statusErr.ErrStatus.Details.UID))
						} else {
							require.NoError(t, err)
						}

						stored, err := adminClient.Get(ctx, name, metav1.GetOptions{})
						if dryRun || tc.wantDepthErr {
							require.Truef(t, apierrors.IsNotFound(err), "rejected or dry-run create must not persist: %v", err)
						} else {
							require.NoError(t, err)
							require.Equal(t, parent, stored.GetAnnotations()[utils.AnnoKeyFolder])
						}
					})
				}
			}
		})
	}

	for _, ancestor := range parents {
		_, err := adminClient.Get(ctx, ancestor, metav1.GetOptions{})
		require.NoError(t, err, "all ancestors must remain present")
	}
}

func TestIntegrationFolderCreateWithHiddenK6Ancestor(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	if !db.IsTestDbSQLite() {
		t.Skip("test only on sqlite for now")
	}

	helper := newFolderEnvironment(t, apiserver.Options{}).withSecondOrg(t)
	ctx := t.Context()
	serviceAccountClient := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User:      helper.createAdminServiceAccount(t, helper.OrgB.Admin),
		Namespace: helper.OrgB.Admin.Identity.Namespace,
		GVR:       gvr,
	})
	makeFolder := func(name, parent string) *unstructured.Unstructured {
		obj := &unstructured.Unstructured{Object: map[string]any{
			"spec": map[string]any{"title": name},
		}}
		obj.SetName(name)
		obj.SetAnnotations(map[string]string{utils.AnnoKeyFolder: parent})
		return obj
	}

	parent := ""
	for _, name := range []string{accesscontrol.K6FolderUID, "k6-a", "k6-b"} {
		_, err := serviceAccountClient.Create(ctx, makeFolder(name, parent), metav1.CreateOptions{})
		require.NoError(t, err)
		parent = name
	}

	restricted := helper.createUser(t, "hidden-k6", helper.OrgB.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		{
			Actions:           []string{"folders:read", "folders:create"},
			Resource:          "folders",
			ResourceAttribute: "uid",
			ResourceID:        parent,
		},
	})
	restrictedClient := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: restricted, GVR: gvr})
	_, err := restrictedClient.Get(ctx, parent, metav1.GetOptions{})
	require.NoError(t, err, "the immediate parent must be readable")
	for _, ancestor := range []string{accesscontrol.K6FolderUID, "k6-a"} {
		_, err := restrictedClient.Get(ctx, ancestor, metav1.GetOptions{})
		require.Truef(t, apierrors.IsForbidden(err), "ancestor %s must be unreadable: %v", ancestor, err)
	}

	for _, dryRun := range []bool{true, false} {
		t.Run(fmt.Sprintf("dryRun=%t", dryRun), func(t *testing.T) {
			options := metav1.CreateOptions{}
			if dryRun {
				options.DryRun = []string{metav1.DryRunAll}
			}
			_, err := restrictedClient.Create(ctx, makeFolder("k6-child", parent), options)
			var statusErr *apierrors.StatusError
			require.ErrorAs(t, err, &statusErr)
			require.Equal(t, int32(http.StatusBadRequest), statusErr.ErrStatus.Code)
			require.NotNil(t, statusErr.ErrStatus.Details)
			require.Equal(t, "folder.cannot-be-created-in-k6", string(statusErr.ErrStatus.Details.UID))

			_, err = serviceAccountClient.Get(ctx, "k6-child", metav1.GetOptions{})
			require.Truef(t, apierrors.IsNotFound(err), "rejected create must not persist: %v", err)
		})
	}

	_, err = serviceAccountClient.Create(ctx, makeFolder("k6-child", parent), metav1.CreateOptions{})
	require.NoError(t, err, "the service account must retain its exemption for the same create")
}
