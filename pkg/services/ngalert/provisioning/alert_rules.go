package provisioning

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/ngalert/accesscontrol"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning/validation"
	ngrulesvc "github.com/grafana/grafana/pkg/services/ngalert/rules"
	"github.com/grafana/grafana/pkg/services/quota"
	"github.com/grafana/grafana/pkg/util"
)

type ruleAccessControlService interface {
	AuthorizeRuleGroupRead(ctx context.Context, user identity.Requester, rules models.RulesGroup) error
	AuthorizeRuleGroupWrite(ctx context.Context, user identity.Requester, change *ngrulesvc.GroupDelta) error
	AuthorizeNotificationSettings(ctx context.Context, user identity.Requester, receivers []accesscontrol.ReceiverRef) error
	AuthorizeRuleRead(ctx context.Context, user identity.Requester, rule *models.AlertRule) error
	// CanReadAllRules returns true if the user has full access to read rules via provisioning API and bypass regular checks
	CanReadAllRules(ctx context.Context, user identity.Requester) (bool, error)
	// CanWriteAllRules returns true if the user has full access to write rules via provisioning API and bypass regular checks
	CanWriteAllRules(ctx context.Context, user identity.Requester) (bool, error)
	HasAccessInFolder(ctx context.Context, user identity.Requester, folder models.Namespaced) (bool, error)
}

var errProvenanceMismatch = validation.ErrRuleProvenanceMismatch

type NotificationSettingsValidatorProvider interface {
	Validator(ctx context.Context, orgID int64) (notifier.NotificationSettingsValidator, error)
}

type AlertRuleService struct {
	defaultIntervalSeconds int64
	baseIntervalSeconds    int64
	rulesPerRuleGroupLimit int64
	ruleStore              RuleStore
	provenanceStore        ProvisioningStore
	folderService          folder.Service
	quotas                 QuotaChecker
	xact                   TransactionManager
	log                    log.Logger
	nsValidatorProvider    NotificationSettingsValidatorProvider
	authz                  ruleAccessControlService
	ruleValidator          RuleMutationValidator
}

func NewAlertRuleService(ruleStore RuleStore,
	provenanceStore ProvisioningStore,
	folderService folder.Service,
	quotas QuotaChecker,
	xact TransactionManager,
	defaultIntervalSeconds int64,
	baseIntervalSeconds int64,
	rulesPerRuleGroupLimit int64,
	log log.Logger,
	ns NotificationSettingsValidatorProvider,
	authz RuleAccessControlService,
	ruleValidator RuleMutationValidator,
) *AlertRuleService {
	return &AlertRuleService{
		defaultIntervalSeconds: defaultIntervalSeconds,
		baseIntervalSeconds:    baseIntervalSeconds,
		rulesPerRuleGroupLimit: rulesPerRuleGroupLimit,
		ruleStore:              ruleStore,
		provenanceStore:        provenanceStore,
		folderService:          folderService,
		quotas:                 quotas,
		xact:                   xact,
		log:                    log,
		nsValidatorProvider:    ns,
		authz:                  newRuleAccessControlService(authz),
		ruleValidator:          ruleValidator,
	}
}

func (service *AlertRuleService) GetAlertRules(ctx context.Context, user identity.Requester) ([]*models.AlertRule, map[string]utils.ManagerProperties, error) {
	q := models.ListAlertRulesQuery{
		OrgID: user.GetOrgID(),
	}
	rules, err := service.ruleStore.ListAlertRules(ctx, &q)
	if err != nil {
		return nil, nil, err
	}
	managerPropsMap := make(map[string]utils.ManagerProperties)
	if len(rules) > 0 {
		resourceType := rules[0].ResourceType()
		managerPropsMap, err = service.provenanceStore.GetAllManagerProperties(ctx, user.GetOrgID(), resourceType)
		if err != nil {
			return nil, nil, err
		}
	}

	can, err := service.authz.CanReadAllRules(ctx, user)
	if err != nil {
		return nil, nil, err
	}
	if can {
		return rules, managerPropsMap, nil
	}
	// If user does not have blanket privilege to read rules, remove all rules that are not allowed to the user.
	groups := models.GroupByAlertRuleGroupKey(rules)
	result := make([]*models.AlertRule, 0, len(rules))
	for _, group := range groups {
		if err := service.authz.AuthorizeRuleGroupRead(ctx, user, group); err != nil {
			if errors.Is(err, accesscontrol.ErrAuthorizationBase) {
				for _, rule := range group {
					delete(managerPropsMap, rule.ResourceID())
				}
				continue
			}
			return nil, nil, err
		}
		result = append(result, group...)
	}
	return result, managerPropsMap, nil
}

func (service *AlertRuleService) getAlertRuleAuthorized(ctx context.Context, user identity.Requester, ruleUID string) (models.AlertRule, error) {
	q := models.GetAlertRuleByUIDQuery{
		UID:   ruleUID,
		OrgID: user.GetOrgID(),
	}
	var err error
	rule, err := service.ruleStore.GetAlertRuleByUID(ctx, &q)
	if err != nil {
		return models.AlertRule{}, err
	}
	if err := service.authz.AuthorizeRuleRead(ctx, user, rule); err != nil {
		return models.AlertRule{}, err
	}
	return *rule, nil
}

func (service *AlertRuleService) GetAlertRule(ctx context.Context, user identity.Requester, ruleUID string) (models.AlertRule, utils.ManagerProperties, error) {
	rule, err := service.getAlertRuleAuthorized(ctx, user, ruleUID)
	if err != nil {
		return models.AlertRule{}, utils.ManagerProperties{}, err
	}
	managerProps, err := service.provenanceStore.GetManagerProperties(ctx, &rule, user.GetOrgID())
	if err != nil {
		return models.AlertRule{}, utils.ManagerProperties{}, err
	}
	return rule, managerProps, nil
}

type AlertRuleWithFolderFullpath struct {
	AlertRule      models.AlertRule
	FolderFullpath string
}

// GetAlertRuleWithFolderFullpath returns a single alert rule with its folder title.
func (service *AlertRuleService) GetAlertRuleWithFolderFullpath(ctx context.Context, user identity.Requester, ruleUID string) (AlertRuleWithFolderFullpath, error) {
	rule, err := service.getAlertRuleAuthorized(ctx, user, ruleUID)
	if err != nil {
		return AlertRuleWithFolderFullpath{}, err
	}

	fq := folder.GetFolderQuery{
		OrgID:        user.GetOrgID(),
		UID:          &rule.NamespaceUID,
		WithFullpath: true,
		SignedInUser: user,
	}

	f, err := service.folderService.Get(ctx, &fq)
	if err != nil {
		return AlertRuleWithFolderFullpath{}, err
	}

	return AlertRuleWithFolderFullpath{
		AlertRule:      rule,
		FolderFullpath: f.Fullpath,
	}, nil
}

// CreateAlertRule creates a new alert rule. For normal rule groups, this function will ignore any
// interval that is set in the rule struct and use the already existing group interval or the default one.
func (service *AlertRuleService) CreateAlertRule(ctx context.Context, user identity.Requester, rule models.AlertRule, manager utils.ManagerProperties) (models.AlertRule, error) {
	if models.IsNoGroupRuleGroup(rule.RuleGroup) {
		return models.AlertRule{}, fmt.Errorf("%w: rules must have a valid group", models.ErrAlertRuleFailedValidation)
	}

	generatedUID := rule.UID == ""
	if generatedUID {
		rule.UID = util.GenerateShortUID()
	} else if err := util.ValidateUID(rule.UID); err != nil {
		return models.AlertRule{}, errors.Join(models.ErrAlertRuleFailedValidation, fmt.Errorf("cannot create rule with UID '%s': %w", rule.UID, err))
	}
	var interval = service.defaultIntervalSeconds
	if err := service.ensureNamespace(ctx, user, rule.OrgID, rule.NamespaceUID); err != nil {
		return models.AlertRule{}, err
	}
	// check if user can bypass fine-grained rule authorization checks. If it cannot, verfiy that the user can add rules to the group
	canWriteAllRules, err := service.authz.CanWriteAllRules(ctx, user)
	if err != nil {
		return models.AlertRule{}, err
	}
	if canWriteAllRules {
		groupInterval, err := service.ruleStore.GetRuleGroupInterval(ctx, rule.OrgID, rule.NamespaceUID, rule.RuleGroup)
		// if the alert group does not exist we just use the default interval
		if err == nil {
			interval = groupInterval
		} else if !errors.Is(err, models.ErrAlertRuleGroupNotFound) {
			return models.AlertRule{}, err
		}
	} else {
		delta, err := service.ruleStore.CalculateRuleCreate(ctx, &rule)
		if err != nil {
			return models.AlertRule{}, fmt.Errorf("failed to calculate delta: %w", err)
		}
		if err := service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
			return models.AlertRule{}, err
		}
		existingGroup := delta.AffectedGroups[rule.GetGroupKey()]
		if len(existingGroup) > 0 {
			interval = existingGroup[0].IntervalSeconds
		}
	}
	if rule.RuleGroup != "" {
		rule.IntervalSeconds = interval
	}
	err = rule.SetDashboardAndPanelFromAnnotations()
	if err != nil {
		return models.AlertRule{}, err
	}
	if err := service.validateRuleMutations(ctx, []*models.AlertRule{&rule}, manager); err != nil {
		var rejection *models.RuleRejection
		if generatedUID && errors.As(err, &rejection) {
			rejection.ClearRuleUID(rule.UID)
		}
		return models.AlertRule{}, err
	}
	rule.Updated = time.Now()
	if rule.NotificationSettings != nil {
		// The receivers are authorized, and then validated, against the same configuration. In that order so that who
		// cannot use a receiver is not told whether it exists.
		validator, err := service.nsValidatorProvider.Validator(ctx, rule.OrgID)
		if err != nil {
			return models.AlertRule{}, err
		}
		if !canWriteAllRules {
			if err := service.authz.AuthorizeNotificationSettings(ctx, user, accesscontrol.ReceiverRefs(validator.Config(), *rule.NotificationSettings)); err != nil {
				return models.AlertRule{}, err
			}
		}
		if err := validator.Validate(*rule.NotificationSettings); err != nil {
			return models.AlertRule{}, errors.Join(models.ErrAlertRuleFailedValidation, err)
		}
	}
	err = service.xact.InTransaction(ctx, func(ctx context.Context) error {
		ids, err := service.ruleStore.InsertAlertRules(ctx, userUidOrFallback(user), []models.InsertRule{
			{
				AlertRule: rule,
			},
		})
		if err != nil {
			return err
		}
		var fixed bool
		for _, key := range ids {
			if key.UID == rule.UID {
				rule.ID = key.ID
				rule.GUID = key.GUID
				fixed = true
				break
			}
		}
		if !fixed {
			return errors.New("couldn't find newly created id")
		}

		if err = service.checkLimitsTransactionCtx(ctx, user); err != nil {
			return err
		}

		if err := service.provenanceStore.SetManagerProperties(ctx, &rule, rule.OrgID, manager); err != nil {
			return err
		}
		return service.persistSourceURL(ctx, rule.OrgID, &rule)
	})
	if err != nil {
		return models.AlertRule{}, err
	}
	return rule, nil
}

// FilterOptions provides filtering for alert rule queries.
// All fields are optional and will be applied as filters if provided.
type FilterOptions struct {
	HasPrometheusRuleDefinition *bool
	RuleGroups                  []string
	NamespaceUIDs               []string
}

func (opts *FilterOptions) apply(q models.ListAlertRulesQuery) models.ListAlertRulesQuery {
	if opts == nil {
		return q
	}

	if opts.HasPrometheusRuleDefinition != nil {
		q.HasPrometheusRuleDefinition = opts.HasPrometheusRuleDefinition
	}

	if len(opts.NamespaceUIDs) > 0 {
		q.NamespaceUIDs = opts.NamespaceUIDs
	}

	if len(opts.RuleGroups) > 0 {
		q.RuleGroups = opts.RuleGroups
	}

	return q
}

func (service *AlertRuleService) GetRuleGroup(ctx context.Context, user identity.Requester, namespaceUID, group string) (models.AlertRuleGroup, error) {
	q := models.ListAlertRulesQuery{
		OrgID:         user.GetOrgID(),
		NamespaceUIDs: []string{namespaceUID},
		RuleGroups:    []string{group},
	}

	ruleList, err := service.ruleStore.ListAlertRules(ctx, &q)
	if err != nil {
		return models.AlertRuleGroup{}, err
	}
	if len(ruleList) == 0 {
		return models.AlertRuleGroup{}, models.ErrAlertRuleGroupNotFound.Errorf("")
	}

	can, err := service.authz.CanReadAllRules(ctx, user)
	if err != nil {
		return models.AlertRuleGroup{}, err
	}
	if !can {
		if err := service.authz.AuthorizeRuleGroupRead(ctx, user, ruleList); err != nil {
			return models.AlertRuleGroup{}, err
		}
	}
	res := models.AlertRuleGroup{
		Title:     ruleList[0].RuleGroup,
		FolderUID: ruleList[0].NamespaceUID,
		Interval:  ruleList[0].IntervalSeconds,
		Rules:     make([]models.AlertRule, 0, len(ruleList)),
	}
	for _, r := range ruleList {
		if r != nil {
			res.Rules = append(res.Rules, *r)
		}
	}
	return res, nil
}

// UpdateRuleGroup will update the interval for all rules in the group.
func (service *AlertRuleService) UpdateRuleGroup(ctx context.Context, user identity.Requester, namespaceUID string, ruleGroup string, intervalSeconds int64) error {
	if err := models.ValidateRuleGroupInterval(intervalSeconds, service.baseIntervalSeconds); err != nil {
		return err
	}
	if err := service.ensureNamespace(ctx, user, user.GetOrgID(), namespaceUID); err != nil {
		return err
	}
	return service.xact.InTransaction(ctx, func(ctx context.Context) error {
		query := &models.ListAlertRulesQuery{
			OrgID:         user.GetOrgID(),
			NamespaceUIDs: []string{namespaceUID},
			RuleGroups:    []string{ruleGroup},
		}
		ruleList, err := service.ruleStore.ListAlertRules(ctx, query)
		if err != nil {
			return fmt.Errorf("failed to list alert rules: %w", err)
		}
		updateRules := make([]models.UpdateRule, 0, len(ruleList))
		for _, rule := range ruleList {
			if rule.IntervalSeconds == intervalSeconds {
				continue
			}
			newRule := *rule
			newRule.IntervalSeconds = intervalSeconds
			updateRules = append(updateRules, models.UpdateRule{
				Existing: rule,
				New:      newRule,
			})
		}

		// check if user has write access to all rules and can bypass the regular checks.
		can, err := service.authz.CanWriteAllRules(ctx, user)
		if err != nil {
			return err
		}
		// If it cannot, check that the user is authorized to perform all the changes caused by this request
		if !can {
			groupKey := models.AlertRuleGroupKey{
				OrgID:        user.GetOrgID(),
				NamespaceUID: namespaceUID,
				RuleGroup:    ruleGroup,
			}
			ruleDeltas := make([]ngrulesvc.RuleDelta, 0, len(ruleList))
			for _, upd := range updateRules {
				updNew := upd.New
				ruleDeltas = append(ruleDeltas, ngrulesvc.RuleDelta{
					Existing: upd.Existing,
					New:      &updNew,
				})
			}
			delta := &ngrulesvc.GroupDelta{
				GroupKey: groupKey,
				AffectedGroups: map[models.AlertRuleGroupKey]models.RulesGroup{
					groupKey: ruleList,
				},
				Update: ruleDeltas,
			}
			if err := service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
				return err
			}
		}

		return service.ruleStore.UpdateAlertRules(ctx, userUidOrFallback(user), updateRules)
	})
}

func (service *AlertRuleService) ReplaceRuleGroup(ctx context.Context, user identity.Requester, group models.AlertRuleGroup, manager utils.ManagerProperties, versionMessage string) error {
	if err := models.ValidateRuleGroupInterval(group.Interval, service.baseIntervalSeconds); err != nil {
		return err
	}

	if err := service.ensureNamespace(ctx, user, user.GetOrgID(), group.FolderUID); err != nil {
		return err
	}

	// If the rule group is reserved for no-group rules, we cannot have multiple rules in it.
	if models.IsNoGroupRuleGroup(group.Title) && len(group.Rules) > 1 {
		return fmt.Errorf("rule group %s is reserved for no-group rules and cannot be used for rule groups with multiple rules", group.Title)
	}

	// UIDs are generated here, not at insert, so that the source URL of a new rule can be keyed by its UID.
	var generatedUIDs []string
	for i := range group.Rules {
		if group.Rules[i].UID == "" {
			group.Rules[i].UID = util.GenerateShortUID()
			generatedUIDs = append(generatedUIDs, group.Rules[i].UID)
		}
		if err := util.ValidateUID(group.Rules[i].UID); err != nil {
			return fmt.Errorf("%w: cannot create rule with UID %q: %w", models.ErrAlertRuleFailedValidation, group.Rules[i].UID, err)
		}
	}

	delta, submitted, err := service.calcDelta(ctx, user, group)
	if err != nil {
		return err
	}

	// A source URL is not part of the rule diff, so a URL-only change still reaches persistence below.
	if delta.IsEmpty() && !rulesUpdateSourceURL(group.Rules) {
		return nil
	}

	// check if the current user has permissions to all rules and can bypass the regular authorization validation.
	can, err := service.authz.CanWriteAllRules(ctx, user)
	if err != nil {
		return err
	}

	if !can {
		if err := service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
			return err
		}
	}

	newOrUpdatedNotificationSettings := delta.NewOrUpdatedNotificationSettings()
	if len(newOrUpdatedNotificationSettings) > 0 {
		// The receivers are authorized, and then validated, against the same configuration. In that order so that who
		// cannot use a receiver is not told whether it exists.
		validator, err := service.nsValidatorProvider.Validator(ctx, delta.GroupKey.OrgID)
		if err != nil {
			return err
		}
		if !can {
			if err := service.authz.AuthorizeNotificationSettings(ctx, user, accesscontrol.ReceiverRefs(validator.Config(), newOrUpdatedNotificationSettings...)); err != nil {
				return err
			}
		}
		for _, s := range newOrUpdatedNotificationSettings {
			if err := validator.Validate(s); err != nil {
				return errors.Join(models.ErrAlertRuleFailedValidation, err)
			}
		}
	}

	if delta.IsEmpty() {
		return service.xact.InTransaction(ctx, func(ctx context.Context) error {
			return service.persistSourceURLs(ctx, user.GetOrgID(), group.Rules)
		})
	}

	// Group replace does not flow through CreateAlertRule/UpdateAlertRule.
	if err := service.validateRuleMutations(ctx, submitted, manager); err != nil {
		// A UID generated above was not sent by the caller, so it is not reported back in the rejection.
		var rejection *models.RuleRejection
		if errors.As(err, &rejection) {
			for _, uid := range generatedUIDs {
				rejection.ClearRuleUID(uid)
			}
		}
		return err
	}

	return service.persistDelta(ctx, user, delta, manager, versionMessage, group.Rules)
}

// rulesUpdateSourceURL reports whether any submitted rule carries a source URL write intent.
func rulesUpdateSourceURL(rules []models.AlertRule) bool {
	for i := range rules {
		if rules[i].SourceURL != nil {
			return true
		}
	}
	return false
}

// persistSourceURL writes one rule's source URL when the caller set the write-intent pointer.
func (service *AlertRuleService) persistSourceURL(ctx context.Context, orgID int64, rule *models.AlertRule) error {
	if rule == nil || rule.SourceURL == nil {
		return nil
	}
	if err := models.ValidateSourceURL(*rule.SourceURL); err != nil {
		return fmt.Errorf("%w: %s", models.ErrAlertRuleFailedValidation, err.Error())
	}
	return service.provenanceStore.SetSourceURL(ctx, rule, orgID, *rule.SourceURL)
}

// persistSourceURLs writes source URLs for every submitted rule whose pointer is set, including rules whose other
// fields were unchanged and therefore absent from the group delta.
func (service *AlertRuleService) persistSourceURLs(ctx context.Context, orgID int64, rules []models.AlertRule) error {
	for i := range rules {
		if err := service.persistSourceURL(ctx, orgID, &rules[i]); err != nil {
			return err
		}
	}
	return nil
}

// GetSourceURL returns the source URL stored for an alert rule, or an empty string when none is stored.
func (service *AlertRuleService) GetSourceURL(ctx context.Context, orgID int64, ruleUID string) (string, error) {
	return service.provenanceStore.GetSourceURL(ctx, &models.AlertRule{UID: ruleUID}, orgID)
}

// GetSourceURLs returns non-empty source URLs for alert rules in an org, keyed by rule UID.
func (service *AlertRuleService) GetSourceURLs(ctx context.Context, orgID int64) (map[string]string, error) {
	return service.provenanceStore.GetSourceURLs(ctx, orgID, (&models.AlertRule{}).ResourceType())
}

func (service *AlertRuleService) ReplaceRuleGroups(ctx context.Context, user identity.Requester, groups []*models.AlertRuleGroup, manager utils.ManagerProperties, versionMessage string) error {
	err := service.xact.InTransaction(ctx, func(ctx context.Context) error {
		for _, group := range groups {
			err := service.ReplaceRuleGroup(ctx, user, *group, manager, versionMessage)
			if err != nil {
				return err
			}
		}
		return nil
	})

	return err
}

func (service *AlertRuleService) DeleteRuleGroup(ctx context.Context, user identity.Requester, namespaceUID, group string, manager utils.ManagerProperties) error {
	return service.DeleteRuleGroups(ctx, user, manager, &FilterOptions{
		NamespaceUIDs: []string{namespaceUID},
		RuleGroups:    []string{group},
	})
}

// DeleteRuleGroups deletes alert rule groups by the specified filter options.
func (service *AlertRuleService) DeleteRuleGroups(ctx context.Context, user identity.Requester, manager utils.ManagerProperties, filterOpts *FilterOptions) error {
	q := models.ListAlertRulesQuery{}
	q = filterOpts.apply(q)
	q.OrgID = user.GetOrgID()

	deltas, err := service.ruleStore.CalculateRuleGroupsDelete(ctx, user.GetOrgID(), &q)
	if err != nil {
		return err
	}

	// Perform all deletions in a transaction
	return service.xact.InTransaction(ctx, func(ctx context.Context) error {
		for _, delta := range deltas {
			can, err := service.authz.CanWriteAllRules(ctx, user)
			if err != nil {
				return err
			}
			if !can {
				if err := service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
					return err
				}
			}
			err = service.persistDelta(ctx, user, delta, manager, "", nil) // Message not used for deletes.
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (service *AlertRuleService) calcDelta(ctx context.Context, user identity.Requester, group models.AlertRuleGroup) (*ngrulesvc.GroupDelta, []*models.AlertRule, error) {
	sent := group.Rules != nil
	// If the provided request did not provide the rules list at all, treat it as though it does not wish to change rules.
	// This is done for backwards compatibility. Requests which specify only the interval must update only the interval.
	if group.Rules == nil {
		listRulesQuery := models.ListAlertRulesQuery{
			OrgID:         user.GetOrgID(),
			NamespaceUIDs: []string{group.FolderUID},
			RuleGroups:    []string{group.Title},
		}
		ruleList, err := service.ruleStore.ListAlertRules(ctx, &listRulesQuery)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to list alert rules: %w", err)
		}
		group.Rules = make([]models.AlertRule, 0, len(ruleList))
		for _, r := range ruleList {
			if r != nil {
				group.Rules = append(group.Rules, *r)
			}
		}
	}

	if err := service.checkGroupLimits(group); err != nil {
		return nil, nil, fmt.Errorf("write rejected due to exceeded limits: %w", err)
	}

	key := models.AlertRuleGroupKey{
		OrgID:        user.GetOrgID(),
		NamespaceUID: group.FolderUID,
		RuleGroup:    group.Title,
	}
	rules := make([]*models.AlertRuleWithOptionals, 0, len(group.Rules))
	var submitted []*models.AlertRule
	group = *syncGroupRuleFields(&group, user.GetOrgID())
	for i := range group.Rules {
		if err := group.Rules[i].SetDashboardAndPanelFromAnnotations(); err != nil {
			return nil, nil, err
		}
		rules = append(rules, &models.AlertRuleWithOptionals{AlertRule: group.Rules[i], HasPause: true})
		if sent {
			submitted = append(submitted, &rules[len(rules)-1].AlertRule)
		}
	}
	delta, err := service.ruleStore.CalculateChanges(ctx, key, rules)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to calculate diff for alert rules: %w", err)
	}

	// Refresh all calculated fields across all rules.
	return ngrulesvc.UpdateCalculatedRuleFields(delta), submitted, nil
}

func (service *AlertRuleService) persistDelta(ctx context.Context, user identity.Requester, delta *ngrulesvc.GroupDelta, manager utils.ManagerProperties, versionMessage string, sourceRules []models.AlertRule) error {
	return service.xact.InTransaction(ctx, func(ctx context.Context) error {
		// Delete first as this could prevent future unique constraint violations.
		if len(delta.Delete) > 0 {
			for _, del := range delta.Delete {
				stored, err := service.provenanceStore.GetManagerProperties(ctx, del, user.GetOrgID())
				if err != nil {
					return err
				}
				if !validation.CanUpdateManagerInRuleGroup(stored, manager) {
					return validation.MakeErrRuleProvenanceMismatch("delete", stored, manager)
				}
			}
			if err := service.deleteRules(ctx, user, delta.Delete...); err != nil {
				return err
			}
		}

		if len(delta.Update) > 0 {
			updates := make([]models.UpdateRule, 0, len(delta.Update))
			for _, update := range delta.Update {
				stored, err := service.provenanceStore.GetManagerProperties(ctx, update.New, user.GetOrgID())
				if err != nil {
					return err
				}
				if !validation.CanUpdateManagerInRuleGroup(stored, manager) {
					return validation.MakeErrRuleProvenanceMismatch("update", stored, manager)
				}
				if models.IsNoGroupRuleGroup(update.Existing.RuleGroup) && !models.IsNoGroupRuleGroup(update.New.RuleGroup) {
					return fmt.Errorf("%w: cannot move rule out of this group", models.ErrAlertRuleFailedValidation)
				}
				updates = append(updates, models.UpdateRule{
					Existing: update.Existing,
					New:      *update.New,
					Message:  versionMessage,
				})
			}
			if err := service.ruleStore.UpdateAlertRules(ctx, userUidOrFallback(user), updates); err != nil {
				return fmt.Errorf("failed to update alert rules: %w", err)
			}
			for _, update := range delta.Update {
				if err := service.provenanceStore.SetManagerProperties(ctx, update.New, user.GetOrgID(), manager); err != nil {
					return err
				}
			}
		}

		if len(delta.New) > 0 {
			uids, err := service.ruleStore.InsertAlertRules(ctx, userUidOrFallback(user), makeInsertRules(delta.New, versionMessage))
			if err != nil {
				return fmt.Errorf("failed to insert alert rules: %w", err)
			}
			for _, key := range uids {
				if err := service.provenanceStore.SetManagerProperties(ctx, &models.AlertRule{UID: key.UID}, user.GetOrgID(), manager); err != nil {
					return err
				}
			}
			if err := service.checkLimitsTransactionCtx(ctx, user); err != nil {
				return err
			}
		}

		return service.persistSourceURLs(ctx, user.GetOrgID(), sourceRules)
	})
}

// UpdateAlertRule updates an alert rule.
func (service *AlertRuleService) UpdateAlertRule(ctx context.Context, user identity.Requester, rule models.AlertRule, manager utils.ManagerProperties) (models.AlertRule, error) {
	var storedRule *models.AlertRule
	var changedNotificationSettings []models.NotificationSettings // Needs authorizing unless the user can write all rules.
	if err := service.ensureNamespace(ctx, user, rule.OrgID, rule.NamespaceUID); err != nil {
		return models.AlertRule{}, err
	}
	// check if the user has full access to all rules and can bypass the regular authorization validations.
	// If it cannot, calculate the changes to the group caused by this update and authorize them.
	canWriteAllRules, err := service.authz.CanWriteAllRules(ctx, user)
	if err != nil {
		return models.AlertRule{}, err
	}
	if canWriteAllRules {
		query := &models.GetAlertRuleByUIDQuery{
			OrgID: rule.OrgID,
			UID:   rule.UID,
		}
		existing, err := service.ruleStore.GetAlertRuleByUID(ctx, query)
		if err != nil {
			return models.AlertRule{}, err
		}
		storedRule = existing
	} else {
		// Provisioning updates treat IsPaused as authoritative, even when false, rather than inheriting the stored value.
		delta, err := service.ruleStore.CalculateRuleUpdate(ctx, &models.AlertRuleWithOptionals{AlertRule: rule, HasPause: true})
		if err != nil {
			return models.AlertRule{}, err
		}
		if err = service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
			return models.AlertRule{}, err
		}
		if delta.IsEmpty() {
			// An unchanged rule is still written when the update changes its manager, such as releasing it.
			changesManager, err := service.noopUpdateChangesManager(ctx, rule, delta, manager)
			if err != nil {
				return models.AlertRule{}, err
			}
			if !changesManager {
				// A source URL is not part of the rule diff. Persist it without writing alert_rule.
				if err := service.persistSourceURL(ctx, rule.OrgID, &rule); err != nil {
					return models.AlertRule{}, err
				}
				return rule, nil
			}
			if err = service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
				return models.AlertRule{}, err
			}
		}
		changedNotificationSettings = delta.NewOrUpdatedNotificationSettings()
		// new rules not allowed in update for a single rule
		if len(delta.New) > 0 {
			return models.AlertRule{}, fmt.Errorf("failed to update rule with UID %s because %w", rule.UID, models.ErrAlertRuleNotFound)
		}
		for _, d := range delta.Update {
			if d.Existing.GetKey() == rule.GetKey() {
				storedRule = d.Existing
			}
		}
		if storedRule == nil { // this should not happen but we better catch it to avoid panic
			return models.AlertRule{}, fmt.Errorf("cannot find rule in the delta")
		}
	}
	storedManager, err := service.provenanceStore.GetManagerProperties(ctx, storedRule, storedRule.OrgID)
	if err != nil {
		return models.AlertRule{}, err
	}
	// Same transition rules as replacing a rule group.
	if !validation.CanUpdateManagerInRuleGroup(storedManager, manager) {
		return models.AlertRule{}, validation.MakeErrRuleProvenanceMismatch("update", storedManager, manager)
	}
	// Provisioning writers pass CanWriteAllRules, so they skip the empty-delta return above.
	// A source URL is not part of the rule diff. Persist it without writing alert_rule unless the manager is changing.
	// The ignored fields match the group delta, which also treats those as non-changes.
	if canWriteAllRules && !updateChangesManager(storedManager, manager) && len(storedRule.Diff(&rule, "ID", "Version", "Updated", "UpdatedBy", "FolderFullpath")) == 0 {
		if err := service.persistSourceURL(ctx, rule.OrgID, &rule); err != nil {
			return models.AlertRule{}, err
		}
		storedRule.SourceURL = rule.SourceURL
		return *storedRule, nil
	}
	if rule.NotificationSettings != nil {
		// The receivers are authorized, and then validated, against the same configuration. In that order so that who
		// cannot use a receiver is not told whether it exists.
		validator, err := service.nsValidatorProvider.Validator(ctx, rule.OrgID)
		if err != nil {
			return models.AlertRule{}, err
		}
		if len(changedNotificationSettings) > 0 {
			if err := service.authz.AuthorizeNotificationSettings(ctx, user, accesscontrol.ReceiverRefs(validator.Config(), changedNotificationSettings...)); err != nil {
				return models.AlertRule{}, err
			}
		}
		if err := validator.Validate(*rule.NotificationSettings); err != nil {
			return models.AlertRule{}, errors.Join(models.ErrAlertRuleFailedValidation, err)
		}
	}
	rule.Updated = time.Now()
	rule.ID = storedRule.ID
	// Normal rule groups share an interval, so single-rule updates can't change it.
	// NoGroup rules each live in their own sentinel group, so per-rule interval changes are allowed.
	if !models.IsNoGroupRuleGroup(storedRule.RuleGroup) {
		rule.IntervalSeconds = storedRule.IntervalSeconds
	}

	// Currently metadata contains only editor settings, so we can just copy it.
	// If we add more fields to metadata, we might need to handle them separately,
	// and/or merge or update their values.
	if rule.Metadata == (models.AlertRuleMetadata{}) {
		rule.Metadata = storedRule.Metadata
	}

	err = rule.SetDashboardAndPanelFromAnnotations()
	if err != nil {
		return models.AlertRule{}, err
	}
	if err := service.validateRuleMutations(ctx, []*models.AlertRule{&rule}, manager); err != nil {
		return models.AlertRule{}, err
	}
	err = service.xact.InTransaction(ctx, func(ctx context.Context) error {
		err := service.ruleStore.UpdateAlertRules(ctx, userUidOrFallback(user), []models.UpdateRule{
			{
				Existing: storedRule,
				New:      rule,
			},
		})
		if err != nil {
			return err
		}
		if err := service.provenanceStore.SetManagerProperties(ctx, &rule, rule.OrgID, manager); err != nil {
			return err
		}
		return service.persistSourceURL(ctx, rule.OrgID, &rule)
	})
	if err != nil {
		return models.AlertRule{}, err
	}
	return rule, err
}

// noopUpdateChangesManager reports whether an update that changes nothing in a managed rule asks for a different manager.
// If so, it adds the rule to delta.Update so that it is authorized and written like any other update.
func (service *AlertRuleService) noopUpdateChangesManager(ctx context.Context, rule models.AlertRule, delta *ngrulesvc.GroupDelta, manager utils.ManagerProperties) (bool, error) {
	var existing *models.AlertRule
	for _, group := range delta.AffectedGroups {
		for _, r := range group {
			if r.GetKey() == rule.GetKey() {
				existing = r
			}
		}
	}
	if existing == nil {
		return false, nil
	}
	storedManager, err := service.provenanceStore.GetManagerProperties(ctx, existing, existing.OrgID)
	if err != nil {
		return false, err
	}
	if !updateChangesManager(storedManager, manager) {
		return false, nil
	}
	delta.Update = append(delta.Update, ngrulesvc.RuleDelta{Existing: existing, New: &rule})
	return true, nil
}

func updateChangesManager(storedManager, manager utils.ManagerProperties) bool {
	if storedManager.Kind == utils.ManagerKindUnknown || storedManager.Kind == manager.Kind {
		return false
	}
	// The legacy API can only send the coarse classic manager, so a Terraform or kubectl rule arrives as
	// classic-api-provisioning. That is the same manager seen through the legacy API, not a change.
	// A release never matches: managers such as plugin also map to provenance none, and file-provisioning maps to file.
	if manager.Kind != utils.ManagerKindUnknown && models.ProvenanceMatchesManager(models.ManagerPropertiesToProvenance(manager), storedManager) {
		return false
	}
	return true
}

func (service *AlertRuleService) DeleteAlertRule(ctx context.Context, user identity.Requester, ruleUID string, manager utils.ManagerProperties) error {
	rule := &models.AlertRule{
		OrgID: user.GetOrgID(),
		UID:   ruleUID,
	}
	storedManager, err := service.provenanceStore.GetManagerProperties(ctx, rule, rule.OrgID)
	if err != nil {
		return err
	}
	if !validation.CanUpdateManagerInRuleGroup(storedManager, manager) {
		return validation.MakeErrRuleProvenanceMismatch("delete", storedManager, manager)
	}

	can, err := service.authz.CanWriteAllRules(ctx, user)
	if err != nil {
		return err
	}
	if !can {
		delta, err := service.ruleStore.CalculateRuleDelete(ctx, rule.GetKey())
		if err != nil {
			if errors.Is(err, models.ErrAlertRuleNotFound) {
				// Rule already gone; return early so non-admin users
				// get the same idempotent behaviour as admins.
				return nil
			}
			return err
		}
		if err = service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
			return err
		}
	}

	// The single delete is idempotent, and doesn't error when deleting a group that already doesn't exist.
	// This is different from deleting groups. We delete the rules directly rather than persisting a delta here to keep the semantics the same.
	// TODO: Either persist a delta here as a breaking change, or deprecate this endpoint in favor of the group endpoint.
	return service.xact.InTransaction(ctx, func(ctx context.Context) error {
		return service.deleteRules(ctx, user, rule)
	})
}

// checkLimitsTransactionCtx checks whether the current transaction (as identified by the ctx) breaches configured alert rule limits.
func (service *AlertRuleService) checkLimitsTransactionCtx(ctx context.Context, user identity.Requester) error {
	// default to 0 if there is no user
	var userID int64
	if id, err := identity.UserIdentifier(user.GetID()); err == nil {
		userID = id
	}

	limitReached, err := service.quotas.CheckQuotaReached(ctx, models.QuotaTargetSrv, &quota.ScopeParameters{
		OrgID:  user.GetOrgID(),
		UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("failed to check alert rule quota: %w", err)
	}
	if limitReached {
		return models.ErrQuotaReached
	}
	return nil
}

// deleteRules deletes a set of target rules and associated data, while checking for database consistency.
func (service *AlertRuleService) deleteRules(ctx context.Context, user identity.Requester, targets ...*models.AlertRule) error {
	uids := make([]string, 0, len(targets))
	for _, tgt := range targets {
		if tgt != nil {
			uids = append(uids, tgt.UID)
		}
	}
	if err := service.ruleStore.DeleteAlertRulesByUID(ctx, user.GetOrgID(), models.NewUserUID(user), false, uids...); err != nil {
		return err
	}
	for _, uid := range uids {
		if err := service.provenanceStore.DeleteProvenance(ctx, &models.AlertRule{UID: uid}, user.GetOrgID()); err != nil {
			// We failed to clean up the record, but this doesn't break things. Log it and move on.
			service.log.Warn("Failed to delete provenance record for rule: %w", err)
		}
	}
	return nil
}

// GetAlertRuleGroupWithFolderFullpath returns the alert rule group with folder title.
func (service *AlertRuleService) GetAlertRuleGroupWithFolderFullpath(ctx context.Context, user identity.Requester, namespaceUID, group string) (models.AlertRuleGroupWithFolderFullpath, error) {
	ruleList, err := service.GetRuleGroup(ctx, user, namespaceUID, group)
	if err != nil {
		return models.AlertRuleGroupWithFolderFullpath{}, err
	}

	fq := folder.GetFolderQuery{
		OrgID:        user.GetOrgID(),
		UID:          &namespaceUID,
		WithFullpath: true,
		SignedInUser: user,
	}
	f, err := service.folderService.Get(ctx, &fq)
	if err != nil {
		return models.AlertRuleGroupWithFolderFullpath{}, err
	}

	res := models.NewAlertRuleGroupWithFolderFullpath(ruleList.Rules[0].GetGroupKey(), ruleList.Rules, f.Fullpath)
	return res, nil
}

// GetAlertGroupsWithFolderFullpath returns all groups that have at least one alert with the full folder path for each group.

// It queries all alert rules for the user's organization, applies optional filtering specified in filterOpts,
// and groups the rules by groups. The function then fetches folder details (including the full path)
// for each namespace (folder UID) associated with the rule groups. If the user lacks blanket read permissions,
// only the groups that the user is authorized to view are returned.
func (service *AlertRuleService) GetAlertGroupsWithFolderFullpath(ctx context.Context, user identity.Requester, filterOpts *FilterOptions) ([]models.AlertRuleGroupWithFolderFullpath, error) {
	q := models.ListAlertRulesQuery{
		OrgID: user.GetOrgID(),
	}
	q = filterOpts.apply(q)

	ruleList, err := service.ruleStore.ListAlertRules(ctx, &q)
	if err != nil {
		return nil, err
	}
	groups := models.GroupByAlertRuleGroupKey(ruleList)

	can, err := service.authz.CanReadAllRules(ctx, user)
	if err != nil {
		return nil, err
	}
	if !can {
		// if user cannot read all rules, check read access to each group and remove groups that the user does not have access to
		for key, group := range groups {
			if err := service.authz.AuthorizeRuleGroupRead(ctx, user, group); err != nil {
				if errors.Is(err, accesscontrol.ErrAuthorizationBase) {
					delete(groups, key)
					continue
				}
				return nil, err
			}
		}
	}

	namespaces := make(map[string][]*models.AlertRuleGroupKey)
	for groupKey := range groups {
		namespaces[groupKey.NamespaceUID] = append(namespaces[groupKey.NamespaceUID], new(groupKey))
	}

	if len(namespaces) == 0 {
		return []models.AlertRuleGroupWithFolderFullpath{}, nil
	}

	fq := folder.GetFoldersQuery{
		OrgID:        user.GetOrgID(),
		UIDs:         nil,
		WithFullpath: true,
		SignedInUser: user,
		// Only Fullpath is read below; serve from the search index rather than a
		// full-object folder list.
		MetadataOnly: true,
	}
	for uid := range namespaces {
		fq.UIDs = append(fq.UIDs, uid)
	}

	// We need folder titles for the provisioning file format. We do it this way instead of using GetUserVisibleNamespaces to avoid folder:read permissions that should not apply to those with alert.provisioning:read.
	folders, err := service.folderService.GetFolders(ctx, fq)
	if err != nil {
		return nil, err
	}
	folderUidToFullpath := make(map[string]string)
	for _, folder := range folders {
		folderUidToFullpath[folder.UID] = folder.Fullpath
	}

	result := make([]models.AlertRuleGroupWithFolderFullpath, 0)
	for groupKey, rules := range groups {
		fullpath, ok := folderUidToFullpath[groupKey.NamespaceUID]
		if !ok {
			return nil, fmt.Errorf("cannot find full path for folder with uid '%s'", groupKey.NamespaceUID)
		}
		result = append(result, models.NewAlertRuleGroupWithFolderFullpathFromRulesGroup(groupKey, rules, fullpath))
	}

	// Return results in a stable manner.
	models.SortAlertRuleGroupWithFolderTitle(result)
	return result, nil
}

// syncRuleGroupFields synchronizes calculated fields across multiple rules in a group.
func syncGroupRuleFields(group *models.AlertRuleGroup, orgID int64) *models.AlertRuleGroup {
	for i := range group.Rules {
		group.Rules[i].IntervalSeconds = group.Interval
		group.Rules[i].RuleGroup = group.Title
		group.Rules[i].NamespaceUID = group.FolderUID
		group.Rules[i].OrgID = orgID
		group.Rules[i].RuleGroupIndex = i
	}
	return group
}

// makeInsertRules converts a slice of AlertRule pointers to InsertRule, removing nils and adding version message.
func makeInsertRules(ptrs []*models.AlertRule, versionMessage string) []models.InsertRule {
	result := make([]models.InsertRule, 0, len(ptrs))
	for _, ptr := range ptrs {
		if ptr != nil {
			result = append(result, models.InsertRule{
				AlertRule: *ptr,
				Message:   versionMessage,
			})
		}
	}
	return result
}

func (service *AlertRuleService) checkGroupLimits(group models.AlertRuleGroup) error {
	if service.rulesPerRuleGroupLimit > 0 && int64(len(group.Rules)) > service.rulesPerRuleGroupLimit {
		service.log.Warn("Large rule group was edited. Large groups are discouraged and may be rejected in the future.",
			"limit", service.rulesPerRuleGroupLimit,
			"actual", len(group.Rules),
			"group", group.Title,
		)
	}

	return nil
}

// ensureNamespace ensures that the rule has a valid namespace UID.
// If the rule does not have a namespace UID or the namespace (folder) does not exist it will return an error.
// If the folder is managed by a manager, it will also return an error.
func (service *AlertRuleService) ensureNamespace(ctx context.Context, user identity.Requester, orgID int64, namespaceUID string) error {
	if namespaceUID == "" {
		return fmt.Errorf("%w: folderUID must be set", models.ErrAlertRuleFailedValidation)
	}
	if folder.IsRootFolderUID(namespaceUID) {
		return fmt.Errorf("%w: folderUID cannot be the root folder", models.ErrAlertRuleFailedValidation)
	}

	if service.folderService == nil {
		// folder service is nil when this is called during file provisioning,
		// which already creates the folder if it does not exist
		return nil
	}

	// ensure the namespace exists
	f, err := service.folderService.Get(ctx, &folder.GetFolderQuery{
		OrgID:        orgID,
		UID:          &namespaceUID,
		SignedInUser: user,
	})
	if err != nil || f == nil {
		if errors.Is(err, dashboards.ErrFolderNotFound) {
			return fmt.Errorf("%w: folder does not exist", models.ErrAlertRuleFailedValidation)
		}
		return err
	}

	// check if the folder is managed by a manager
	if err := models.NewNamespace(f).ValidateForRuleStorage(); err != nil {
		return fmt.Errorf("%w: %s", models.ErrAlertRuleFailedValidation, err)
	}

	return nil
}

func userUidOrFallback(user identity.Requester) *models.UserUID {
	userUID := models.NewUserUID(user)
	if user == nil {
		return &models.FileProvisioningUserUID
	}
	return userUID
}
