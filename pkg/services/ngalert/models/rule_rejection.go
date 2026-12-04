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
	Group         string   `json:"group,omitempty"`
	Policy        string   `json:"policy"`
	MissingFields []string `json:"missingFields"`
}

// ClearRuleUID blanks a UID the client never had, such as one generated for a new rule.
func (e *RuleRejection) ClearRuleUID(uid string) {
	for i := range e.Details {
		if e.Details[i].RuleUID == uid {
			e.Details[i].RuleUID = ""
		}
	}
}

func (e *RuleRejection) Error() string {
	return fmt.Sprintf("%s: %s", ErrAlertRuleFailedValidation, e.Message)
}

func (e *RuleRejection) Unwrap() error {
	return ErrAlertRuleFailedValidation
}
