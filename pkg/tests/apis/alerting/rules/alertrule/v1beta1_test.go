package alertrule

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v0alpha1"
	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/folder"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	rulestore "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/rules/common"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// Both versions serve the same rules: whichever version writes a rule, the
// other reads it, and v1beta1 requires the notification settings type that
// v0alpha1 defaults.
func TestIntegrationV1beta1(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	// Legacy storage serves modes 0-3 and unified storage mode 4. The dual writer
	// in between can hand either one the object in the version of the request.
	for _, mode := range []grafanarest.DualWriterMode{grafanarest.Mode0, grafanarest.Mode2, grafanarest.Mode3, grafanarest.Mode4, grafanarest.Mode5} {
		t.Run(fmt.Sprintf("dualWriterMode=%d", mode), func(t *testing.T) {
			helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
				UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
					"alertrules.rules.alerting.grafana.app":     {DualWriterMode: mode},
					"recordingrules.rules.alerting.grafana.app": {DualWriterMode: mode},
				},
				UnifiedAlertingDisableExecuteAlerts: true,
			})
			common.CreateTestFolder(t, helper, "test-folder")
			runV1beta1Tests(t, helper, mode)
		})
	}
}

func TestIntegrationRuleUpdatePreconditions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	for _, mode := range []grafanarest.DualWriterMode{grafanarest.Mode0, grafanarest.Mode2, grafanarest.Mode4} {
		t.Run(fmt.Sprintf("dualWriterMode=%d", mode), func(t *testing.T) {
			helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
				UnifiedStorageConfig: map[string]setting.UnifiedStorageConfig{
					"alertrules.rules.alerting.grafana.app":     {DualWriterMode: mode},
					"recordingrules.rules.alerting.grafana.app": {DualWriterMode: mode},
				},
				UnifiedAlertingDisableExecuteAlerts: true,
			})
			common.CreateTestFolder(t, helper, "test-folder")
			scopedWriter := helper.CreateUser("scoped-rule-writer", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
				{
					Actions:  []string{accesscontrol.ActionAlertingRuleRead, accesscontrol.ActionAlertingRuleUpdate, folder.ActionFoldersRead},
					Resource: folder.ScopeFoldersRoot, ResourceAttribute: "uid", ResourceID: "test-folder",
				},
				{
					Actions:  []string{accesscontrol.ActionAlertingReceiversRead},
					Resource: ngmodels.ScopeReceiversRoot, ResourceAttribute: "uid", ResourceID: "*",
				},
			})

			for _, tc := range []struct {
				resource string
				body     func(*testing.T) map[string]any
				field    string
				initial  string
				changed  string
			}{
				{"alertrules", alertRuleBody, "for", "1m", "5m"},
				{"recordingrules", recordingRuleBody, "metric", "initial_metric", "changed_metric"},
			} {
				t.Run(tc.resource, func(t *testing.T) {
					for _, gv := range []schema.GroupVersion{v0alpha1.GroupVersion, v1beta1.GroupVersion} {
						t.Run(gv.Version, func(t *testing.T) {
							ctx := t.Context()
							client := versionClient{rc: helper.Org1.Admin.RESTClient(t, &gv), gv: gv}
							otherWriter := versionClient{rc: helper.Org1.Admin.RESTClient(t, &gv), gv: gv}
							resource := tc.resource
							body := tc.body(t)
							body["spec"].(map[string]any)[tc.field] = tc.initial
							created, err := client.create(ctx, resource, body)
							require.NoError(t, err)
							name := field(t, created, "metadata", "name").(string)
							t.Cleanup(func() { _ = client.delete(context.WithoutCancel(ctx), resource, name) })

							baseline, err := client.get(ctx, resource, name)
							require.NoError(t, err)
							finalRead, err := client.get(ctx, resource, name)
							require.NoError(t, err)
							v1 := field(t, baseline, "metadata", "resourceVersion")
							require.NotEmpty(t, v1)
							require.Equal(t, v1, field(t, created, "metadata", "resourceVersion"), "create must return the persisted initial version")
							require.Equal(t, v1, field(t, finalRead, "metadata", "resourceVersion"))

							competingEdit, err := otherWriter.get(ctx, resource, name)
							require.NoError(t, err)
							v2Title := field(t, competingEdit, "spec", "title").(string) + " edited by another writer"
							competingEdit["spec"].(map[string]any)["title"] = v2Title
							v2, err := otherWriter.update(ctx, resource, competingEdit)
							require.NoError(t, err)
							require.NotEqual(t, v1, field(t, v2, "metadata", "resourceVersion"))

							readAuthoritative := func() (int64, map[string]any) {
								if mode == grafanarest.Mode4 {
									storageCtx, _ := identity.WithServiceIdentity(ctx, helper.Org1.OrgID)
									rsp, err := helper.GetEnv().ResourceClient.Read(storageCtx, &resourcepb.ReadRequest{
										Key: &resourcepb.ResourceKey{Namespace: "default", Group: gv.Group, Resource: resource, Name: name},
									})
									require.NoError(t, err)
									var stored map[string]any
									require.NoError(t, json.Unmarshal(rsp.Value, &stored))
									t.Logf("authoritative unified: version=%d title=%q %s=%v", rsp.ResourceVersion, field(t, stored, "spec", "title"), tc.field, field(t, stored, "spec", tc.field))
									return rsp.ResourceVersion, stored
								}
								store := rulestore.RuleStore{SQLStore: helper.GetEnv().SQLStore}
								stored, err := store.GetAlertRuleByUID(ctx, &ngmodels.GetAlertRuleByUIDQuery{OrgID: helper.Org1.OrgID, UID: name})
								require.NoError(t, err)
								t.Logf("authoritative legacy: version=%d title=%q for=%s", stored.Version, stored.Title, stored.For)
								return stored.Version, toMap(t, stored)
							}
							versionBefore, before := readAuthoritative()
							if mode == grafanarest.Mode4 {
								require.Equal(t, v2Title, field(t, before, "spec", "title"))
							} else {
								require.Equal(t, v2Title, before["Title"])
							}

							finalRead["spec"].(map[string]any)[tc.field] = tc.changed
							staleBody, err := json.Marshal(finalRead)
							require.NoError(t, err)
							var httpStatus int
							response, updateErr := client.rc.Put().AbsPath(client.path(resource, name)...).
								Body(staleBody).Do(ctx).StatusCode(&httpStatus).Raw()
							t.Logf("stale PUT: submittedVersion=%v currentVersion=%v HTTP=%d error=%v body=%s", v1, field(t, v2, "metadata", "resourceVersion"), httpStatus, updateErr, response)
							versionAfter, after := readAuthoritative()
							assert.True(t, apierrors.IsConflict(updateErr), "expected conflict, got HTTP %d: %v", httpStatus, updateErr)
							assert.Equal(t, versionBefore, versionAfter, "a rejected stale write must not advance the authoritative version")
							assert.Equal(t, before, after, "a rejected stale write must leave the full authoritative V2 rule untouched")

							if mode == grafanarest.Mode4 {
								return
							}

							assertUnchanged := func(t *testing.T) {
								t.Helper()
								versionAfter, after := readAuthoritative()
								require.Equal(t, versionBefore, versionAfter)
								require.Equal(t, before, after)
							}

							t.Run("malformed supplied version", func(t *testing.T) {
								for _, invalid := range []string{"invalid", "0", "-1", "9223372036854775808"} {
									t.Run(invalid, func(t *testing.T) {
										body, err := client.get(ctx, resource, name)
										require.NoError(t, err)
										body["metadata"].(map[string]any)["resourceVersion"] = invalid
										body["spec"].(map[string]any)[tc.field] = tc.changed
										_, err = client.update(ctx, resource, body)
										require.True(t, apierrors.IsBadRequest(err), "%v", err)
										assertUnchanged(t)
									})
								}
							})

							t.Run("scoped writer stale no-op", func(t *testing.T) {
								writer := versionClient{rc: scopedWriter.RESTClient(t, &gv), gv: gv}
								body, err := writer.get(ctx, resource, name)
								require.NoError(t, err)
								body["metadata"].(map[string]any)["resourceVersion"] = v1
								_, err = writer.update(ctx, resource, body)
								require.True(t, apierrors.IsConflict(err), "%v", err)
								assertUnchanged(t)

								body["metadata"].(map[string]any)["resourceVersion"] = field(t, v2, "metadata", "resourceVersion")
								_, err = writer.update(ctx, resource, body)
								require.NoError(t, err)
								assertUnchanged(t)

								body["spec"].(map[string]any)[tc.field] = tc.changed
								_, err = writer.update(ctx, resource, body)
								require.NoError(t, err)
								versionAfter, after := readAuthoritative()
								require.Greater(t, versionAfter, versionBefore)
								require.NotEqual(t, before, after)
							})

							t.Run("omitted version", func(t *testing.T) {
								body, err := client.get(ctx, resource, name)
								require.NoError(t, err)
								delete(body["metadata"].(map[string]any), "resourceVersion")
								body["spec"].(map[string]any)[tc.field] = tc.initial
								_, err = client.update(ctx, resource, body)
								require.NoError(t, err)
								stored, err := client.get(ctx, resource, name)
								require.NoError(t, err)
								require.Equal(t, field(t, v2, "spec", tc.field), field(t, stored, "spec", tc.field))
							})

							t.Run("same-name replacement with same version", func(t *testing.T) {
								require.NoError(t, client.delete(ctx, resource, name))
								body := tc.body(t)
								body["metadata"].(map[string]any)["name"] = name
								_, err := client.create(ctx, resource, body)
								require.NoError(t, err)
								versionBefore, before = readAuthoritative()
								require.Equal(t, int64(1), versionBefore)
								require.Equal(t, "1", v1)
								require.NotEqual(t, field(t, finalRead, "metadata", "uid"), before["GUID"])
								_, err = client.update(ctx, resource, finalRead)
								assert.True(t, apierrors.IsConflict(err), "%v", err)
								assertUnchanged(t)
							})
						})
					}
				})
			}
		})
	}
}

type versionClient struct {
	rc *rest.RESTClient
	gv schema.GroupVersion
}

func (c versionClient) path(resource string, name ...string) []string {
	return append([]string{"apis", c.gv.Group, c.gv.Version, "namespaces", "default", resource}, name...)
}

func (c versionClient) create(ctx context.Context, resource string, obj map[string]any) (map[string]any, error) {
	obj["apiVersion"] = c.gv.String()
	body, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	raw, err := c.rc.Post().AbsPath(c.path(resource)...).Body(body).DoRaw(ctx)
	return decode(raw, err)
}

func (c versionClient) update(ctx context.Context, resource string, obj map[string]any) (map[string]any, error) {
	obj["apiVersion"] = c.gv.String()
	body, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	name := obj["metadata"].(map[string]any)["name"].(string)
	raw, err := c.rc.Put().AbsPath(c.path(resource, name)...).Body(body).DoRaw(ctx)
	return decode(raw, err)
}

func (c versionClient) updateStatus(ctx context.Context, resource string, obj map[string]any) (map[string]any, error) {
	obj["apiVersion"] = c.gv.String()
	body, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	name := obj["metadata"].(map[string]any)["name"].(string)
	raw, err := c.rc.Put().AbsPath(c.path(resource, name, "status")...).Body(body).DoRaw(ctx)
	return decode(raw, err)
}

func (c versionClient) get(ctx context.Context, resource, name string) (map[string]any, error) {
	raw, err := c.rc.Get().AbsPath(c.path(resource, name)...).DoRaw(ctx)
	return decode(raw, err)
}

func (c versionClient) list(ctx context.Context, resource string) (map[string]any, error) {
	raw, err := c.rc.Get().AbsPath(c.path(resource)...).DoRaw(ctx)
	return decode(raw, err)
}

func (c versionClient) delete(ctx context.Context, resource, name string) error {
	return c.rc.Delete().AbsPath(c.path(resource, name)...).Do(ctx).Error()
}

func decode(raw []byte, err error) (map[string]any, error) {
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, raw)
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

// readUnified reads a rule straight from unified storage, bypassing the dual writer. Modes 1-3 copy a created
// rule there in the background, so the copy can lag behind the create response. The wait matches the
// dual writer's one minute background request timeout, after which the copy can no longer arrive.
func readUnified(t *testing.T, helper *apis.K8sTestHelper, resource, name string) map[string]any {
	t.Helper()
	ctx, _ := identity.WithServiceIdentity(t.Context(), helper.Org1.OrgID)
	key := &resourcepb.ResourceKey{Namespace: "default", Group: v1beta1.GroupVersion.Group, Resource: resource, Name: name}
	var out map[string]any
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		rsp, err := helper.GetEnv().ResourceClient.Read(ctx, &resourcepb.ReadRequest{Key: key})
		require.NoError(c, err)
		require.NoError(c, json.Unmarshal(rsp.Value, &out))
	}, time.Minute, 50*time.Millisecond)
	return out
}

// seedUnified writes a copy of a rule straight into unified storage, bypassing the dual
// writer, so a test can observe whether a later write touches it.
func seedUnified(t *testing.T, helper *apis.K8sTestHelper, resource string, rule map[string]any, tolerateExisting bool) {
	t.Helper()
	ctx, _ := identity.WithServiceIdentity(t.Context(), helper.Org1.OrgID)
	name := field(t, rule, "metadata", "name").(string)
	value, err := json.Marshal(map[string]any{
		"apiVersion": rule["apiVersion"],
		"kind":       rule["kind"],
		"metadata": map[string]any{
			"name":        name,
			"namespace":   "default",
			"annotations": field(t, rule, "metadata", "annotations"),
		},
		"spec": rule["spec"],
	})
	require.NoError(t, err)
	_, err = helper.GetEnv().ResourceClient.Create(ctx, &resourcepb.CreateRequest{
		Key:   &resourcepb.ResourceKey{Namespace: "default", Group: v1beta1.GroupVersion.Group, Resource: resource, Name: name},
		Value: value,
	})
	if tolerateExisting && status.Code(err) == codes.AlreadyExists {
		return
	}
	require.NoError(t, err)
}

// ensureUnified makes sure a created rule has a copy in unified storage. Modes 1-3 create it in the
// background, and the dual writer drops a failed background create without retrying, so after a
// short wait the copy is seeded instead of waiting for one that may never come.
func ensureUnified(t *testing.T, helper *apis.K8sTestHelper, resource string, created map[string]any) {
	t.Helper()
	ctx, _ := identity.WithServiceIdentity(t.Context(), helper.Org1.OrgID)
	name := field(t, created, "metadata", "name").(string)
	key := &resourcepb.ResourceKey{Namespace: "default", Group: v1beta1.GroupVersion.Group, Resource: resource, Name: name}
	found := false
	for deadline := time.Now().Add(5 * time.Second); !found && time.Now().Before(deadline); {
		_, err := helper.GetEnv().ResourceClient.Read(ctx, &resourcepb.ReadRequest{Key: key})
		if found = err == nil; !found {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !found {
		seedUnified(t, helper, resource, created, true)
	}
}

func field(t *testing.T, obj map[string]any, path ...string) any {
	t.Helper()
	var cur any = obj
	for _, p := range path {
		m, ok := cur.(map[string]any)
		require.True(t, ok, "%v is not an object at %q", path, p)
		cur = m[p]
	}
	return cur
}

func toMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

// Named explicitly: unified storage needs a name or generateName, and legacy
// storage rejects generateName.
func objectMeta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:        name,
		Namespace:   "default",
		Annotations: map[string]string{v1beta1.FolderAnnotationKey: "test-folder"},
	}
}

// alertRuleBody is a valid AlertRule routed to the "empty" receiver, with an
// explicit notification settings type.
func alertRuleBody(t *testing.T) map[string]any {
	t.Helper()
	rule := ngmodels.RuleGen.With(
		ngmodels.RuleMuts.WithUniqueUID(),
		ngmodels.RuleMuts.WithUniqueTitle(),
		ngmodels.RuleMuts.WithIntervalMatching(10*time.Second),
	).Generate()
	return toMap(t, &v1beta1.AlertRule{
		ObjectMeta: objectMeta(rule.UID),
		Spec: v1beta1.AlertRuleSpec{
			Title: rule.Title,
			Expressions: v1beta1.AlertRuleExpressionMap{"A": {
				QueryType:         new("query"),
				DatasourceUID:     new(v1beta1.AlertRuleDatasourceUID(rule.Data[0].DatasourceUID)),
				Model:             rule.Data[0].Model,
				Source:            new(true),
				RelativeTimeRange: &v1beta1.AlertRuleRelativeTimeRange{From: "5m", To: "0s"},
			}},
			Trigger:      v1beta1.AlertRuleIntervalTrigger{Interval: v1beta1.AlertRulePromDuration(fmt.Sprintf("%ds", rule.IntervalSeconds))},
			NoDataState:  v1beta1.AlertRuleNoDataState(common.ToK8sNoDataState(rule.NoDataState)),
			ExecErrState: v1beta1.AlertRuleExecErrState(common.ToK8sExecErrState(rule.ExecErrState)),
			NotificationSettings: &v1beta1.AlertRuleNotificationSettings{SimplifiedRouting: &v1beta1.AlertRuleSimplifiedRouting{
				Type:     v1beta1.AlertRuleNotificationSettingsTypeSimplifiedRouting,
				Receiver: "empty",
			}},
		},
	})
}

func withoutNotificationSettingsType(t *testing.T, obj map[string]any) map[string]any {
	t.Helper()
	delete(field(t, obj, "spec", "notificationSettings").(map[string]any), "type")
	return obj
}

func recordingRuleBody(t *testing.T) map[string]any {
	t.Helper()
	rule := ngmodels.RuleGen.With(
		ngmodels.RuleMuts.WithUniqueUID(),
		ngmodels.RuleMuts.WithUniqueTitle(),
		ngmodels.RuleMuts.WithIntervalMatching(10*time.Second),
	).Generate()
	return toMap(t, &v1beta1.RecordingRule{
		ObjectMeta: objectMeta(rule.UID),
		Spec: v1beta1.RecordingRuleSpec{
			Title: rule.Title,
			Expressions: v1beta1.RecordingRuleExpressionMap{"A": {
				QueryType:         new("query"),
				DatasourceUID:     new(v1beta1.RecordingRuleDatasourceUID(rule.Data[0].DatasourceUID)),
				Model:             rule.Data[0].Model,
				Source:            new(true),
				RelativeTimeRange: &v1beta1.RecordingRuleRelativeTimeRange{From: "5m", To: "0s"},
			}},
			Trigger:             v1beta1.RecordingRuleIntervalTrigger{Interval: v1beta1.RecordingRulePromDuration(fmt.Sprintf("%ds", rule.IntervalSeconds))},
			Metric:              "v1beta1_recorded_metric",
			TargetDatasourceUID: v1beta1.RecordingRuleDatasourceUID(rule.Data[0].DatasourceUID),
		},
	})
}

func runV1beta1Tests(t *testing.T, helper *apis.K8sTestHelper, mode grafanarest.DualWriterMode) {
	ctx := t.Context()
	alpha := versionClient{rc: helper.Org1.Admin.RESTClient(t, &v0alpha1.GroupVersion), gv: v0alpha1.GroupVersion}
	beta := versionClient{rc: helper.Org1.Admin.RESTClient(t, &v1beta1.GroupVersion), gv: v1beta1.GroupVersion}
	const alertRules, recordingRules = "alertrules", "recordingrules"

	t.Run("a rule written as v1beta1 is read as either version", func(t *testing.T) {
		created, err := beta.create(ctx, alertRules, alertRuleBody(t))
		require.NoError(t, err)
		name := field(t, created, "metadata", "name").(string)
		t.Cleanup(func() { _ = beta.delete(context.WithoutCancel(ctx), alertRules, name) })

		require.Equal(t, v1beta1.GroupVersion.String(), created["apiVersion"])
		// The mutator ran on the v1beta1 request.
		require.Equal(t, "test-folder", field(t, created, "metadata", "labels", v1beta1.FolderLabelKey))

		for _, c := range []versionClient{alpha, beta} {
			got, err := c.get(ctx, alertRules, name)
			require.NoError(t, err, c.gv.Version)
			require.Equal(t, c.gv.String(), got["apiVersion"], c.gv.Version)
			require.Equal(t, field(t, created, "spec", "title"), field(t, got, "spec", "title"), c.gv.Version)
			require.Equal(t, "SimplifiedRouting", field(t, got, "spec", "notificationSettings", "type"), c.gv.Version)
		}
	})

	t.Run("v0alpha1 still defaults the notification settings type", func(t *testing.T) {
		created, err := alpha.create(ctx, alertRules, withoutNotificationSettingsType(t, alertRuleBody(t)))
		require.NoError(t, err)
		name := field(t, created, "metadata", "name").(string)
		t.Cleanup(func() { _ = alpha.delete(context.WithoutCancel(ctx), alertRules, name) })

		got, err := beta.get(ctx, alertRules, name)
		require.NoError(t, err)
		require.Equal(t, "SimplifiedRouting", field(t, got, "spec", "notificationSettings", "type"))
		require.Equal(t, "empty", field(t, got, "spec", "notificationSettings", "receiver"))
	})

	t.Run("v1beta1 requires the notification settings type", func(t *testing.T) {
		_, err := beta.create(ctx, alertRules, withoutNotificationSettingsType(t, alertRuleBody(t)))
		require.Error(t, err)
		require.True(t, apierrors.IsInvalid(err) || apierrors.IsBadRequest(err), "expected a client error, got %v", err)
	})

	t.Run("a rule written as v0alpha1 is updated and deleted as v1beta1", func(t *testing.T) {
		created, err := alpha.create(ctx, alertRules, alertRuleBody(t))
		require.NoError(t, err)
		name := field(t, created, "metadata", "name").(string)

		got, err := beta.get(ctx, alertRules, name)
		require.NoError(t, err)
		got["spec"].(map[string]any)["title"] = "updated as v1beta1"
		updated, err := beta.update(ctx, alertRules, got)
		require.NoError(t, err)
		require.Equal(t, "updated as v1beta1", field(t, updated, "spec", "title"))

		back, err := alpha.get(ctx, alertRules, name)
		require.NoError(t, err)
		require.Equal(t, "updated as v1beta1", field(t, back, "spec", "title"))

		require.NoError(t, beta.delete(ctx, alertRules, name))
		_, err = alpha.get(ctx, alertRules, name)
		require.True(t, apierrors.IsNotFound(err), "expected not found, got %v", err)
	})

	// Modes 1-3 keep status in legacy storage and mirror it to unified storage. Modes 4-5
	// write status to unified storage directly.
	t.Run("status written as either version is stored and mirrored", func(t *testing.T) {
		for _, tc := range []struct {
			resource string
			body     func(*testing.T) map[string]any
			status   map[string]any
		}{
			{alertRules, alertRuleBody, map[string]any{"state": "Firing", "health": "OK"}},
			{recordingRules, recordingRuleBody, map[string]any{"health": "Error", "lastError": "boom"}},
		} {
			for _, c := range []versionClient{alpha, beta} {
				t.Run(tc.resource+"/"+c.gv.Version, func(t *testing.T) {
					created, err := beta.create(ctx, tc.resource, tc.body(t))
					require.NoError(t, err)
					name := field(t, created, "metadata", "name").(string)
					t.Cleanup(func() { _ = beta.delete(context.WithoutCancel(ctx), tc.resource, name) })

					if mode >= grafanarest.Mode1 {
						// The unified copy is what gets mirrored to.
						ensureUnified(t, helper, tc.resource, created)
					}

					obj, err := c.get(ctx, tc.resource, name)
					require.NoError(t, err)
					obj["status"] = tc.status
					_, err = c.updateStatus(ctx, tc.resource, obj)
					require.NoError(t, err)

					got, err := c.get(ctx, tc.resource, name)
					require.NoError(t, err)
					require.Equal(t, tc.status, got["status"])

					if mode >= grafanarest.Mode1 {
						require.Equal(t, tc.status, readUnified(t, helper, tc.resource, name)["status"])
					}
				})
			}
		}
	})

	// Mode 0 serves from legacy only, so status must not be mirrored even if a unified
	// copy exists. The copy is seeded directly because in mode 0 the dual writer never
	// creates one.
	t.Run("status is not mirrored to unified in mode 0", func(t *testing.T) {
		if mode != grafanarest.Mode0 {
			t.Skip("only mode 0 skips the mirror")
		}
		for _, tc := range []struct {
			resource string
			body     func(*testing.T) map[string]any
			status   map[string]any
		}{
			{alertRules, alertRuleBody, map[string]any{"state": "Firing", "health": "OK"}},
			{recordingRules, recordingRuleBody, map[string]any{"health": "Error", "lastError": "boom"}},
		} {
			t.Run(tc.resource, func(t *testing.T) {
				created, err := beta.create(ctx, tc.resource, tc.body(t))
				require.NoError(t, err)
				name := field(t, created, "metadata", "name").(string)
				t.Cleanup(func() { _ = beta.delete(context.WithoutCancel(ctx), tc.resource, name) })

				seedUnified(t, helper, tc.resource, created, false)

				obj, err := beta.get(ctx, tc.resource, name)
				require.NoError(t, err)
				obj["status"] = tc.status
				_, err = beta.updateStatus(ctx, tc.resource, obj)
				require.NoError(t, err)

				got, err := beta.get(ctx, tc.resource, name)
				require.NoError(t, err)
				require.Equal(t, tc.status, got["status"], "legacy stays the source of truth")

				require.Empty(t, readUnified(t, helper, tc.resource, name)["status"])
			})
		}
	})

	t.Run("lists are served in either version", func(t *testing.T) {
		created, err := beta.create(ctx, recordingRules, recordingRuleBody(t))
		require.NoError(t, err)
		name := field(t, created, "metadata", "name").(string)
		t.Cleanup(func() { _ = beta.delete(context.WithoutCancel(ctx), recordingRules, name) })

		for _, c := range []versionClient{alpha, beta} {
			list, err := c.list(ctx, recordingRules)
			require.NoError(t, err, c.gv.Version)
			require.Equal(t, c.gv.String(), list["apiVersion"], c.gv.Version)
			items, ok := list["items"].([]any)
			require.True(t, ok, c.gv.Version)
			var found bool
			for _, item := range items {
				obj := item.(map[string]any)
				if field(t, obj, "metadata", "name") == name {
					found = true
					require.Equal(t, "v1beta1_recorded_metric", field(t, obj, "spec", "metric"), c.gv.Version)
				}
			}
			require.True(t, found, "%s list is missing %s", c.gv.Version, name)
		}
	})
}
