package definitions

// RuleRejectionError is the response body of a rule write rejected by the alert rule quality policy.
//
// swagger:response RuleRejectionError
type RuleRejectionErrorResponse struct {
	// in:body
	Body RuleRejectionError `json:"body"`
}

// RuleRejectionError is the body of a rule write rejected by the alert rule quality policy.
//
// swagger:model
type RuleRejectionError struct {
	Message string                `json:"message"`
	Details []RuleRejectionDetail `json:"details"`
}

// RuleRejectionDetail is one rejected rule.
//
// swagger:model
type RuleRejectionDetail struct {
	// Empty for a new rule.
	RuleUID   string `json:"ruleUID,omitempty"`
	FolderUID string `json:"folderUID"`
	// Omitted when the rule is not part of a group.
	Group         string                      `json:"group,omitempty"`
	Title         string                      `json:"title"`
	MissingFields []RuleRejectionMissingField `json:"missingFields"`
}

// RuleRejectionMissingField is a field the rule lacks, with the policies that require it.
//
// swagger:model
type RuleRejectionMissingField struct {
	Field    string                `json:"field"`
	Policies []RuleRejectionPolicy `json:"policies"`
}

// RuleRejectionPolicy identifies a policy by name and UID.
//
// swagger:model
type RuleRejectionPolicy struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
}
