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

// BatchChecker answers access checks in batches, as the requester.
// authlib.AccessClient satisfies it.
type BatchChecker interface {
	BatchCheck(ctx context.Context, requester authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error)
}

// Decision holds exactly one result per Change.ID.
type Decision struct {
	Results map[string]ChangeResult
}

// ChangeResult is the decision on one change.
type ChangeResult struct {
	Allowed bool
	// Reason names the action and the kind of a denied change, never its
	// location. It is empty for an allowed change.
	Reason string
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
	return cloneChanges(a.changes)
}

func cloneChanges(changes []Change) []Change {
	clones := make([]Change, 0, len(changes))
	for _, c := range changes {
		clones = append(clones, c.clone())
	}
	return clones
}

// Authorizer judges change sets with a rule set, through BatchCheck as the
// requester.
type Authorizer struct {
	client BatchChecker
	rules  RuleSet
}

// NewAuthorizer returns an authorizer that checks through client, over rules,
// or DefaultRules when rules is nil.
func NewAuthorizer(client BatchChecker, rules RuleSet) *Authorizer {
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

	decision := Decision{Results: make(map[string]ChangeResult, len(cs.Changes))}
	for i, c := range cs.Changes {
		result := ChangeResult{}
		if !keptFromK6[i] {
			own := make(map[string]authlib.BatchCheckResult)
			for _, check := range evaluations[i].Checks() {
				own[check.CorrelationID] = results[batchCheckID(i, check.CorrelationID)]
			}
			result.Allowed, err = evaluations[i].Allowed(own)
			if err != nil {
				return Decision{}, err
			}
		}
		if !result.Allowed {
			result.Reason = fmt.Sprintf("not allowed to %s %s", c.Action, c.Resource)
		}
		decision.Results[c.ID] = result
	}
	return decision, nil
}

// Authorize allows the change set only if every change is allowed, and seals it.
// A denied change returns a forbidden error that names the first denied change's
// action and kind.
func (a *Authorizer) Authorize(ctx context.Context, requester authlib.AuthInfo, cs ChangeSet) (*Authorized, error) {
	changes := cloneChanges(cs.Changes)
	decision, err := a.Decide(ctx, requester, ChangeSet{Namespace: cs.Namespace, Changes: changes})
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		if result := decision.Results[c.ID]; !result.Allowed {
			return nil, apierrors.NewForbidden(c.Resource, "", errors.New(result.Reason))
		}
	}

	return &Authorized{
		namespace:    cs.Namespace,
		requesterUID: requester.GetUID(),
		changes:      changes,
	}, nil
}

// batchCheckID stays short whatever the change IDs are: the evaluation's own
// IDs are short, and OpenFGA accepts at most 36 characters.
func batchCheckID(change int, id string) string {
	return fmt.Sprintf("%d-%s", change, id)
}

// k6FolderUID is the folder that only service accounts and access policies may
// reach.
const k6FolderUID = "k6-app"

// k6Exempt reports whether requester may reach the k6 folder.
func k6Exempt(requester authlib.AuthInfo) bool {
	return authlib.IsIdentityType(requester.GetIdentityType(), authlib.TypeAccessPolicy, authlib.TypeServiceAccount)
}

// createsK6Folder reports whether c creates the k6 folder.
func createsK6Folder(c Change) bool {
	return c.Action == ActionCreate && c.Resource == folderResource && c.Name == k6FolderUID
}

type checkKind struct {
	group, resource, subresource string
}

// batchCheck sends one request per kind and per chunk of at most
// authlib.MaxBatchCheckItems, in order, and stops at the first failure. Checks
// on the k6 folder are answered without being sent.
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
