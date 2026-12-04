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
// RuleUID is empty for a rule being created.
type RuleRejectionDetail struct {
	RuleUID       string              `json:"ruleUID"`
	FolderUID     string              `json:"folderUID"`
	Group         string              `json:"group"`
	Title         string              `json:"title"`
	Policy        RuleRejectionPolicy `json:"policy"`
	MissingFields []string            `json:"missingFields"`
}

// RuleRejectionPolicy names the policy a rule failed. Team is the team UID of a team policy.
type RuleRejectionPolicy struct {
	Name string `json:"name"`
	Team string `json:"team,omitempty"`
}

func (e *RuleRejection) Error() string {
	return fmt.Sprintf("%s: %s", ErrAlertRuleFailedValidation, e.Message)
}

func (e *RuleRejection) Unwrap() error {
	return ErrAlertRuleFailedValidation
}
