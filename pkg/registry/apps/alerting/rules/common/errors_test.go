package common

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	rulestore "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
)

func TestToAPIErrorRuleRejection(t *testing.T) {
	detail := ngmodels.RuleRejectionDetail{
		RuleUID:       "uid",
		FolderUID:     "folder",
		Title:         "title",
		MissingFields: []ngmodels.RuleRejectionMissingField{{Field: "annotations.summary", Policies: []ngmodels.RuleRejectionPolicy{{Name: "Platform", UID: "team-a"}}}},
	}
	rejection := &ngmodels.RuleRejection{Message: "1 of 1 alert rules do not meet an alert rule quality policy", Details: []ngmodels.RuleRejectionDetail{detail, detail}}

	err := ToAPIError(schema.GroupResource{Group: "rules.alerting.grafana.app", Resource: "alertrules"}, "my-rule", fmt.Errorf("create failed: %w", rejection))

	var statusErr *apierrors.StatusError
	require.ErrorAs(t, err, &statusErr)
	require.Equal(t, int32(400), statusErr.Status().Code)
	require.Equal(t, "create failed: invalid alert rule: 1 of 1 alert rules do not meet an alert rule quality policy", statusErr.Status().Message)
	causes := statusErr.Status().Details.Causes
	require.Len(t, causes, 2)
	for _, cause := range causes {
		require.Equal(t, CauseTypeRuleQualityPolicyViolation, cause.Type)
		require.JSONEq(t, `{
			"ruleUID": "uid",
			"folderUID": "folder",
			"title": "title",
			"missingFields": [{"field": "annotations.summary", "policies": [{"name": "Platform", "uid": "team-a"}]}]
		}`, cause.Message)
	}
}

func TestToAPIError(t *testing.T) {
	for _, resource := range []string{"alertrules", "recordingrules"} {
		t.Run(resource, func(t *testing.T) {
			groupResource := schema.GroupResource{Group: "rules.alerting.grafana.app", Resource: resource}
			for _, tc := range []struct {
				name string
				err  error
				code int32
			}{
				{name: "optimistic lock", err: fmt.Errorf("update failed: %w", rulestore.ErrOptimisticLock), code: 409},
				{name: "validation", err: fmt.Errorf("%w: missing annotations.summary", ngmodels.ErrAlertRuleFailedValidation), code: 400},
				{name: "quota", err: fmt.Errorf("create failed: %w", ngmodels.ErrQuotaReached), code: 403},
				{name: "not found", err: fmt.Errorf("update failed: %w", ngmodels.ErrAlertRuleNotFound), code: 404},
			} {
				t.Run(tc.name, func(t *testing.T) {
					err := ToAPIError(groupResource, "my-rule", tc.err)
					var statusErr *apierrors.StatusError
					require.ErrorAs(t, err, &statusErr)
					require.Equal(t, tc.code, statusErr.Status().Code)
					if tc.code != 400 {
						require.Equal(t, "my-rule", statusErr.Status().Details.Name)
						require.Equal(t, groupResource.Group, statusErr.Status().Details.Group)
						require.Equal(t, groupResource.Resource, statusErr.Status().Details.Kind)
					}
				})
			}
			t.Run("unrecognized error passes through unchanged", func(t *testing.T) {
				original := fmt.Errorf("boom")
				require.Same(t, original, ToAPIError(groupResource, "my-rule", original))
			})
		})
	}
}
