package v0alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AlertRuleQualityPolicy declares what a compliant Grafana-managed alert rule looks
// like. The Org policy is a singleton named DefaultPolicyName. A Team policy is named
// by the UID of its team, with one policy per team.
//
// It is the single source of truth for every consumer, so the validator that rejects a
// non-compliant rule and the views that report on rule quality cannot disagree about
// what compliant means.
//
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type AlertRuleQualityPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec AlertRuleQualityPolicySpec `json:"spec,omitempty"`
}

func (AlertRuleQualityPolicy) OpenAPIModelName() string {
	return OpenAPIPrefix + "AlertRuleQualityPolicy"
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type AlertRuleQualityPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []AlertRuleQualityPolicy `json:"items,omitempty"`
}

func (AlertRuleQualityPolicyList) OpenAPIModelName() string {
	return OpenAPIPrefix + "AlertRuleQualityPolicyList"
}

// AlertRuleQualityPolicySpec defines compliance independently of write enforcement.
type AlertRuleQualityPolicySpec struct {
	// Annotation keys that must be present and non-empty for a rule to be compliant,
	// e.g. "summary", "description", "runbook_url".
	// +listType=map
	// +listMapKey=key
	RequiredAnnotations []FieldRequirement `json:"requiredAnnotations,omitempty" yaml:"requiredAnnotations,omitempty" jsonschema:"description=Annotation requirements for alert rule compliance"`

	// Label keys that must be present and non-empty for a rule to be compliant,
	// e.g. "team", "severity".
	// +listType=map
	// +listMapKey=key
	RequiredLabels []FieldRequirement `json:"requiredLabels,omitempty" yaml:"requiredLabels,omitempty" jsonschema:"description=Label requirements for alert rule compliance"`
}

func (AlertRuleQualityPolicySpec) OpenAPIModelName() string {
	return OpenAPIPrefix + "AlertRuleQualityPolicySpec"
}

type FieldRequirement struct {
	Key string `json:"key" yaml:"key"`

	// Enforcement is opt-in so a newly configured requirement can be assessed without
	// blocking alert rule writes.
	Enforce bool `json:"enforce,omitempty" yaml:"enforce,omitempty"`
}

func (FieldRequirement) OpenAPIModelName() string {
	return OpenAPIPrefix + "FieldRequirement"
}

// NonCompliantRuleList is the response of the Non-compliant rules endpoint.
type NonCompliantRuleList struct {
	// Page of Non-compliant rules.
	// +listType=atomic
	Rules []NonCompliantRule `json:"rules"`

	// Number of Non-compliant rules, across all pages.
	NonCompliant int64 `json:"nonCompliant"`

	// Number of rules checked, across all pages.
	Total int64 `json:"total"`

	// ComplianceScore is the share of Compliant rules on a 0 to 10 scale, absent when the policy requires nothing.
	ComplianceScore *float64 `json:"complianceScore,omitempty"`

	// HasRequirements tells whether anything is required of the rules in scope.
	HasRequirements bool `json:"hasRequirements"`

	// HasEnforcedRequirements tells whether any requirement is enforced.
	HasEnforcedRequirements bool `json:"hasEnforcedRequirements"`
}

func (NonCompliantRuleList) OpenAPIModelName() string {
	return OpenAPIPrefix + "NonCompliantRuleList"
}

// NonCompliantRule is an alert rule that misses at least one required field.
type NonCompliantRule struct {
	RuleUID     string `json:"ruleUID"`
	FolderUID   string `json:"folderUID"`
	FolderTitle string `json:"folderTitle"`
	Group       string `json:"group"`
	Title       string `json:"title"`

	// ManagerKind tells who manages the rule, e.g. "terraform", empty when managed in the UI.
	ManagerKind string `json:"managerKind,omitempty"`

	// +listType=atomic
	Findings []Finding `json:"findings"`
}

func (NonCompliantRule) OpenAPIModelName() string {
	return OpenAPIPrefix + "NonCompliantRule"
}

// Finding is one required field a rule misses.
type Finding struct {
	// Kind is "annotation" or "label".
	Kind string `json:"kind"`

	Key string `json:"key"`

	// Enforced Findings block rule writes, the others are detect-only.
	Enforced bool `json:"enforced"`
}

func (Finding) OpenAPIModelName() string {
	return OpenAPIPrefix + "Finding"
}
