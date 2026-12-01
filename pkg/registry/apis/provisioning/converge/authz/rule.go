// Package authz decides whether a requester may apply a change to a resource.
//
// A change is judged by a set of rules. The default rules repeat the checks
// unified storage, the folder API and the dashboard API apply to direct writes.
// They should be deduplicated in the future, so that these per-resource checks
// run exactly the same code as a direct write.
package authz

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"k8s.io/apimachinery/pkg/runtime/schema"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// ErrInvalidChange is returned for a change that cannot be checked.
var ErrInvalidChange = errors.New("invalid change")

// Rule is one part of the decision on a change. A rule never calls the access
// client: it returns the checks it needs, and judges the change from their
// results.
type Rule interface {
	// Checks returns the checks the rule needs for c, each with a
	// CorrelationID unique within the rule. applies is false when the rule has
	// no say on c; a rule may apply with no checks.
	Checks(ctx context.Context, requester authlib.AuthInfo, c Change) (checks []authlib.BatchCheckItem, applies bool, err error)
	// Allowed judges c from the results of its checks, keyed by the
	// CorrelationIDs Checks returned.
	Allowed(requester authlib.AuthInfo, c Change, results map[string]bool) (bool, error)
}

// RuleSet allows a change only if every rule that applies to it allows it.
type RuleSet []Rule

// DefaultRules returns the rules that match a direct write through unified
// storage, the folder API and the dashboard API.
func DefaultRules() RuleSet {
	return RuleSet{StorageWriteRule{}, FolderMoveRule{}, DashboardMoveRule{}}
}

// Evaluation holds the checks a rule set needs for one change.
type Evaluation struct {
	requester authlib.AuthInfo
	change    Change
	parts     []evaluationPart
	checks    []authlib.BatchCheckItem
}

type evaluationPart struct {
	rule   Rule
	prefix string
	ids    []string
}

// Check IDs must stay within the characters OpenFGA accepts in correlation IDs.
var checkIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Evaluate validates c, then collects the checks of every rule that applies.
// A check other than create must have a name or a folder.
func (s RuleSet) Evaluate(ctx context.Context, requester authlib.AuthInfo, c Change) (*Evaluation, error) {
	if requester == nil {
		return nil, errors.New("missing requester")
	}
	if err := validate(c); err != nil {
		return nil, err
	}

	e := &Evaluation{requester: requester, change: c}
	for i, rule := range s {
		checks, applies, err := rule.Checks(ctx, requester, c)
		if err != nil {
			return nil, err
		}
		if !applies {
			continue
		}

		part := evaluationPart{rule: rule, prefix: fmt.Sprintf("r%d-", i)}
		seen := make(map[string]bool, len(checks))
		for _, check := range checks {
			id := check.CorrelationID
			if !checkIDPattern.MatchString(id) || seen[id] {
				return nil, fmt.Errorf("rule %d: missing, invalid or duplicate check ID %q", i, id)
			}
			// Without a name and a folder, any grant on the kind would allow the check.
			if check.Verb != utils.VerbCreate && check.Name == "" && check.Folder == "" {
				return nil, fmt.Errorf("rule %d: %s check without a name or a folder", i, check.Verb)
			}
			seen[id] = true
			part.ids = append(part.ids, id)
			check.CorrelationID = part.prefix + id
			e.checks = append(e.checks, check)
		}
		e.parts = append(e.parts, part)
	}
	return e, nil
}

// Checks returns the checks of every applicable rule, with CorrelationIDs
// unique within the evaluation.
func (e *Evaluation) Checks() []authlib.BatchCheckItem {
	checks := make([]authlib.BatchCheckItem, len(e.checks))
	copy(checks, e.checks)
	return checks
}

// Allowed takes one result per check, keyed by the CorrelationIDs of Checks. A
// change no rule applies to is not allowed.
func (e *Evaluation) Allowed(results map[string]bool) (bool, error) {
	if len(results) != len(e.checks) {
		return false, fmt.Errorf("expected %d check results, got %d", len(e.checks), len(results))
	}
	if len(e.parts) == 0 {
		return false, nil
	}

	for _, part := range e.parts {
		own := make(map[string]bool, len(part.ids))
		for _, id := range part.ids {
			allowed, err := resultOf(results, part.prefix+id)
			if err != nil {
				return false, err
			}
			own[id] = allowed
		}
		allowed, err := part.rule.Allowed(e.requester, e.change, own)
		if err != nil || !allowed {
			return false, err
		}
	}
	return true, nil
}

func resultOf(results map[string]bool, id string) (bool, error) {
	allowed, ok := results[id]
	if !ok {
		return false, fmt.Errorf("missing result for check %q", id)
	}
	return allowed, nil
}

func validate(c Change) error {
	if c.Resource.Group == "" || c.Resource.Resource == "" {
		return fmt.Errorf("%w: missing group or resource", ErrInvalidChange)
	}
	if c.Name == "" {
		return fmt.Errorf("%w: missing name", ErrInvalidChange)
	}

	switch c.Action {
	case ActionCreate:
		if c.From != nil || c.To == nil {
			return fmt.Errorf("%w: create needs a destination and no current location", ErrInvalidChange)
		}
	case ActionUpdate:
		if c.From == nil || c.To == nil {
			return fmt.Errorf("%w: update needs a current location and a destination", ErrInvalidChange)
		}
	case ActionDelete:
		if c.From == nil || c.To != nil {
			return fmt.Errorf("%w: delete needs a current location and no destination", ErrInvalidChange)
		}
	default:
		return fmt.Errorf("%w: unknown action %q", ErrInvalidChange, c.Action)
	}

	for _, loc := range []*Location{c.From, c.To} {
		if loc != nil && !loc.Provenance.trusted() {
			return fmt.Errorf("%w: location is not trusted", ErrInvalidChange)
		}
	}
	return nil
}

func checkItem(id, verb string, gr schema.GroupResource, name, folder string) authlib.BatchCheckItem {
	return authlib.BatchCheckItem{
		CorrelationID: id,
		Verb:          verb,
		Group:         gr.Group,
		Resource:      gr.Resource,
		Name:          name,
		Folder:        folder,
	}
}
