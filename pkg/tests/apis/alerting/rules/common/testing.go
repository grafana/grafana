package common

import (
	"testing"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v0alpha1"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	rulesapi "github.com/grafana/grafana/pkg/registry/apps/alerting/rules"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	grafanaapiserver "github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/rules/legacy"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	legacyalerting "github.com/grafana/grafana/pkg/tests/api/alerting"
	"github.com/grafana/grafana/pkg/tests/apiserver"
)

// ToK8sNoDataState converts a legacy NoDataState into its k8s enum equivalent for
// use in test expectations. The legacy and k8s enums differ (e.g. legacy "OK" vs
// k8s "Ok"), so a raw cast produces a value the OpenAPI schema validator rejects.
func ToK8sNoDataState(state ngmodels.NoDataState) v0alpha1.AlertRuleNoDataState {
	s, err := legacy.ConvertToK8sNoDataState(state)
	if err != nil {
		panic(err)
	}
	return v0alpha1.AlertRuleNoDataState(s)
}

// ToK8sExecErrState converts a legacy ExecutionErrorState into its k8s enum
// equivalent for use in test expectations. See ToK8sNoDataState for why.
func ToK8sExecErrState(state ngmodels.ExecutionErrorState) v0alpha1.AlertRuleExecErrState {
	s, err := legacy.ConvertToK8sExecErrState(state)
	if err != nil {
		panic(err)
	}
	return v0alpha1.AlertRuleExecErrState(s)
}

// Environment provides the common fixtures for isolated alerting rule tests.
type Environment struct {
	*apiserver.Environment
	Org1 apiserver.OrgUsers
}

func NewEnvironment(t *testing.T, opts apiserver.Options) *Environment {
	t.Helper()
	opts.FeatureFlags = append(opts.FeatureFlags, featuremgmt.FlagAppPlatformGrpcClientAuth)
	configure := opts.Configure
	opts.Configure = func(cfg *setting.Cfg) {
		cfg.UnifiedAlerting.Enabled = new(true)
		cfg.UnifiedAlerting.ExecuteAlerts = false
		if configure != nil {
			configure(cfg)
		}
	}
	register := opts.Register
	opts.Register = func(env *apiserver.Environment) {
		env.RegisterFolders()
		app, err := rulesapi.RegisterAppInstaller(env.Cfg, env.HTTPServer.AlertNG, env.ResourceClient,
			env.DualWriter, grafanaapiserver.ProvideClientGenerator(env.RestConfigProvider))
		require.NoError(t, err)
		env.Registrar.RegisterAppInstaller(app)
		if register != nil {
			register(env)
		}
	}
	env := apiserver.New(t, opts)
	users := env.CreateOrgUsers(t, apiserver.OrgUsersArgs{GrafanaAdmin: true})
	alertmanager := env.HTTPServer.AlertNG.MultiOrgAlertmanager
	require.NoError(t, alertmanager.LoadAndSyncAlertmanagersForOrgs(env.Context(t.Context())))
	return &Environment{Environment: env, Org1: users}
}

func (e *Environment) LegacyClient(t *testing.T, caller apiserver.User) legacyalerting.LegacyApiClient {
	t.Helper()
	client, baseURL := e.HTTPClient(t, caller)
	return legacyalerting.NewAlertingLegacyAPIClientWithHTTPClient(baseURL, client)
}

func (e *Environment) CreateUser(t *testing.T, name string, role org.RoleType, grants []resourcepermissions.SetResourcePermissionCommand) apiserver.User {
	t.Helper()
	caller := e.Environment.CreateUser(t, &user.CreateUserCommand{
		Login: name, Name: name, Email: name + "@example.com", Password: user.Password(name),
		OrgID: e.Org1.OrgID, DefaultOrgRole: string(role),
	})
	e.SetPermissions(t, caller, grants)
	return caller
}

func (e *Environment) RecordingRuleClient(t *testing.T, caller apiserver.User) *apiserver.TypedClient[v0alpha1.RecordingRule, v0alpha1.RecordingRuleList] {
	t.Helper()
	return &apiserver.TypedClient[v0alpha1.RecordingRule, v0alpha1.RecordingRuleList]{
		Client: e.GetResourceClient(t, apiserver.ResourceClientArgs{User: caller, GVR: v0alpha1.RecordingRuleKind().GroupVersionResource()}),
	}
}

func (e *Environment) AlertRuleClient(t *testing.T, caller apiserver.User) *apiserver.TypedClient[v0alpha1.AlertRule, v0alpha1.AlertRuleList] {
	t.Helper()
	return &apiserver.TypedClient[v0alpha1.AlertRule, v0alpha1.AlertRuleList]{
		Client: e.GetResourceClient(t, apiserver.ResourceClientArgs{User: caller, GVR: v0alpha1.AlertRuleKind().GroupVersionResource()}),
	}
}

func (e *Environment) RuleSequenceClient(t *testing.T, caller apiserver.User) *apiserver.TypedClient[v0alpha1.RuleSequence, v0alpha1.RuleSequenceList] {
	t.Helper()
	return &apiserver.TypedClient[v0alpha1.RuleSequence, v0alpha1.RuleSequenceList]{
		Client: e.GetResourceClient(t, apiserver.ResourceClientArgs{User: caller, GVR: v0alpha1.RuleSequenceKind().GroupVersionResource()}),
	}
}

func (e *Environment) CreatePrometheusDatasource(t *testing.T) string {
	t.Helper()
	// Conversion needs a persisted datasource. Its HTTP create response also
	// reads plugin metadata, which requires the plugin loader to be running.
	ds, err := e.HTTPServer.DataSourcesService.AddDataSource(e.Context(t.Context()), &datasources.AddDataSourceCommand{
		OrgID: e.Org1.OrgID, UserID: e.Org1.Admin.Identity.UserID,
		Name: "Test Prometheus", Type: "prometheus", Access: datasources.DS_ACCESS_PROXY,
	})
	require.NoError(t, err)
	return ds.UID
}

func (e *Environment) CreateTestFolder(t *testing.T, folderUID string) {
	t.Helper()
	client := e.GetResourceClient(t, apiserver.ResourceClientArgs{User: e.Org1.Admin, GVR: folders.FolderKind().GroupVersionResource()})
	folder, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&folders.Folder{
		ObjectMeta: v1.ObjectMeta{Name: folderUID, Namespace: e.Org1.Admin.Identity.Namespace},
		Spec:       folders.FolderSpec{Title: "Test Folder"},
	})
	require.NoError(t, err)
	_, err = client.Create(t.Context(), &unstructured.Unstructured{Object: folder}, v1.CreateOptions{})
	require.NoError(t, err)
}
