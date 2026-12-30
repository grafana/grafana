package config

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	model "github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v0alpha1"
	folderv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apiserver/rest"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	unified "github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/rules/common"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationOrgDeletionCleansRulesAndConfigInTargetOrg(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	helper := common.NewEnvironment(t, apiserver.Options{
		Register: (*apiserver.Environment).RegisterDashboardAPI,
		Configure: func(cfg *setting.Cfg) {
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				"alertrules.rules.alerting.grafana.app": {DualWriterMode: rest.Mode4},
			}
		},
	})
	target, err := helper.Organizations.CreateWithMember(helper.Context(t.Context()), &org.CreateOrgCommand{
		Name: "OrgB", UserID: helper.Org1.Admin.Identity.UserID,
	})
	require.NoError(t, err)
	orgB := helper.CreateOrgUsers(t, apiserver.OrgUsersArgs{OrgID: target.ID})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	mainClient, err := model.NewConfigClientFromGenerator(helper.ClientRegistry(helper.Org1.Admin))
	require.NoError(t, err)
	helper.HTTPServer.AlertNG.SyncExternalRulerForOrg(helper.Context(ctx), helper.Org1.OrgID)
	seedSingleton(t, ctx, mainClient)
	targetNamespace := orgB.Admin.Identity.GetNamespace()
	targetClient, err := model.NewConfigClientFromGenerator(helper.ClientRegistry(orgB.Admin))
	require.NoError(t, err)
	helper.HTTPServer.AlertNG.SyncExternalRulerForOrg(helper.Context(ctx), orgB.OrgID)
	require.Eventually(t, func() bool {
		_, err := targetClient.Get(ctx, resource.Identifier{Namespace: targetNamespace, Name: model.ConfigSingletonName})
		return err == nil
	}, 30*time.Second, 200*time.Millisecond, "sync worker did not seed the target org Config")
	serviceCtx := identity.WithServiceIdentityContext(helper.Context(ctx), orgB.OrgID)
	key := &resourcepb.ResourceKey{Namespace: targetNamespace, Group: configGVR.Group, Resource: configGVR.Resource, Name: model.ConfigSingletonName}
	_, err = helper.ResourceClient.Read(serviceCtx, &resourcepb.ReadRequest{Key: key})
	require.NoError(t, err)

	// Use identical rule names in both orgs to detect cross-tenant deletion.
	for _, orgUsers := range []apiserver.OrgUsers{helper.Org1, orgB} {
		namespace := orgUsers.Admin.Identity.GetNamespace()
		folderClient := &apiserver.TypedClient[folderv1.Folder, folderv1.FolderList]{
			Client: helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: orgUsers.Admin, GVR: folderv1.FolderKind().GroupVersionResource()}),
		}
		_, err := folderClient.Create(ctx, &folderv1.Folder{
			ObjectMeta: metav1.ObjectMeta{Name: "rule-folder", Namespace: namespace},
			Spec:       folderv1.FolderSpec{Title: "Rule folder"},
		}, metav1.CreateOptions{})
		require.NoError(t, err)
		ruleClient := &apiserver.TypedClient[model.AlertRule, model.AlertRuleList]{
			Client: helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: orgUsers.Admin, GVR: model.AlertRuleKind().GroupVersionResource()}),
		}
		base := ngmodels.RuleGen.With(ngmodels.RuleMuts.WithIntervalMatching(10 * time.Second)).Generate()
		_, err = ruleClient.Create(ctx, &model.AlertRule{
			ObjectMeta: metav1.ObjectMeta{
				Name: "org-rule", Namespace: namespace,
				Annotations: map[string]string{model.FolderAnnotationKey: "rule-folder"},
			},
			Spec: model.AlertRuleSpec{
				Title: "Org rule", NoDataState: "NoData", ExecErrState: "Error",
				Trigger: model.AlertRuleIntervalTrigger{Interval: "10s"},
				Expressions: model.AlertRuleExpressionMap{"A": {
					QueryType: new(base.Data[0].QueryType), DatasourceUID: new(model.AlertRuleDatasourceUID(base.Data[0].DatasourceUID)),
					Model: base.Data[0].Model, Source: new(true),
					RelativeTimeRange: &model.AlertRuleRelativeTimeRange{From: "5m", To: "0s"},
				}},
			},
		}, metav1.CreateOptions{})
		require.NoError(t, err)
	}
	ruleKey := &resourcepb.ResourceKey{Namespace: targetNamespace, Group: model.APIGroup, Resource: "alertrules", Name: "org-rule"}
	_, err = helper.ResourceClient.Read(serviceCtx, &resourcepb.ReadRequest{Key: ruleKey})
	require.NoError(t, err)

	response := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User:   helper.Org1.Admin,
		Method: http.MethodDelete,
		Path:   fmt.Sprintf("/api/orgs/%d", orgB.OrgID),
	}, &struct{}{})
	require.Equal(t, http.StatusOK, response.Response.StatusCode, string(response.Body))

	// The server admin remains in org 1, so this also exercises the service
	// identity's tenant switch through the real org deletion and API handlers.
	_, err = mainClient.Get(ctx, singletonID)
	require.NoError(t, err, "deleting another org must preserve org 1's Config")
	_, err = helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.Org1.Admin, GVR: model.AlertRuleKind().GroupVersionResource()}).Get(ctx, "org-rule", metav1.GetOptions{})
	require.NoError(t, err, "deleting another org must preserve org 1's rules")
	_, err = helper.ResourceClient.Read(serviceCtx, &resourcepb.ReadRequest{Key: ruleKey})
	require.Error(t, err, "org deletion must remove alert rules from unified storage")
	ruleResult := unified.AsErrorResult(err)
	require.NotNil(t, ruleResult)
	require.Equal(t, int32(http.StatusNotFound), ruleResult.Code)
	_, err = helper.ResourceClient.Read(serviceCtx, &resourcepb.ReadRequest{Key: key})
	require.Error(t, err)
	result := unified.AsErrorResult(err)
	require.NotNil(t, result)
	require.Equal(t, int32(http.StatusNotFound), result.Code)
}
