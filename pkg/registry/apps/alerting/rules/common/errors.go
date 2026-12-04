package common

import (
	"encoding/json"
	"errors"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	rulestore "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
)

// CauseTypeRuleQualityPolicyViolation is the type of a cause that carries one rule that does not meet an alert rule quality policy.
// Its message is the JSON of the ngmodels.RuleRejectionDetail.
const CauseTypeRuleQualityPolicyViolation metav1.CauseType = "RuleQualityPolicyViolation"

func ToAPIError(resource schema.GroupResource, name string, err error) error {
	switch {
	case errors.Is(err, rulestore.ErrOptimisticLock):
		return apierrors.NewConflict(resource, name, err)
	case errors.Is(err, ngmodels.ErrAlertRuleFailedValidation):
		statusErr := apierrors.NewBadRequest(err.Error())
		var rejection *ngmodels.RuleRejection
		if errors.As(err, &rejection) {
			statusErr.ErrStatus.Details = &metav1.StatusDetails{Causes: rejectionCauses(rejection)}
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

func rejectionCauses(rejection *ngmodels.RuleRejection) []metav1.StatusCause {
	causes := make([]metav1.StatusCause, 0, len(rejection.Details))
	for _, detail := range rejection.Details {
		// A detail holds only ints and strings, so it always marshals.
		message, _ := json.Marshal(detail)
		causes = append(causes, metav1.StatusCause{Type: CauseTypeRuleQualityPolicyViolation, Message: string(message)})
	}
	return causes
}
