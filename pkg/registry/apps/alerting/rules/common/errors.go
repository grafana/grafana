package common

import (
	"encoding/json"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	rulestore "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
)

// CauseTypeRuleQualityPolicyViolation is used when a rule does not meet an alert rule quality policy.
// The cause message is that rule's ngmodels.RuleRejectionDetail, encoded as JSON.
const CauseTypeRuleQualityPolicyViolation metav1.CauseType = "RuleQualityPolicyViolation"

func ToAPIError(resource schema.GroupResource, name string, err error) error {
	switch {
	case errors.Is(err, rulestore.ErrOptimisticLock):
		return apierrors.NewConflict(resource, name, err)
	case errors.Is(err, ngmodels.ErrAlertRuleFailedValidation):
		statusErr := apierrors.NewBadRequest(err.Error())
		var rejection *ngmodels.RuleRejection
		if errors.As(err, &rejection) {
			causes, marshalErr := rejectionCauses(rejection)
			if marshalErr != nil {
				return marshalErr
			}
			statusErr.ErrStatus.Details = &metav1.StatusDetails{Causes: causes}
		}
		return statusErr
	case errors.Is(err, ngmodels.ErrQuotaReached):
		return apierrors.NewForbidden(resource, name, err)
	case errors.Is(err, ngmodels.ErrAlertRuleNotFound):
		return apierrors.NewNotFound(resource, name)
	default:
		return err
	}
}

func rejectionCauses(rejection *ngmodels.RuleRejection) ([]metav1.StatusCause, error) {
	causes := make([]metav1.StatusCause, 0, len(rejection.Details))
	for _, detail := range rejection.Details {
		message, err := json.Marshal(detail)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal rejection detail: %w", err)
		}
		causes = append(causes, metav1.StatusCause{Type: CauseTypeRuleQualityPolicyViolation, Message: string(message)})
	}
	return causes, nil
}
