package groupwriter

import (
	"context"
	"errors"
	"testing"

	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/log/logtest"
	ac "github.com/grafana/grafana/pkg/services/accesscontrol"
	acfakes "github.com/grafana/grafana/pkg/services/ngalert/accesscontrol/fakes"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/prom/groupwriter/groupwritertest"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning"
	"github.com/grafana/grafana/pkg/services/ngalert/rules/legacy"
	"github.com/grafana/grafana/pkg/services/ngalert/tests/fakes"
	"github.com/grafana/grafana/pkg/services/quota"
	"github.com/grafana/grafana/pkg/services/user"
)

const (
	orgID  = int64(1)
	folder = "folder-1"
)

var convertedManager = utils.ManagerProperties{Kind: utils.ManagerKindClassicConvertedPrometheus} //nolint:staticcheck

type quotaOK struct{}

func (quotaOK) CheckQuotaReached(context.Context, quota.TargetSrv, *quota.ScopeParameters) (bool, error) {
	return false, nil
}

func setup(t *testing.T) (*Writer, *groupwritertest.Clients, *fakes.RuleStore) {
	t.Helper()
	store := fakes.NewRuleStore(t)
	groupwritertest.PersistUpdates(store)
	service := legacy.New(store, fakes.NewFakeProvisioningStore(), nil, quotaOK{}, store, 60, log.NewNopLogger(),
		&provisioning.NotificationSettingsValidatorProviderFake{}, &acfakes.FakeRuleService{HasAccessFunc: func(context.Context, identity.Requester, ac.Evaluator) (bool, error) { return true, nil }}, nil, func(int64) string { return "default" })
	clients := groupwritertest.NewClientsWithRules(service, &user.SignedInUser{OrgID: orgID})
	w := NewWriter(clients, func(int64) string { return "default" }, &acfakes.FakeRuleService{})
	return w, clients, store
}

// userContext carries the user that deleting rules is authorized for.
func userContext(t *testing.T) context.Context {
	return identity.WithRequester(t.Context(), &user.SignedInUser{OrgID: orgID})
}

func newRule(uid string, recording bool) models.AlertRule {
	muts := []models.AlertRuleMutator{
		models.RuleMuts.WithUID(uid),
		models.RuleMuts.WithNoNotificationSettings(),
		models.RuleMuts.WithPrometheusOriginalRuleDefinition("expr: up"),
	}
	if recording {
		muts = append(muts, models.RuleMuts.WithAllRecordingRules())
	}
	r := models.RuleGen.With(muts...).Generate()
	// The generator doesn't tie the condition or the recorded query to one of the rule's queries.
	if recording {
		r.Record.From = r.Data[0].RefID
	} else {
		r.Condition = r.Data[0].RefID
	}
	return r
}

func group(title string, interval int64, rules ...models.AlertRule) *models.AlertRuleGroup {
	return &models.AlertRuleGroup{Title: title, FolderUID: folder, Interval: interval, Rules: rules}
}

func stored(store *fakes.RuleStore) map[string]*models.AlertRule {
	result := map[string]*models.AlertRule{}
	for _, r := range store.Rules[orgID] {
		result[r.UID] = r
	}
	return result
}

func TestReplaceGroups(t *testing.T) {
	rec, alert := newRule("rec", true), newRule("alert", false)
	seqName := SequenceUID(orgID, folder, "g")

	t.Run("writes the rules with their group, then the sequence", func(t *testing.T) {
		w, clients, store := setup(t)
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 120, alert, rec)}, convertedManager, ""))

		require.Equal(t, []string{"create AlertRule alert", "create RecordingRule rec", "create RuleSequence " + seqName}, clients.Ops)
		rules := stored(store)
		require.Len(t, rules, 2)
		for i, uid := range []string{"alert", "rec"} {
			require.Equal(t, "g", rules[uid].RuleGroup)
			require.Equal(t, i, rules[uid].RuleGroupIndex)
			require.Equal(t, int64(120), rules[uid].IntervalSeconds)
		}
		seq := clients.Sequences[seqName]
		require.Equal(t, []v1beta1.RuleSequenceRuleRef{{Name: "rec"}}, seq.Spec.RecordingRules)
		require.Equal(t, []v1beta1.RuleSequenceRuleRef{{Name: "alert"}}, seq.Spec.AlertRules)
		require.Equal(t, v1beta1.RuleSequencePromDuration("2m"), seq.Spec.Trigger.Interval)

		t.Run("an identical re-import writes nothing", func(t *testing.T) {
			clients.Ops = nil
			require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 120, alert, rec)}, convertedManager, ""))
			require.Empty(t, clients.Ops)
		})

		t.Run("an interval change updates every rule", func(t *testing.T) {
			clients.Ops = nil
			require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 300, alert, rec)}, convertedManager, ""))
			require.Equal(t, []string{"update AlertRule alert", "update RecordingRule rec", "update RuleSequence " + seqName}, clients.Ops)
			for _, r := range stored(store) {
				require.Equal(t, int64(300), r.IntervalSeconds)
			}
		})

		t.Run("a dropped rule leaves the sequence before it is deleted", func(t *testing.T) {
			clients.Ops = nil
			require.NoError(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 300, rec)}, convertedManager, ""))
			// The remaining rule moves to the dropped rule's position.
			require.Equal(t, []string{"update RuleSequence " + seqName, "delete AlertRule alert", "update RecordingRule rec"}, clients.Ops)
			require.Empty(t, clients.Sequences[seqName].Spec.AlertRules)
			require.NotContains(t, stored(store), "alert")
		})
	})

	t.Run("stores the message with the rule versions it writes", func(t *testing.T) {
		w, clients, store := setup(t)
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, alert)}, convertedManager, "first"))
		inserts := store.GetRecordedCommands(func(cmd any) (any, bool) {
			c, ok := cmd.([]models.InsertRule)
			return c, ok
		})
		require.Len(t, inserts, 1)
		require.Equal(t, "first", inserts[0].([]models.InsertRule)[0].Message)

		clients.Ops = nil
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, alert)}, convertedManager, "unchanged"))
		require.Empty(t, clients.Ops, "a message alone doesn't change a rule")

		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 120, alert)}, convertedManager, "second"))
		updates := store.GetRecordedCommands(func(cmd any) (any, bool) {
			c, ok := cmd.([]models.UpdateRule)
			return c, ok
		})
		require.Len(t, updates, 1)
		require.Equal(t, "second", updates[0].([]models.UpdateRule)[0].Message)
	})

	t.Run("dry-runs every rule write before making it", func(t *testing.T) {
		w, clients, _ := setup(t)
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, alert, rec)}, convertedManager, ""))
		require.Equal(t, []string{"create AlertRule alert", "create RecordingRule rec"}, clients.DryRuns)

		clients.DryRuns = nil
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 120, alert, rec)}, convertedManager, ""))
		require.Equal(t, []string{"update AlertRule alert", "update RecordingRule rec"}, clients.DryRuns)
	})

	t.Run("an import that fails validation writes nothing", func(t *testing.T) {
		broken := newRule("broken", false)
		broken.Condition = "missing"

		t.Run("in the same group", func(t *testing.T) {
			w, clients, store := setup(t)
			require.NoError(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, rec, alert)}, convertedManager, ""))
			clients.Ops = nil

			require.Error(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 120, rec, broken)}, convertedManager, ""))
			require.Empty(t, clients.Ops)
			require.Contains(t, stored(store), "alert")
			require.NotContains(t, stored(store), "broken")
		})

		t.Run("in another group", func(t *testing.T) {
			w, clients, store := setup(t)
			require.Error(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, rec), group("h", 60, broken)}, convertedManager, ""))
			require.Empty(t, clients.Ops)
			require.Empty(t, stored(store))
		})
	})

	t.Run("a group that uses a UID twice is rejected", func(t *testing.T) {
		for name, second := range map[string]models.AlertRule{
			"by rules of the same kind": newRule("x", false),
			"by rules of both kinds":    newRule("x", true),
		} {
			t.Run(name, func(t *testing.T) {
				w, clients, _ := setup(t)
				err := w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("ok", 60, alert), group("g", 60, newRule("x", false), second)}, convertedManager, "")
				require.True(t, apierrors.IsBadRequest(err), "got %v", err)
				require.ErrorContains(t, err, `"x"`)
				require.Empty(t, clients.DryRuns)
				require.Empty(t, clients.Ops)
			})
		}
	})

	t.Run("a rule that changes kind is deleted and created again", func(t *testing.T) {
		w, clients, store := setup(t)
		require.NoError(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, newRule("x", true))}, convertedManager, ""))
		clients.Ops = nil

		require.NoError(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, newRule("x", false))}, convertedManager, ""))
		require.Equal(t, []string{"delete RuleSequence " + seqName, "delete RecordingRule x", "create AlertRule x"}, clients.Ops)
		require.Equal(t, models.RuleTypeAlerting, stored(store)["x"].Type())
	})

	t.Run("a rule that changes kind is checked before the old one is deleted", func(t *testing.T) {
		w, clients, store := setup(t)
		require.NoError(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, newRule("x", true))}, convertedManager, ""))
		clients.Ops = nil

		broken := newRule("x", false)
		broken.Condition = "missing"
		require.Error(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, broken)}, convertedManager, ""))
		require.Empty(t, clients.Ops)
		require.Equal(t, models.RuleTypeRecording, stored(store)["x"].Type())
	})

	t.Run("a sequence that is being deleted is a conflict", func(t *testing.T) {
		w, clients, _ := setup(t)
		g := group("g", 60, rec, alert)
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{g}, convertedManager, ""))
		now := metav1.Now()
		clients.Sequences[seqName].DeletionTimestamp = &now
		clients.Ops = nil

		t.Run("before the group is written", func(t *testing.T) {
			err := w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 120, rec, alert)}, convertedManager, "")
			require.True(t, apierrors.IsConflict(err), "got %v", err)
			require.Empty(t, clients.Ops)
		})

		t.Run("when the deletion starts while the group is written", func(t *testing.T) {
			c, err := w.clientsFor(orgID)
			require.NoError(t, err)
			err = w.reconcileSequence(t.Context(), c, orgID, g, models.ProvenanceConvertedPrometheus)
			require.True(t, apierrors.IsConflict(err), "got %v", err)
			require.Empty(t, clients.Ops)
		})
	})

	t.Run("a failure to shrink the sequence leaves the rules", func(t *testing.T) {
		w, clients, store := setup(t)
		require.NoError(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, rec, alert)}, convertedManager, ""))
		clients.FailUpdate = errors.New("boom")

		require.ErrorIs(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, rec)}, convertedManager, ""), clients.FailUpdate)
		require.Contains(t, stored(store), "alert")
	})

	t.Run("a re-import that drops a rule needs permission to delete it", func(t *testing.T) {
		errDenied := errors.New("denied")
		for name, tc := range map[string]struct {
			permissions map[string][]string
			allowed     bool
		}{
			"delete in the folder":     {map[string][]string{ac.ActionAlertingRuleDelete: {"folders:uid:" + folder}}, true},
			"delete in another folder": {map[string][]string{ac.ActionAlertingRuleDelete: {"folders:uid:other"}}, false},
			"update in the folder":     {map[string][]string{ac.ActionAlertingRuleUpdate: {"folders:uid:" + folder}}, false},
			"provisioning write":       {map[string][]string{ac.ActionAlertingProvisioningWrite: {}}, true},
			"rules provisioning write": {map[string][]string{ac.ActionAlertingRulesProvisioningWrite: {}}, true},
		} {
			t.Run(name, func(t *testing.T) {
				w, clients, _ := setup(t)
				w.authz = &acfakes.FakeRuleService{HasAccessOrErrorFunc: func(_ context.Context, _ identity.Requester, evaluator ac.Evaluator, _ func() string) error {
					if evaluator.Evaluate(tc.permissions) {
						return nil
					}
					return errDenied
				}}
				require.NoError(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, rec, alert)}, convertedManager, ""))
				clients.Ops = nil

				err := w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, rec)}, convertedManager, "")
				if tc.allowed {
					require.NoError(t, err)
					require.Contains(t, clients.Ops, "delete AlertRule alert")
					return
				}
				require.ErrorIs(t, err, errDenied)
				require.Empty(t, clients.Ops)
			})
		}
	})

	t.Run("a rule of another manager is not deleted", func(t *testing.T) {
		w, _, store := setup(t)
		require.NoError(t, w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, rec, alert)}, convertedManager, ""))

		err := w.ReplaceGroups(userContext(t), orgID, []*models.AlertRuleGroup{group("g", 60, rec)}, utils.ManagerProperties{Kind: utils.ManagerKindTerraform}, "")
		require.True(t, errors.As(err, &errutil.Error{}))
		require.Contains(t, stored(store), "alert")
	})
}

func TestDeleteGroups(t *testing.T) {
	seqName := SequenceUID(orgID, folder, "g")

	t.Run("deletes the sequence before the converted rules", func(t *testing.T) {
		w, clients, store := setup(t)
		manual := newRule("manual", false)
		manual.Metadata = models.AlertRuleMetadata{}
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, newRule("rec", true), manual)}, convertedManager, ""))
		clients.Ops = nil

		require.NoError(t, w.DeleteGroups(userContext(t), orgID, []GroupKey{{FolderUID: folder, Title: "g"}}, convertedManager))
		require.Equal(t, []string{"delete RuleSequence " + seqName, "delete RecordingRule rec"}, clients.Ops)
		require.Contains(t, stored(store), "manual")
	})

	t.Run("keeps the sequence and the rules when a rule has another manager", func(t *testing.T) {
		w, clients, store := setup(t)
		terraform := utils.ManagerProperties{Kind: utils.ManagerKindTerraform}
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, newRule("rec", true), newRule("alert", false))}, terraform, ""))
		clients.Ops = nil

		require.True(t, errors.As(w.DeleteGroups(t.Context(), orgID, []GroupKey{{FolderUID: folder, Title: "g"}}, convertedManager), &errutil.Error{}))
		require.Empty(t, clients.Ops)
		require.NotNil(t, clients.Sequences[seqName])
		require.Len(t, stored(store), 2)
	})

	t.Run("keeps the sequence and the rules when the user may not delete them", func(t *testing.T) {
		w, clients, store := setup(t)
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, newRule("rec", true))}, convertedManager, ""))
		errDenied := errors.New("denied")
		w.authz = &acfakes.FakeRuleService{HasAccessOrErrorFunc: func(context.Context, identity.Requester, ac.Evaluator, func() string) error {
			return errDenied
		}}
		clients.Ops = nil

		require.ErrorIs(t, w.DeleteGroups(userContext(t), orgID, []GroupKey{{FolderUID: folder, Title: "g"}}, convertedManager), errDenied)
		require.Empty(t, clients.Ops)
		require.Contains(t, clients.Sequences, seqName)
		require.Contains(t, stored(store), "rec")
	})

	t.Run("keeps the rules when the sequence can't be deleted", func(t *testing.T) {
		w, clients, store := setup(t)
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, newRule("rec", true))}, convertedManager, ""))
		clients.FailDelete = errors.New("boom")

		require.ErrorIs(t, w.DeleteGroups(userContext(t), orgID, []GroupKey{{FolderUID: folder, Title: "g"}}, convertedManager), clients.FailDelete)
		require.Contains(t, stored(store), "rec")
	})

	t.Run("keeps the sequence of a group whose rules aren't converted rules", func(t *testing.T) {
		w, clients, store := setup(t)
		// A group imported as editable doesn't keep the Prometheus definitions.
		editable := newRule("rec", true)
		editable.Metadata = models.AlertRuleMetadata{}
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, editable)}, utils.ManagerProperties{}, ""))
		clients.Ops = nil

		require.ErrorIs(t, w.DeleteGroups(t.Context(), orgID, []GroupKey{{FolderUID: folder, Title: "g"}}, utils.ManagerProperties{}), models.ErrAlertRuleGroupNotFound)
		require.Empty(t, clients.Ops)
		require.Contains(t, clients.Sequences, seqName)
		require.Contains(t, stored(store), "rec")
	})

	t.Run("deletes the sequence of a group whose rules are already gone", func(t *testing.T) {
		w, clients, store := setup(t)
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{group("g", 60, newRule("rec", true))}, convertedManager, ""))
		store.Rules[orgID] = nil

		require.ErrorIs(t, w.DeleteGroups(t.Context(), orgID, []GroupKey{{FolderUID: folder, Title: "g"}}, convertedManager), models.ErrAlertRuleGroupNotFound)
		require.Empty(t, clients.Sequences)
	})

	t.Run("reports a group without converted rules as not found", func(t *testing.T) {
		w, _, _ := setup(t)
		require.ErrorIs(t, w.DeleteGroups(t.Context(), orgID, []GroupKey{{FolderUID: folder, Title: "g"}}, convertedManager), models.ErrAlertRuleGroupNotFound)
	})

	t.Run("deletes every converted group in a folder", func(t *testing.T) {
		w, clients, store := setup(t)
		require.NoError(t, w.ReplaceGroups(t.Context(), orgID, []*models.AlertRuleGroup{
			group("g", 60, newRule("rec", true)),
			group("h", 60, newRule("other", true)),
		}, convertedManager, ""))

		require.NoError(t, w.DeleteFolder(userContext(t), orgID, folder, convertedManager))
		require.Empty(t, stored(store))
		require.Empty(t, clients.Sequences)
		require.ErrorIs(t, w.DeleteFolder(t.Context(), orgID, folder, convertedManager), models.ErrAlertRuleGroupNotFound)
	})
}

// conflictingClient rejects every create because the UID is taken, and fails to look the rule up.
type conflictingClient struct {
	resource.Client
	conflict, lookup error
}

func (c conflictingClient) Create(context.Context, resource.Identifier, resource.Object, resource.CreateOptions) (resource.Object, error) {
	return nil, c.conflict
}

func (c conflictingClient) Get(context.Context, resource.Identifier) (resource.Object, error) {
	return nil, c.lookup
}

// contextFake also records what is logged through FromContext.
type contextFake struct{ logtest.Fake }

func (f *contextFake) FromContext(context.Context) log.Logger { return f }

func TestCreateLookupFailure(t *testing.T) {
	kind := v1beta1.AlertRuleKind()
	gr := kind.GroupVersionResource().GroupResource()
	conflict := apierrors.NewAlreadyExists(gr, "x")

	for name, tc := range map[string]struct {
		lookup error
		warns  int
	}{
		"a rule of the other kind has the UID": {lookup: apierrors.NewNotFound(gr, "x"), warns: 0},
		"the lookup fails":                     {lookup: apierrors.NewInternalError(errors.New("boom")), warns: 1},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, _ := setup(t)
			logger := &contextFake{}
			w.log = logger
			c := &clients{namespace: "default", rules: map[string]resource.Client{kind.Kind(): conflictingClient{conflict: conflict, lookup: tc.lookup}}}

			obj := &v1beta1.AlertRule{ObjectMeta: metav1.ObjectMeta{Name: "x"}}
			require.Equal(t, conflict, w.create(t.Context(), c, orgID, rule{kind: kind, obj: obj}, false))
			require.Equal(t, tc.warns, logger.WarnLogs.Calls)
		})
	}
}
