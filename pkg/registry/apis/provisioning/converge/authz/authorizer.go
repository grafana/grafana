package authz

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	authlib "github.com/grafana/authlib/types"
)

// ErrCheckFailed is returned when the access client cannot answer a check: the
// call fails, a result reports an error, or a result is missing. It is never a
// deny.
var ErrCheckFailed = errors.New("access check failed")

// ChangeSet is a set of changes in one namespace, judged together.
type ChangeSet struct {
	Namespace string
	Changes   []Change
}

// Decision holds exactly one entry per Change.ID.
type Decision struct {
	Allowed map[string]bool
	// Reasons name the action and the kind of each denied change, never its
	// location.
	Reasons map[string]string
}

// Authorized is a change set whose every change was allowed for the requester.
// Only Authorizer.Authorize creates one.
type Authorized struct {
	namespace    string
	requesterUID string
	changes      []Change
}

func (a *Authorized) Namespace() string {
	return a.namespace
}

func (a *Authorized) RequesterUID() string {
	return a.requesterUID
}

func (a *Authorized) Changes() []Change {
	changes := make([]Change, 0, len(a.changes))
	for _, c := range a.changes {
		changes = append(changes, c.clone())
	}
	return changes
}

// Authorizer judges change sets with a rule set, through BatchCheck as the
// requester.
type Authorizer struct {
	client authlib.AccessClient
	rules  RuleSet
}

// NewAuthorizer returns an authorizer over rules, or DefaultRules when rules is
// nil.
func NewAuthorizer(client authlib.AccessClient, rules RuleSet) *Authorizer {
	if rules == nil {
		rules = DefaultRules()
	}
	return &Authorizer{client: client, rules: rules}
}

// Decide returns a decision for every change, without stopping at a deny. On an
// invalid change set or a failed check it returns an error and no decision.
func (a *Authorizer) Decide(ctx context.Context, requester authlib.AuthInfo, cs ChangeSet) (Decision, error) {
	if a.client == nil {
		return Decision{}, errors.New("missing access client")
	}
	if requester == nil {
		return Decision{}, errors.New("missing requester")
	}
	if cs.Namespace == "" {
		return Decision{}, fmt.Errorf("%w: missing namespace", ErrInvalidChange)
	}

	evaluations := make([]*Evaluation, len(cs.Changes))
	keptFromK6 := make([]bool, len(cs.Changes))
	exempt := k6Exempt(requester)
	seen := make(map[string]bool, len(cs.Changes))
	var checks []authlib.BatchCheckItem
	for i, c := range cs.Changes {
		if c.ID == "" || seen[c.ID] {
			return Decision{}, fmt.Errorf("%w: missing or duplicate change ID %q", ErrInvalidChange, c.ID)
		}
		seen[c.ID] = true

		e, err := a.rules.Evaluate(ctx, requester, c)
		if err != nil {
			return Decision{}, err
		}
		evaluations[i] = e
		if !exempt && createsK6Folder(c) {
			keptFromK6[i] = true
			continue
		}
		for _, check := range e.Checks() {
			check.CorrelationID = batchCheckID(i, check.CorrelationID)
			checks = append(checks, check)
		}
	}

	results, err := a.batchCheck(ctx, requester, cs.Namespace, checks)
	if err != nil {
		return Decision{}, err
	}

	decision := Decision{
		Allowed: make(map[string]bool, len(cs.Changes)),
		Reasons: make(map[string]string),
	}
	for i, c := range cs.Changes {
		allowed := false
		if !keptFromK6[i] {
			own := make(map[string]authlib.BatchCheckResult)
			for _, check := range evaluations[i].Checks() {
				own[check.CorrelationID] = results[batchCheckID(i, check.CorrelationID)]
			}
			allowed, err = evaluations[i].Allowed(own)
			if err != nil {
				return Decision{}, err
			}
		}
		decision.Allowed[c.ID] = allowed
		if !allowed {
			decision.Reasons[c.ID] = fmt.Sprintf("not allowed to %s %s", c.Action, c.Resource)
		}
	}
	return decision, nil
}

// Authorize allows the change set only if every change is allowed, and seals it.
// A denied change returns a forbidden error that names the first denied change's
// action and kind.
func (a *Authorizer) Authorize(ctx context.Context, requester authlib.AuthInfo, cs ChangeSet) (*Authorized, error) {
	decision, err := a.Decide(ctx, requester, cs)
	if err != nil {
		return nil, err
	}
	for _, c := range cs.Changes {
		if !decision.Allowed[c.ID] {
			return nil, apierrors.NewForbidden(c.Resource, "", errors.New(decision.Reasons[c.ID]))
		}
	}

	authorized := &Authorized{
		namespace:    cs.Namespace,
		requesterUID: requester.GetUID(),
		changes:      make([]Change, 0, len(cs.Changes)),
	}
	for _, c := range cs.Changes {
		authorized.changes = append(authorized.changes, c.clone())
	}
	return authorized, nil
}

// batchCheckID stays short whatever the change IDs are: the evaluation's own
// IDs are short, and OpenFGA accepts at most 36 characters.
func batchCheckID(change int, id string) string {
	return fmt.Sprintf("%d-%s", change, id)
}

// k6FolderUID is the folder the access client keeps to service accounts: its
// Check answers any check on that folder, or in it, as not allowed for other
// requesters, and its BatchCheck does not. Check answers access policies from
// their token permissions before it gets to that rule.
const k6FolderUID = "k6-app"

// k6Exempt reports whether the client's Check lets requester reach the k6
// folder: service accounts through its k6 rule, access policies because it
// answers them from their token permissions first.
func k6Exempt(requester authlib.AuthInfo) bool {
	return authlib.IsIdentityType(requester.GetIdentityType(), authlib.TypeAccessPolicy, authlib.TypeServiceAccount)
}

// createsK6Folder reports whether c creates the k6 folder. The create check
// carries no name, and what the set puts inside the new folder is checked at
// its nearest existing ancestor, so no check of the set names the k6 folder.
func createsK6Folder(c Change) bool {
	return c.Action == ActionCreate && c.Resource == folderResource && c.Name == k6FolderUID
}

type checkKind struct {
	group, resource, subresource string
}

// batchCheck sends one request per kind and per chunk of at most
// authlib.MaxBatchCheckItems, in order, and stops at the first failure. A batch
// holds a single kind so that a routing client sends it where a Check for that
// kind would go. Checks on the k6 folder are answered here, as the client's
// Check answers them, and are not sent; Decide answers a change that creates
// that folder the same way.
func (a *Authorizer) batchCheck(ctx context.Context, requester authlib.AuthInfo, namespace string, checks []authlib.BatchCheckItem) (map[string]authlib.BatchCheckResult, error) {
	results := make(map[string]authlib.BatchCheckResult, len(checks))
	exempt := k6Exempt(requester)

	var kinds []checkKind
	byKind := make(map[checkKind][]authlib.BatchCheckItem)
	for _, check := range checks {
		if !exempt && (check.Name == k6FolderUID || check.Folder == k6FolderUID) {
			results[check.CorrelationID] = authlib.BatchCheckResult{Allowed: false}
			continue
		}
		kind := checkKind{group: check.Group, resource: check.Resource, subresource: check.Subresource}
		if _, ok := byKind[kind]; !ok {
			kinds = append(kinds, kind)
		}
		byKind[kind] = append(byKind[kind], check)
	}

	for _, kind := range kinds {
		items := byKind[kind]
		for start := 0; start < len(items); start += authlib.MaxBatchCheckItems {
			chunk := items[start:min(start+authlib.MaxBatchCheckItems, len(items))]
			resp, err := a.client.BatchCheck(ctx, requester, authlib.BatchCheckRequest{
				Namespace: namespace,
				Checks:    chunk,
			})
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrCheckFailed, err)
			}
			for _, check := range chunk {
				result, ok := resp.Results[check.CorrelationID]
				if !ok {
					return nil, fmt.Errorf("%w: missing result for %s %s", ErrCheckFailed, check.Verb, check.Resource)
				}
				if result.Error != nil {
					return nil, fmt.Errorf("%w: %s %s: %w", ErrCheckFailed, check.Verb, check.Resource, result.Error)
				}
				results[check.CorrelationID] = result
			}
		}
	}
	return results, nil
}
