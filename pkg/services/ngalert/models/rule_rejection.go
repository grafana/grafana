package models

import "fmt"

// RuleRejection is a write rejected because rules do not meet a quality policy.
// It is an ErrAlertRuleFailedValidation.
// Message is the full human-readable text, so clients that only read it keep the detail.
// Details carries the same information as data.
type RuleRejection struct {
	Message string
	Details []RuleRejectionDetail
}

// RuleRejectionDetail is one rejected rule and the policy it failed.
// Index is the position of the rule in the request. RuleUID is empty for a rule being created.
// Policy is the UID of the team whose policy the rule failed, or the name of the Org policy.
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
