package models

import "fmt"

// RuleRejection is a write rejected for not meeting a quality policy.
type RuleRejection struct {
	Message string
	Details []RuleRejectionDetail
}

// RuleRejectionDetail is one rejected rule. Index is its position in the request.
// Policy is a team UID, or the name of the Org policy.
type RuleRejectionDetail struct {
	Index         int      `json:"index"`
	RuleUID       string   `json:"ruleUID,omitempty"`
	Title         string   `json:"title"`
	Policy        string   `json:"policy"`
	MissingFields []string `json:"missingFields"`
}

func (e *RuleRejection) Error() string {
	return fmt.Sprintf("%s: %s", ErrAlertRuleFailedValidation, e.Message)
}

func (e *RuleRejection) Unwrap() error {
	return ErrAlertRuleFailedValidation
}
