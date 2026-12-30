package models

import "fmt"

// RuleRejection is a write rejected for not meeting a quality policy.
type RuleRejection struct {
	Message string
	Details []RuleRejectionDetail
}

// RuleRejectionDetail is one rejected rule.
type RuleRejectionDetail struct {
	RuleUID       string                      `json:"ruleUID,omitempty"`
	FolderUID     string                      `json:"folderUID"`
	Group         string                      `json:"group,omitempty"`
	Title         string                      `json:"title"`
	MissingFields []RuleRejectionMissingField `json:"missingFields"`
}

// RuleRejectionMissingField is a field the rule lacks, with the policies that require it.
type RuleRejectionMissingField struct {
	Field    string                `json:"field"`
	Policies []RuleRejectionPolicy `json:"policies"`
}

// RuleRejectionPolicy identifies a policy by name and UID.
type RuleRejectionPolicy struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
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
