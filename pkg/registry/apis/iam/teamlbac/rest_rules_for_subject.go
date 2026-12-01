package teamlbac

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/registry/apis/iam/common"
	"github.com/grafana/grafana/pkg/registry/apis/iam/user"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
)

const userSubjectType = "user"

var (
	_ rest.Storage   = (*RulesForSubjectREST)(nil)
	_ rest.Scoper    = (*RulesForSubjectREST)(nil)
	_ rest.Connecter = (*RulesForSubjectREST)(nil)
)

// RulesForSubjectREST evaluates a TeamLBACRule for a subject while IAM still
// owns both rule and team storage selection. Callers receive Kubernetes-style
// filters and remain responsible for converting them to a datasource-specific
// representation.
type RulesForSubjectREST struct {
	ruleGetter rest.Getter
	userTeams  *dualwrite.Selector[user.UserTeamsBackend]
	tracer     trace.Tracer
	metrics    *forSubjectMetrics
}

func NewRulesForSubjectREST(ruleGetter rest.Getter, userTeams *dualwrite.Selector[user.UserTeamsBackend], tracer trace.Tracer, reg prometheus.Registerer) *RulesForSubjectREST {
	return &RulesForSubjectREST{
		ruleGetter: ruleGetter,
		userTeams:  userTeams,
		tracer:     tracer,
		metrics:    newForSubjectMetrics(reg),
	}
}

func (s *RulesForSubjectREST) New() runtime.Object {
	return iamv0.NewGetTeamLBACRulesForSubjectResponse()
}

func (s *RulesForSubjectREST) Destroy() {}

func (s *RulesForSubjectREST) NamespaceScoped() bool {
	return true
}

func (s *RulesForSubjectREST) NewConnectOptions() (runtime.Object, bool, string) {
	return nil, true, ""
}

func (s *RulesForSubjectREST) ConnectMethods() []string {
	return []string{http.MethodGet}
}

func (s *RulesForSubjectREST) Connect(ctx context.Context, datasourceName string, _ runtime.Object, responder rest.Responder) (http.Handler, error) {
	return http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		start := time.Now()
		outcome, errorClass := forSubjectOutcomeError, forSubjectErrorInternal
		defer func() { s.metrics.observe(outcome, errorClass, datasourceName, start) }()
		ctx, span := s.tracer.Start(req.Context(), "teamlbac.for-subject")
		defer func() {
			span.SetAttributes(attribute.String("outcome", string(outcome)), attribute.String("error_class", string(errorClass)))
			span.End()
		}()

		requestInfo, ok := k8srequest.RequestInfoFrom(req.Context())
		if !ok || len(requestInfo.Parts) != 5 || requestInfo.Parts[2] != "for-subject" {
			outcome, errorClass = forSubjectOutcomeRejected, forSubjectErrorBadRequest
			responder.Error(apierrors.NewBadRequest("expected /for-subject/{type}/{uid}"))
			return
		}
		subjectType := requestInfo.Parts[3]
		subjectUID := requestInfo.Parts[4]
		if subjectType != userSubjectType {
			outcome, errorClass = forSubjectOutcomeRejected, forSubjectErrorBadRequest
			responder.Error(apierrors.NewBadRequest(fmt.Sprintf("unsupported subjectType %q", subjectType)))
			return
		}
		if subjectUID == "" {
			outcome, errorClass = forSubjectOutcomeRejected, forSubjectErrorBadRequest
			responder.Error(apierrors.NewBadRequest("subjectUID is required"))
			return
		}

		response, result, err := s.getRulesForUser(common.WithSubresourceNamespace(ctx), datasourceName, subjectUID)
		if err != nil {
			errorClass = classifyForSubjectError(err)
			responder.Error(err)
			return
		}
		outcome, errorClass = result, forSubjectErrorNone
		responder.Object(http.StatusOK, response)
	}), nil
}

func (s *RulesForSubjectREST) getRulesForUser(ctx context.Context, datasourceName, userUID string) (*iamv0.GetTeamLBACRulesForSubjectResponse, forSubjectOutcome, error) {
	// TeamLBACRule metadata.name identifies the datasource as
	// "<datasource type>.<datasource UID>".
	response := iamv0.NewGetTeamLBACRulesForSubjectResponse()
	response.TeamFilters = make(map[string][]string)

	// Authorization for the caller is complete before this handler runs. Use an
	// internal service identity for the mode-aware rule and Team storage reads so
	// their own authorization does not depend on the calling service's permissions.
	// Keep the tenant namespace on that identity: nested membership reads restore
	// their storage namespace from AuthInfo, which must not become a wildcard.
	namespace := k8srequest.NamespaceValue(ctx)
	storageCtx, _ := identity.WithServiceIdentityForSingleNamespace(ctx, namespace)
	obj, err := s.ruleGetter.Get(storageCtx, datasourceName, &metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		// No stored rule means this datasource has no LBAC rules, so return an
		// empty result. Authorization and routing happen before this storage read,
		// so failures from those steps are still returned to the caller.
		return response, forSubjectOutcomeNoRules, nil
	}
	if err != nil {
		return nil, "", err
	}
	allRules, ok := obj.(*iamv0.TeamLBACRule)
	if !ok {
		return nil, "", apierrors.NewInternalError(fmt.Errorf("unexpected TeamLBACRule object type %T", obj))
	}

	if len(allRules.Spec.TeamFilters) == 0 {
		return response, forSubjectOutcomeEmptyRule, nil
	}

	// Record one observation for the entire Team evaluation, not each Team/page.
	// No-rule requests stay out of this timer; no-membership results and errors do not.
	defer s.metrics.observeTeamEvaluation(datasourceName, time.Now())
	backend, err := s.userTeams.Resolve(storageCtx)
	if err != nil {
		return nil, "", err
	}
	evaluation := newSubjectRuleEvaluation(allRules.Spec.TeamFilters)

	span := trace.SpanFromContext(ctx)
	span.SetAttributes(attribute.Int("rule_team_count", len(allRules.Spec.TeamFilters)))
	listedMemberships, listPages := 0, 0
	defer func() {
		span.SetAttributes(attribute.Int("listed_membership_count", listedMemberships), attribute.Int("membership_list_page_count", listPages))
	}()
	seenCursors := make(map[string]struct{})
	query := user.UserTeamsQuery{Namespace: namespace, UserUID: userUID, Limit: common.MaxListLimit}
	for {
		page, err := backend.ListUserTeams(storageCtx, query)
		if err != nil {
			return nil, "", err
		}
		if page == nil {
			return nil, "", apierrors.NewInternalError(fmt.Errorf("nil user membership page"))
		}
		listPages++
		listedMemberships += len(page.Items)
		if err := evaluation.processMembershipPage(page.Items); err != nil {
			return nil, "", err
		}
		if len(page.Next) == 0 {
			break
		}
		cursor, err := json.Marshal(page.Next)
		if err != nil {
			return nil, "", err
		}
		if _, ok := seenCursors[string(cursor)]; ok {
			return nil, "", apierrors.NewInternalError(fmt.Errorf("user membership list returned a repeated continue token"))
		}
		seenCursors[string(cursor)] = struct{}{}
		query.After = page.Next
	}
	// A policy Team absent from the user's memberships may still exist. Do not
	// scan the namespace to distinguish non-membership from a deleted Team.
	response.TeamFilters = evaluation.subjectRulesByTeamKey
	if !evaluation.subjectBelongsToAnyRuleTeam {
		return response, forSubjectOutcomeNoTeamMembership, nil
	}
	if !evaluation.subjectHasNonEmptyRules {
		return response, forSubjectOutcomeNoApplicableFilters, nil
	}
	return response, forSubjectOutcomeFiltersReturned, nil
}

// subjectRuleEvaluation intersects a user's memberships with a datasource's
// policy. Listing only this user's memberships avoids loading every Team and
// its full member roster on each datasource request. Both UID and legacy numeric
// rule keys must match, including when both refer to the same membership.
type subjectRuleEvaluation struct {
	datasourceRulesByTeamKey    map[string][]string
	subjectRulesByTeamKey       map[string][]string
	ruleTeamKeysByUID           map[string]struct{}
	ruleTeamKeysByLegacyID      map[int64][]string
	hasNumericRuleTeamKeys      bool
	teamUIDByLegacyID           map[int64]string
	subjectBelongsToAnyRuleTeam bool
	subjectHasNonEmptyRules     bool
}

// newSubjectRuleEvaluation groups the stored Team keys (UIDs or legacy numeric
// IDs) for matching against user memberships, and starts an empty user-rule result.
func newSubjectRuleEvaluation(datasourceRulesByTeamKey map[string][]string) *subjectRuleEvaluation {
	evaluation := &subjectRuleEvaluation{
		datasourceRulesByTeamKey: datasourceRulesByTeamKey,
		subjectRulesByTeamKey:    make(map[string][]string),
		ruleTeamKeysByUID:        make(map[string]struct{}),
		ruleTeamKeysByLegacyID:   make(map[int64][]string),
		teamUIDByLegacyID:        make(map[int64]string),
	}
	for ruleTeamKey := range datasourceRulesByTeamKey {
		if legacyTeamID, err := strconv.ParseInt(ruleTeamKey, 10, 64); err == nil {
			evaluation.ruleTeamKeysByLegacyID[legacyTeamID] = append(evaluation.ruleTeamKeysByLegacyID[legacyTeamID], ruleTeamKey)
		} else {
			evaluation.ruleTeamKeysByUID[ruleTeamKey] = struct{}{}
		}
	}
	evaluation.hasNumericRuleTeamKeys = len(evaluation.ruleTeamKeysByLegacyID) > 0
	return evaluation
}

func (e *subjectRuleEvaluation) processMembershipPage(memberships []iamv0.GetUserTeamsUserTeam) error {
	for _, membership := range memberships {
		matchingRuleTeamKeys, err := e.matchingRuleTeamKeys(membership)
		if err != nil {
			return err
		}
		e.collectRulesForSubject(matchingRuleTeamKeys)
	}
	return nil
}

// collectRulesForSubject adds a Team's rules to the result if the user belongs
// to it. A matching Team with no rules is reported separately from no membership.
func (e *subjectRuleEvaluation) collectRulesForSubject(ruleTeamKeys []string) {
	if len(ruleTeamKeys) == 0 {
		return
	}
	e.subjectBelongsToAnyRuleTeam = true
	for _, ruleTeamKey := range ruleTeamKeys {
		teamRules := e.datasourceRulesByTeamKey[ruleTeamKey]
		if len(teamRules) > 0 {
			e.subjectHasNonEmptyRules = true
		}
		// Changing a returned rule must not change the in-memory source policy.
		e.subjectRulesByTeamKey[ruleTeamKey] = append([]string(nil), teamRules...)
	}
}

// matchingRuleTeamKeys finds the stored policy keys (UIDs or legacy numeric IDs)
// that identify this Team. Returning the original keys lets the caller retrieve
// their rules from the policy map and preserve the response's Team identifiers.
func (e *subjectRuleEvaluation) matchingRuleTeamKeys(membership iamv0.GetUserTeamsUserTeam) ([]string, error) {
	var matchingRuleTeamKeys []string
	if _, ok := e.ruleTeamKeysByUID[membership.Team]; ok {
		matchingRuleTeamKeys = append(matchingRuleTeamKeys, membership.Team)
	}
	if !e.hasNumericRuleTeamKeys || membership.TeamInternalId == nil {
		return matchingRuleTeamKeys, nil
	}
	legacyTeamID := *membership.TeamInternalId
	legacyRuleTeamKeys := e.ruleTeamKeysByLegacyID[legacyTeamID]
	if legacyTeamID <= 0 || len(legacyRuleTeamKeys) == 0 {
		return matchingRuleTeamKeys, nil
	}
	// Unified Storage checks legacy-ID uniqueness through an eventually
	// consistent index, so reject ambiguity observed across memberships/pages
	// to avoid applying another team's policy. User-scoped reads cannot detect
	// collisions with Teams outside these memberships.
	if previousTeamUID, ok := e.teamUIDByLegacyID[legacyTeamID]; ok && previousTeamUID != membership.Team {
		return nil, apierrors.NewInternalError(fmt.Errorf("legacy team ID %d resolved to more than one team", legacyTeamID))
	}
	// Retain this mapping for the duplicate-ID check on subsequent Teams/pages.
	e.teamUIDByLegacyID[legacyTeamID] = membership.Team
	return append(matchingRuleTeamKeys, legacyRuleTeamKeys...), nil
}
