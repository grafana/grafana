package legacy

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	ngrulesvc "github.com/grafana/grafana/pkg/services/ngalert/rules"
	"github.com/grafana/grafana/pkg/services/ngalert/tests/fakes"
	"github.com/grafana/grafana/pkg/services/user"
)

type releaseAuthz struct {
	ruleAccessControlService
	canWriteAll  bool
	canSetStatus bool
	authorized   []*ngrulesvc.GroupDelta
	authorize    func(*ngrulesvc.GroupDelta) error
}

func (a *releaseAuthz) CanWriteAllRules(context.Context, identity.Requester) (bool, error) {
	return a.canWriteAll, nil
}

func (a *releaseAuthz) CanSetProvisioningStatus(context.Context, identity.Requester) (bool, error) {
	return a.canSetStatus, nil
}

func (a *releaseAuthz) AuthorizeRuleRead(context.Context, identity.Requester, *models.AlertRule) error {
	return nil
}

func (a *releaseAuthz) AuthorizeRuleGroupWrite(_ context.Context, _ identity.Requester, delta *ngrulesvc.GroupDelta) error {
	a.authorized = append(a.authorized, delta)
	if a.authorize != nil {
		return a.authorize(delta)
	}
	return nil
}

type releaseEnv struct {
	user      *user.SignedInUser
	alerting  *models.AlertRule
	recording *models.AlertRule
	ruleStore *fakes.RuleStore
	managers  map[string]utils.ManagerProperties
	authz     *releaseAuthz
	alerts    *AlertRules
	records   *RecordingRules
}

func newReleaseEnv(t *testing.T, stored utils.ManagerProperties) *releaseEnv {
	t.Helper()
	const orgID = 1
	gen := models.RuleGen
	alerting := gen.With(gen.WithOrgID(orgID), gen.WithVersion(1)).GenerateRef()
	// Notification settings need a validator, which these tests do not exercise.
	alerting.NotificationSettings = nil
	alerting.Record = nil
	// A panel ID of 0 is not representable in the API object, so the rule would read back with no panel and no longer
	// compare as unchanged.
	if alerting.PanelID != nil && *alerting.PanelID == 0 {
		alerting.PanelID = new(int64(1))
	}
	alerting.Condition = alerting.Data[0].RefID
	recording := gen.With(gen.WithOrgID(orgID), gen.WithAllRecordingRules(), gen.WithVersion(1)).GenerateRef()
	recording.Record.From = recording.Data[0].RefID

	ruleStore := fakes.NewRuleStore(t)
	ruleStore.Rules = map[int64][]*models.AlertRule{orgID: {alerting, recording}}
	managers := map[string]utils.ManagerProperties{alerting.UID: stored, recording.UID: stored}
	provenance := fakes.NewFakeProvisioningStore()
	provenance.GetManagerPropertiesFunc = func(_ context.Context, o models.Provisionable, _ int64) (utils.ManagerProperties, error) {
		return managers[o.ResourceID()], nil
	}
	provenance.SetManagerPropertiesFunc = func(_ context.Context, o models.Provisionable, _ int64, m utils.ManagerProperties) error {
		managers[o.ResourceID()] = m
		return nil
	}
	authz := &releaseAuthz{canWriteAll: true, canSetStatus: true}
	service := &legacyRuleService{
		ruleStore:       ruleStore,
		provenanceStore: provenance,
		log:             log.New("testing"),
		authz:           authz,
		xact:            &countingTransactionManager{},
	}
	return &releaseEnv{
		user:      &user.SignedInUser{OrgID: orgID, UserUID: "editor"},
		alerting:  alerting,
		recording: recording,
		ruleStore: ruleStore,
		managers:  managers,
		authz:     authz,
		alerts:    newAlertRules(service, nsMapperForTest()),
		records:   newRecordingRules(service, nsMapperForTest()),
	}
}

// updatedRules returns the rules written by UpdateAlertRules. The fake store records them but does not apply them.
func (e *releaseEnv) updatedRules() []models.AlertRule {
	var rules []models.AlertRule
	for _, op := range e.ruleStore.RecordedOps {
		if updates, ok := op.([]models.UpdateRule); ok {
			for _, u := range updates {
				rules = append(rules, u.New)
			}
		}
	}
	return rules
}

// requestRelease turns a rule read from the API into an explicit request to make it unmanaged.
func requestRelease(obj metav1.Object) {
	annotations := obj.GetAnnotations()
	delete(annotations, utils.AnnoKeyManagerKind)
	delete(annotations, utils.AnnoKeyManagerIdentity)
	annotations[v1beta1.ProvenanceStatusAnnotationKey] = ""
	obj.SetAnnotations(annotations)
}

// omitManagement drops every management annotation, as a client that does not know them would.
func omitManagement(obj metav1.Object) {
	annotations := obj.GetAnnotations()
	delete(annotations, utils.AnnoKeyManagerKind)
	delete(annotations, utils.AnnoKeyManagerIdentity)
	delete(annotations, v1beta1.ProvenanceStatusAnnotationKey)
	obj.SetAnnotations(annotations)
}

// requireErrutil checks the error's message ID and HTTP status and returns its public message.
func requireErrutil(t *testing.T, err error, messageID string, status errutil.StatusReason) string {
	t.Helper()
	var utilErr errutil.Error
	require.ErrorAs(t, err, &utilErr)
	require.Equal(t, messageID, utilErr.MessageID)
	require.Equal(t, status.Status().HTTPStatus(), utilErr.Reason.Status().HTTPStatus())
	return utilErr.PublicMessage
}

var (
	terraformManager = utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf"}
	kubectlManager   = utils.ManagerProperties{Kind: utils.ManagerKindKubectl, Identity: "kubectl"}
)

func TestUpdateReleasesManager(t *testing.T) {
	ctx := t.Context()
	releasable := map[string]utils.ManagerProperties{
		"classic api":          models.ProvenanceToManagerProperties(models.ProvenanceAPI),
		"converted prometheus": models.ProvenanceToManagerProperties(models.ProvenanceConvertedPrometheus),
		"terraform":            terraformManager,
		"kubectl":              kubectlManager,
	}

	for name, stored := range releasable {
		t.Run("alert rule managed by "+name+" can be released", func(t *testing.T) {
			e := newReleaseEnv(t, stored)
			obj, err := e.alerts.Get(ctx, e.user, e.user.OrgID, e.alerting.UID)
			require.NoError(t, err)
			requestRelease(obj)
			obj.Spec.Title = "changed"

			updated, err := e.alerts.Update(ctx, e.user, e.user.OrgID, obj, false)
			require.NoError(t, err)

			require.Equal(t, utils.ManagerKindUnknown, e.managers[e.alerting.UID].Kind)
			writes := e.updatedRules()
			require.Len(t, writes, 1)
			require.Equal(t, "changed", writes[0].Title)
			require.Empty(t, updated.GetProvenanceStatus())
			require.NotContains(t, updated.GetAnnotations(), utils.AnnoKeyManagerKind)
		})
	}

	t.Run("recording rule can be released", func(t *testing.T) {
		e := newReleaseEnv(t, terraformManager)
		obj, err := e.records.Get(ctx, e.user, e.user.OrgID, e.recording.UID)
		require.NoError(t, err)
		requestRelease(obj)

		_, err = e.records.Update(ctx, e.user, e.user.OrgID, obj, false)
		require.NoError(t, err)
		require.Equal(t, utils.ManagerKindUnknown, e.managers[e.recording.UID].Kind)
	})

	t.Run("release with an unchanged spec is written and authorized as an update", func(t *testing.T) {
		e := newReleaseEnv(t, terraformManager)
		e.authz.canWriteAll = false
		obj, err := e.alerts.Get(ctx, e.user, e.user.OrgID, e.alerting.UID)
		require.NoError(t, err)
		requestRelease(obj)

		_, err = e.alerts.Update(ctx, e.user, e.user.OrgID, obj, false)
		require.NoError(t, err)

		require.Equal(t, utils.ManagerKindUnknown, e.managers[e.alerting.UID].Kind)
		require.Len(t, e.updatedRules(), 1)
		require.Len(t, e.authz.authorized, 2, "the empty delta and then the release are authorized")
		require.Len(t, e.authz.authorized[1].Update, 1)
		require.Equal(t, e.alerting.UID, e.authz.authorized[1].Update[0].Existing.UID)
	})

	t.Run("release with an unchanged spec is refused when the user cannot update the rule", func(t *testing.T) {
		e := newReleaseEnv(t, terraformManager)
		e.authz.canWriteAll = false
		forbidden := errutil.Forbidden("test.forbidden").Errorf("forbidden")
		e.authz.authorize = func(d *ngrulesvc.GroupDelta) error {
			if len(d.Update) > 0 {
				return forbidden
			}
			return nil
		}
		obj, err := e.alerts.Get(ctx, e.user, e.user.OrgID, e.alerting.UID)
		require.NoError(t, err)
		requestRelease(obj)

		_, err = e.alerts.Update(ctx, e.user, e.user.OrgID, obj, false)
		require.ErrorIs(t, err, forbidden)
		require.Equal(t, terraformManager, e.managers[e.alerting.UID])
	})

	t.Run("dry run does not release", func(t *testing.T) {
		e := newReleaseEnv(t, terraformManager)
		obj, err := e.alerts.Get(ctx, e.user, e.user.OrgID, e.alerting.UID)
		require.NoError(t, err)
		requestRelease(obj)

		result, err := e.alerts.Update(ctx, e.user, e.user.OrgID, obj, true)
		require.NoError(t, err)
		require.Empty(t, result.GetProvenanceStatus())
		require.Equal(t, terraformManager, e.managers[e.alerting.UID])
	})

	t.Run("release without permission to set the provisioning status is forbidden", func(t *testing.T) {
		e := newReleaseEnv(t, terraformManager)
		e.authz.canSetStatus = false
		obj, err := e.alerts.Get(ctx, e.user, e.user.OrgID, e.alerting.UID)
		require.NoError(t, err)
		requestRelease(obj)

		_, err = e.alerts.Update(ctx, e.user, e.user.OrgID, obj, false)
		requireErrutil(t, err, "alerting.notifications.invalidProvenance", errutil.StatusForbidden)
		require.Equal(t, terraformManager, e.managers[e.alerting.UID])
	})

	externallyBacked := map[string]utils.ManagerProperties{
		"file provisioning": models.ProvenanceToManagerProperties(models.ProvenanceFile),
		"repo":              {Kind: utils.ManagerKindRepo, Identity: "repo"},
	}
	for name, stored := range externallyBacked {
		t.Run("rule managed by "+name+" cannot be released", func(t *testing.T) {
			e := newReleaseEnv(t, stored)
			obj, err := e.alerts.Get(ctx, e.user, e.user.OrgID, e.alerting.UID)
			require.NoError(t, err)
			requestRelease(obj)

			_, err = e.alerts.Update(ctx, e.user, e.user.OrgID, obj, false)
			message := requireErrutil(t, err, "alerting.provenanceReleaseNotAllowed", errutil.StatusConflict)
			require.Contains(t, message, string(stored.Kind))
			require.Equal(t, stored, e.managers[e.alerting.UID])
		})
	}

	t.Run("omitting the annotations keeps the manager", func(t *testing.T) {
		e := newReleaseEnv(t, terraformManager)
		obj, err := e.alerts.Get(ctx, e.user, e.user.OrgID, e.alerting.UID)
		require.NoError(t, err)
		omitManagement(obj)
		obj.Spec.Title = "changed"

		_, err = e.alerts.Update(ctx, e.user, e.user.OrgID, obj, false)
		requireErrutil(t, err, "alerting.provenanceMismatch", errutil.StatusConflict)
		require.Equal(t, terraformManager, e.managers[e.alerting.UID])
	})

	t.Run("omitting the annotations with an unchanged spec keeps the manager", func(t *testing.T) {
		e := newReleaseEnv(t, terraformManager)
		e.authz.canWriteAll = false
		obj, err := e.alerts.Get(ctx, e.user, e.user.OrgID, e.alerting.UID)
		require.NoError(t, err)
		omitManagement(obj)

		_, err = e.alerts.Update(ctx, e.user, e.user.OrgID, obj, false)
		require.NoError(t, err)
		require.Empty(t, e.updatedRules())
		require.Equal(t, terraformManager, e.managers[e.alerting.UID])
	})

	t.Run("dropping only the provenance annotation keeps the manager", func(t *testing.T) {
		e := newReleaseEnv(t, terraformManager)
		obj, err := e.alerts.Get(ctx, e.user, e.user.OrgID, e.alerting.UID)
		require.NoError(t, err)
		annotations := obj.GetAnnotations()
		annotations[v1beta1.ProvenanceStatusAnnotationKey] = ""
		obj.SetAnnotations(annotations)
		obj.Spec.Title = "changed"

		_, err = e.alerts.Update(ctx, e.user, e.user.OrgID, obj, false)
		require.NoError(t, err)
		require.Equal(t, terraformManager, e.managers[e.alerting.UID])
	})

	t.Run("a different manager is refused with both manager kinds named", func(t *testing.T) {
		e := newReleaseEnv(t, terraformManager)
		obj, err := AlertRuleToK8s(e.alerting.OrgID, e.alerting, kubectlManager, nsMapperForTest())
		require.NoError(t, err)

		_, err = e.alerts.Update(ctx, e.user, e.user.OrgID, obj, false)
		message := requireErrutil(t, err, "alerting.provenanceMismatch", errutil.StatusConflict)
		require.Equal(t, "cannot update with provided provenance 'api' (manager 'kubectl'), needs 'api' (manager 'terraform')", message)
		require.Equal(t, terraformManager, e.managers[e.alerting.UID])
	})
}

func TestManagerReleaseRequested(t *testing.T) {
	testCases := []struct {
		name        string
		annotations map[string]string
		expected    bool
	}{
		{name: "no annotations", annotations: nil, expected: false},
		{name: "empty provenance", annotations: map[string]string{v1beta1.ProvenanceStatusAnnotationKey: ""}, expected: true},
		{name: "api provenance", annotations: map[string]string{v1beta1.ProvenanceStatusAnnotationKey: "api"}, expected: false},
		{name: "empty provenance with a manager kind", annotations: map[string]string{
			v1beta1.ProvenanceStatusAnnotationKey: "",
			utils.AnnoKeyManagerKind:              string(utils.ManagerKindTerraform),
		}, expected: false},
		{name: "empty provenance with a manager identity", annotations: map[string]string{
			v1beta1.ProvenanceStatusAnnotationKey: "",
			utils.AnnoKeyManagerIdentity:          "tf",
		}, expected: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			obj := &v1beta1.AlertRule{ObjectMeta: metav1.ObjectMeta{Annotations: tc.annotations}}
			require.Equal(t, tc.expected, managerReleaseRequested(obj))
		})
	}
}
