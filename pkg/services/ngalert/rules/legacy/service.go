package legacy

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
	"uuid"

	"github.com/grafana/grafana/pkg/apimachinery/errutil"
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
	provenancestore "github.com/grafana/grafana/pkg/services/ngalert/store/provenance"
	rulestore "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/services/quota"
	"github.com/grafana/grafana/pkg/util"
)

type ruleAccessControlService interface {
	AuthorizeRuleGroupWrite(ctx context.Context, user identity.Requester, change *ngrulesvc.GroupDelta) error
	AuthorizeNotificationSettings(ctx context.Context, user identity.Requester, receivers []accesscontrol.ReceiverRef) error
	AuthorizeRuleRead(ctx context.Context, user identity.Requester, rule *models.AlertRule) error
	// CanReadAllRules returns true if the user has full access to read rules via provisioning API and bypass regular checks
	CanReadAllRules(ctx context.Context, user identity.Requester) (bool, error)
	// CanWriteAllRules returns true if the user has full access to write rules via provisioning API and bypass regular checks
	CanWriteAllRules(ctx context.Context, user identity.Requester) (bool, error)
	// CanSetProvisioningStatus returns true if the user may change the provenance of rules.
	CanSetProvisioningStatus(ctx context.Context, user identity.Requester) (bool, error)
	HasAccessInFolder(ctx context.Context, user identity.Requester, folder models.Namespaced) (bool, error)
}

var errProvenanceReleaseNotAllowed = errutil.NewBase(errutil.StatusConflict, "alerting.provenanceReleaseNotAllowed").MustTemplate(
	"cannot remove provenance from a rule managed by '{{ .Public.StoredManager }}': it is backed by an external source of truth",
	errutil.WithPublic("cannot remove provenance from a rule managed by '{{ .Public.StoredManager }}': it is backed by an external source of truth"),
)

// TransactionManager represents the ability to issue and close transactions through contexts.
type TransactionManager interface {
	InTransaction(ctx context.Context, work func(ctx context.Context) error) error
}

// QuotaChecker represents the ability to evaluate whether quotas are met.
//
//go:generate mockery --name QuotaChecker --structname MockQuotaChecker --inpackage --filename quota_checker_mock.go --with-expecter
type QuotaChecker interface {
	CheckQuotaReached(ctx context.Context, target quota.TargetSrv, scopeParams *quota.ScopeParameters) (bool, error)
}

type NotificationSettingsValidatorProvider interface {
	Validator(ctx context.Context, orgID int64) (notifier.NotificationSettingsValidator, error)
}

// RuleStore represents the ability to persist and query alert rules.
type RuleStore interface {
	rulestore.RuleReader
	rulestore.RulePageReader
	rulestore.RuleWriter
	rulestore.RuleVersionReader
	rulestore.StatusWriter
	// ValidateAlertRuleForWrite runs the store's own write-time checks without writing.
	ValidateAlertRuleForWrite(rule models.AlertRule) error
}

type ProvenanceStore interface {
	provenancestore.ProvenanceReader
	provenancestore.ProvenanceWriter
	provenancestore.ManagerPropertiesStore
	provenancestore.SourceURLStore
}

type legacyRuleService struct {
	defaultIntervalSeconds int64
	ruleStore              RuleStore
	provenanceStore        ProvenanceStore
	folderService          folder.Service
	quotas                 QuotaChecker
	xact                   TransactionManager
	log                    log.Logger
	nsValidatorProvider    NotificationSettingsValidatorProvider
	authz                  ruleAccessControlService
	ruleValidator          RuleMutationValidator
}

func newLegacyRuleService(ruleStore RuleStore,
	provenanceStore ProvenanceStore,
	folderService folder.Service,
	quotas QuotaChecker,
	xact TransactionManager,
	defaultIntervalSeconds int64,
	log log.Logger,
	ns NotificationSettingsValidatorProvider,
	authz RuleAccessControlService,
	ruleValidator RuleMutationValidator,
) *legacyRuleService {
	return &legacyRuleService{
		defaultIntervalSeconds: defaultIntervalSeconds,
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

// ListRuleStringFilter provides filtering options for string fields in rules such as group and namespace (folder) uid
type ListRuleStringFilter struct {
	Exists  *bool
	Include []string
	Exclude []string
}

type ListRuleBoolFilter struct {
	Value *bool
}

type ListAlertRulesOptions struct {
	RuleType      models.RuleTypeFilter
	Limit         int64
	ContinueToken string
	// RuleUIDs restricts the results to rules with these UIDs (metadata.name).
	RuleUIDs                  []string
	GroupFilter               ListRuleStringFilter
	FolderFilter              ListRuleStringFilter
	TitleFilter               ListRuleStringFilter
	PausedFilter              ListRuleBoolFilter
	DashboardFilter           ListRuleStringFilter
	PanelIDFilter             ListRuleStringFilter
	NotificationTypeFilter    ListRuleStringFilter
	ReceiverFilter            ListRuleStringFilter
	RoutingTreeFilter         ListRuleStringFilter
	MetricFilter              ListRuleStringFilter
	TargetDatasourceUIDFilter ListRuleStringFilter
	DatasourceUIDs            []string
	SearchTitle               string
	StateFilter               ListRuleStringFilter
	HealthFilter              ListRuleStringFilter
}

// extractSingleValue returns the single value from a ListRuleStringFilter's Include or Exclude slice,
// returning an error when the slice has more than one entry. Field selectors only support
// equality and inequality, so multiple `=` or multiple `!=` requirements for the same field are
// not meaningful for field-selector-derived filters. Empty slice returns an empty string.
func extractSingleValue(values []string, field, side string) (string, error) {
	switch len(values) {
	case 0:
		return "", nil
	case 1:
		return values[0], nil
	default:
		return "", fmt.Errorf("%s only accepts a single %s value, got %d", field, side, len(values))
	}
}

// unwrapSingleStringFilter resolves a ListRuleStringFilter to scalar (include, exclude) string values,
// returning an error when either side has more than one entry.
func unwrapSingleStringFilter(filter ListRuleStringFilter, field string) (include, exclude string, err error) {
	include, err = extractSingleValue(filter.Include, field, "include")
	if err != nil {
		return "", "", err
	}
	exclude, err = extractSingleValue(filter.Exclude, field, "exclude")
	if err != nil {
		return "", "", err
	}
	return include, exclude, nil
}

// unwrapSingleInt64Filter resolves a ListRuleStringFilter to scalar (include, exclude) int64 values,
// returning an error when either side has more than one entry or fails to parse as int64.
func unwrapSingleInt64Filter(filter ListRuleStringFilter, field string) (include, exclude int64, err error) {
	includeStr, excludeStr, err := unwrapSingleStringFilter(filter, field)
	if err != nil {
		return 0, 0, err
	}
	if includeStr != "" {
		include, err = strconv.ParseInt(includeStr, 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid include value for %s: %w", field, err)
		}
	}
	if excludeStr != "" {
		exclude, err = strconv.ParseInt(excludeStr, 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid exclude value for %s: %w", field, err)
		}
	}
	return include, exclude, nil
}

// scalarFieldSelectorFilters collapses every field-selector-backed filter on opts into the
// scalar query fields the rule store accepts. It enforces the single-value rule for each
// (filter, side) pair.
type scalarFieldSelectorFilters struct {
	titleInclude, titleExclude         string
	dashboardInclude, dashboardExclude string
	panelIDInclude, panelIDExclude     int64
	notifTypeInclude, notifTypeExclude string
	receiverInclude, receiverExclude   string
	routingInclude, routingExclude     string
	metricInclude, metricExclude       string
	targetDSInclude, targetDSExclude   string
}

func resolveFieldSelectorFilters(opts ListAlertRulesOptions) (scalarFieldSelectorFilters, error) {
	var f scalarFieldSelectorFilters
	var err error
	if f.titleInclude, f.titleExclude, err = unwrapSingleStringFilter(opts.TitleFilter, "spec.title"); err != nil {
		return f, err
	}
	if f.dashboardInclude, f.dashboardExclude, err = unwrapSingleStringFilter(opts.DashboardFilter, "spec.panelRef.dashboardUID"); err != nil {
		return f, err
	}
	if f.panelIDInclude, f.panelIDExclude, err = unwrapSingleInt64Filter(opts.PanelIDFilter, "spec.panelRef.panelID"); err != nil {
		return f, err
	}
	if f.notifTypeInclude, f.notifTypeExclude, err = unwrapSingleStringFilter(opts.NotificationTypeFilter, "spec.notificationSettings.type"); err != nil {
		return f, err
	}
	if f.receiverInclude, f.receiverExclude, err = unwrapSingleStringFilter(opts.ReceiverFilter, "spec.notificationSettings.receiver"); err != nil {
		return f, err
	}
	if f.routingInclude, f.routingExclude, err = unwrapSingleStringFilter(opts.RoutingTreeFilter, "spec.notificationSettings.routingTree"); err != nil {
		return f, err
	}
	if f.metricInclude, f.metricExclude, err = unwrapSingleStringFilter(opts.MetricFilter, "spec.metric"); err != nil {
		return f, err
	}
	if f.targetDSInclude, f.targetDSExclude, err = unwrapSingleStringFilter(opts.TargetDatasourceUIDFilter, "spec.targetDatasourceUID"); err != nil {
		return f, err
	}
	return f, nil
}

func (service *legacyRuleService) ListAlertRules(ctx context.Context, user identity.Requester, opts ListAlertRulesOptions) (rules []*models.AlertRule, managerPropsMap map[string]utils.ManagerProperties, nextToken string, err error) {
	f, err := resolveFieldSelectorFilters(opts)
	if err != nil {
		return nil, nil, "", err
	}
	q := models.ListAlertRulesExtendedQuery{
		ListAlertRulesQuery: models.ListAlertRulesQuery{
			OrgID:                            user.GetOrgID(),
			RuleUIDs:                         opts.RuleUIDs,
			RuleGroups:                       opts.GroupFilter.Include,
			ExcludeRuleGroups:                opts.GroupFilter.Exclude,
			RuleGroupExists:                  opts.GroupFilter.Exists,
			ExcludeNamespaceUIDs:             opts.FolderFilter.Exclude,
			TitleExact:                       f.titleInclude,
			ExcludeTitle:                     f.titleExclude,
			IsPaused:                         opts.PausedFilter.Value,
			DashboardUID:                     f.dashboardInclude,
			ExcludeDashboardUID:              f.dashboardExclude,
			PanelID:                          f.panelIDInclude,
			ExcludePanelID:                   f.panelIDExclude,
			NotificationSettingsType:         models.NotificationSettingsType(f.notifTypeInclude),
			ExcludeNotificationSettingsType:  models.NotificationSettingsType(f.notifTypeExclude),
			ReceiverName:                     f.receiverInclude,
			ExcludeReceiverName:              f.receiverExclude,
			RoutingPolicyExact:               f.routingInclude,
			ExcludeRoutingPolicy:             f.routingExclude,
			RecordMetricExact:                f.metricInclude,
			ExcludeRecordMetric:              f.metricExclude,
			RecordTargetDatasourceUIDExact:   f.targetDSInclude,
			ExcludeRecordTargetDatasourceUID: f.targetDSExclude,
			DataSourceUIDs:                   opts.DatasourceUIDs,
			SearchTitle:                      opts.SearchTitle,
		},
		RuleType:       opts.RuleType,
		Limit:          opts.Limit,
		ContinueToken:  opts.ContinueToken,
		States:         opts.StateFilter.Include,
		ExcludeStates:  opts.StateFilter.Exclude,
		Healths:        opts.HealthFilter.Include,
		ExcludeHealths: opts.HealthFilter.Exclude,
	}

	can, err := service.authz.CanReadAllRules(ctx, user)
	if err != nil {
		return nil, nil, "", err
	}
	// If user does not have blanket privilege to read rules, filter to only folders they have rule access to
	if !can {
		fq := folder.GetFoldersQuery{
			OrgID:        user.GetOrgID(),
			SignedInUser: user,
			// Only folder UID and per-folder access are used below; serve
			// from the search index rather than a full-object folder list.
			MetadataOnly: true,
		}
		folders, err := service.folderService.GetFolders(ctx, fq)
		if err != nil {
			return nil, nil, "", err
		}
		folderUIDs := make([]string, 0, len(folders))
		for _, f := range folders {
			access, err := service.authz.HasAccessInFolder(ctx, user, models.NewNamespace(f))
			if err != nil {
				return nil, nil, "", err
			}
			if access {
				folderUIDs = append(folderUIDs, f.UID)
			}
		}
		// Intersect accessible folders with any requested folder filter
		if len(opts.FolderFilter.Include) > 0 {
			requestedSet := make(map[string]struct{}, len(opts.FolderFilter.Include))
			for _, uid := range opts.FolderFilter.Include {
				requestedSet[uid] = struct{}{}
			}
			filtered := folderUIDs[:0]
			for _, uid := range folderUIDs {
				if _, ok := requestedSet[uid]; ok {
					filtered = append(filtered, uid)
				}
			}
			q.NamespaceUIDs = filtered
		} else {
			q.NamespaceUIDs = folderUIDs
		}
		if len(q.NamespaceUIDs) == 0 {
			return nil, map[string]utils.ManagerProperties{}, "", nil
		}
	} else if len(opts.FolderFilter.Include) > 0 {
		q.NamespaceUIDs = opts.FolderFilter.Include
	}

	rules, nextToken, err = service.ruleStore.ListAlertRulesPaginated(ctx, &q)
	if err != nil {
		return nil, nil, "", err
	}
	managerPropsMap = make(map[string]utils.ManagerProperties)
	if len(rules) > 0 {
		resourceType := rules[0].ResourceType()
		managerPropsMap, err = service.provenanceStore.GetAllManagerProperties(ctx, user.GetOrgID(), resourceType)
		if err != nil {
			return nil, nil, "", err
		}
	}

	return rules, managerPropsMap, nextToken, nil
}

func (service *legacyRuleService) getAlertRuleAuthorized(ctx context.Context, user identity.Requester, ruleUID string) (models.AlertRule, error) {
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

func (service *legacyRuleService) GetAlertRule(ctx context.Context, user identity.Requester, ruleUID string) (models.AlertRule, utils.ManagerProperties, error) {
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

// GetAlertRuleVersions returns the version history of a single alert rule identified by UID.
// The caller must already have read access to the rule; this is verified via getAlertRuleAuthorized.
// Versions are returned in the order provided by the underlying store (newest first).
func (service *legacyRuleService) GetAlertRuleVersions(ctx context.Context, user identity.Requester, ruleUID string) ([]*models.AlertRuleVersion, error) {
	rule, err := service.getAlertRuleAuthorized(ctx, user, ruleUID)
	if err != nil {
		return nil, err
	}
	return service.ruleStore.GetAlertRuleVersions(ctx, user.GetOrgID(), rule.GUID)
}

// GetDeletedAlertRules returns rules that have been soft-deleted in the user's organization.
// The result is filtered to namespaces the user can access when they don't have blanket read access.
func (service *legacyRuleService) GetDeletedAlertRules(ctx context.Context, user identity.Requester) ([]*models.AlertRule, error) {
	rules, err := service.ruleStore.ListDeletedRules(ctx, user.GetOrgID())
	if err != nil {
		return nil, err
	}

	canReadAll, err := service.authz.CanReadAllRules(ctx, user)
	if err != nil {
		return nil, err
	}
	if canReadAll {
		return rules, nil
	}

	// Filter to namespaces the user can read rules in. Deleted rules retain their last known
	// namespace UID, so we use the same folder-access check used by ListAlertRules.
	allowed := make(map[string]bool)
	filtered := rules[:0]
	for _, r := range rules {
		ns := r.NamespaceUID
		access, ok := allowed[ns]
		if !ok {
			access, err = service.authz.HasAccessInFolder(ctx, user, models.NewNamespaceUID(ns))
			if err != nil {
				return nil, err
			}
			allowed[ns] = access
		}
		if access {
			filtered = append(filtered, r)
		}
	}
	return filtered, nil
}

// WriteOptions controls how CreateAlertRule and UpdateAlertRule write a rule.
type WriteOptions struct {
	// DryRun validates and authorizes the write and returns the would-be result, but writes nothing.
	DryRun bool
	// GroupWrites is set when the caller writes the rule's group itself. The rule's interval is then
	// the group's interval and is stored as given.
	GroupWrites bool
	// Message is stored with the rule version that the write creates.
	Message string
	// ReleaseManager is set when an update explicitly asks for the rule to become unmanaged.
	ReleaseManager bool
}

// CreateAlertRule creates a new alert rule. For normal rule groups, unless opts.GroupWrites is set,
// this function will ignore any interval that is set in the rule struct and use the already existing
// group interval or the default one.
func (service *legacyRuleService) CreateAlertRule(ctx context.Context, user identity.Requester, rule models.AlertRule, manager utils.ManagerProperties, opts WriteOptions) (models.AlertRule, error) {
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
		delta, err := ngrulesvc.CalculateRuleCreate(ctx, service.ruleStore, &rule)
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
	if rule.RuleGroup != "" && !opts.GroupWrites {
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
	if opts.DryRun {
		return service.dryRunCreate(ctx, user, rule)
	}
	err = service.xact.InTransaction(ctx, func(ctx context.Context) error {
		ids, err := service.ruleStore.InsertAlertRules(ctx, userUidOrFallback(user), []models.InsertRule{
			{
				AlertRule: rule,
				Message:   opts.Message,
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
				rule.Version = 1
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

		if err = service.provenanceStore.SetManagerProperties(ctx, &rule, rule.OrgID, manager); err != nil {
			return err
		}
		// The provenance row is written above, and the source URL is stored on it.
		return service.persistSourceURL(ctx, &rule)
	})
	if err != nil {
		return models.AlertRule{}, err
	}
	return rule, nil
}

// persistSourceURL writes the rule's source URL when the caller set the write-intent pointer. A nil pointer is not a
// write, and an empty URL clears the stored one. The URL is kept on the provenance row, not on alert_rule.
func (service *legacyRuleService) persistSourceURL(ctx context.Context, rule *models.AlertRule) error {
	if rule.SourceURL == nil {
		return nil
	}
	return service.provenanceStore.SetSourceURL(ctx, rule, rule.OrgID, *rule.SourceURL)
}

// attachSourceURL sets the stored source URL on the rule. A rule without one keeps a nil SourceURL.
func (service *legacyRuleService) attachSourceURL(ctx context.Context, orgID int64, rule *models.AlertRule) error {
	sourceURL, err := service.provenanceStore.GetSourceURL(ctx, rule, orgID)
	if err != nil {
		return err
	}
	if sourceURL != "" {
		rule.SourceURL = &sourceURL
	}
	return nil
}

// attachSourceURLs sets the stored source URLs on the rules in one lookup. Rules without one keep a nil SourceURL.
func (service *legacyRuleService) attachSourceURLs(ctx context.Context, orgID int64, rules []*models.AlertRule) error {
	if len(rules) == 0 {
		return nil
	}
	uids := make([]string, 0, len(rules))
	for _, rule := range rules {
		uids = append(uids, rule.UID)
	}
	urls, err := service.provenanceStore.GetSourceURLsByUIDs(ctx, orgID, (&models.AlertRule{}).ResourceType(), uids)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if sourceURL, ok := urls[rule.UID]; ok && sourceURL != "" {
			rule.SourceURL = &sourceURL
		}
	}
	return nil
}

// dryRunCreate makes the checks a create makes while writing, without writing, and returns the would-be rule.
func (service *legacyRuleService) dryRunCreate(ctx context.Context, user identity.Requester, rule models.AlertRule) (models.AlertRule, error) {
	// A real create checks the quota after inserting, inside the transaction. Rolling back a
	// trial insert is not safe: when the rule store routes to another database it does not
	// join this transaction. So check the quota against the rules that exist now.
	if err := service.checkLimitsTransactionCtx(ctx, user); err != nil {
		return models.AlertRule{}, err
	}
	// The insert would fail on the (org_id, uid) unique key, and nothing else checks for it.
	switch _, err := service.ruleStore.GetAlertRuleByUID(ctx, &models.GetAlertRuleByUIDQuery{OrgID: rule.OrgID, UID: rule.UID}); {
	case err == nil:
		return models.AlertRule{}, models.ErrAlertRuleConflict(rule.UID, rule.OrgID, errors.New("a rule with this UID already exists"))
	case !errors.Is(err, models.ErrAlertRuleNotFound):
		return models.AlertRule{}, err
	}
	rule.Version = 1
	if err := service.ruleStore.ValidateAlertRuleForWrite(rule); err != nil {
		return models.AlertRule{}, err
	}
	rule.GUID = uuid.NewV4().String()
	rule.UpdatedBy = userUidOrFallback(user)
	return rule, nil
}

// keepStoredFields copies onto rule the fields that a single-rule update doesn't change.
func keepStoredFields(rule *models.AlertRule, storedRule *models.AlertRule, opts WriteOptions) {
	rule.ID = storedRule.ID
	// Normal rule groups share an interval, so single-rule updates can't change it, unless the caller
	// writes the whole group. NoGroup rules each live in their own sentinel group, so per-rule
	// interval changes are allowed.
	if !models.IsNoGroupRuleGroup(storedRule.RuleGroup) && !opts.GroupWrites {
		rule.IntervalSeconds = storedRule.IntervalSeconds
	}

	// Currently metadata contains only editor settings, so we can just copy it.
	// If we add more fields to metadata, we might need to handle them separately,
	// and/or merge or update their values.
	if rule.Metadata == (models.AlertRuleMetadata{}) {
		rule.Metadata = storedRule.Metadata
	}
}

// UpdateAlertRule updates an alert rule.
// opts.ReleaseManager reports that the request explicitly asks for the rule to become unmanaged (see managerReleaseRequested);
// only then may an update with no manager reset a managed rule.
// With opts.DryRun the update is validated and authorized and the would-be result returned, but nothing is written.
func (service *legacyRuleService) UpdateAlertRule(ctx context.Context, user identity.Requester, rule models.AlertRule, manager utils.ManagerProperties, opts WriteOptions) (models.AlertRule, error) {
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
		// A rule written through the rules API always carries its paused state.
		delta, err := ngrulesvc.CalculateRuleUpdate(ctx, service.ruleStore, &models.AlertRuleWithOptionals{AlertRule: rule, HasPause: true})
		if err != nil {
			return models.AlertRule{}, err
		}
		if err = service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
			return models.AlertRule{}, err
		}
		if delta.IsEmpty() {
			write, err := service.prepareNoopUpdate(ctx, user, rule, delta, opts.ReleaseManager)
			if err != nil {
				return models.AlertRule{}, err
			}
			if !write {
				// The source URL is not part of the rule diff, so a URL-only change is stored without writing the rule.
				if !dryRun {
					if err := service.persistSourceURL(ctx, &rule); err != nil {
						return models.AlertRule{}, err
					}
				}
				return rule, nil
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
	if err := checkUpdatePreconditions(rule, storedRule); err != nil {
		return models.AlertRule{}, err
	}
	storedManager, err := service.provenanceStore.GetManagerProperties(ctx, storedRule, storedRule.OrgID)
	if err != nil {
		return models.AlertRule{}, err
	}
	if err := service.checkUpdateManager(ctx, user, storedManager, manager, opts.ReleaseManager); err != nil {
		return models.AlertRule{}, err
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
	keepStoredFields(&rule, storedRule, opts)

	err = rule.SetDashboardAndPanelFromAnnotations()
	if err != nil {
		return models.AlertRule{}, err
	}
	if err := service.validateRuleMutations(ctx, []*models.AlertRule{&rule}, manager); err != nil {
		return models.AlertRule{}, err
	}
	if opts.DryRun {
		if err := service.ruleStore.ValidateAlertRuleForWrite(rule); err != nil {
			return models.AlertRule{}, err
		}
		rule.UpdatedBy = userUidOrFallback(user)
		return rule, nil
	}
	err = service.xact.InTransaction(ctx, func(ctx context.Context) error {
		// Title conflict avoidance can mutate Existing, so retries must start from the same baseline.
		existing := storedRule.Copy()
		err := service.ruleStore.UpdateAlertRules(ctx, userUidOrFallback(user), []models.UpdateRule{
			{
				Existing: existing,
				New:      rule,
				Message:  opts.Message,
			},
		})
		if err != nil {
			return err
		}
		if err := service.provenanceStore.SetManagerProperties(ctx, &rule, rule.OrgID, manager); err != nil {
			return err
		}
		return service.persistSourceURL(ctx, &rule)
	})
	if err != nil {
		return models.AlertRule{}, err
	}
	return rule, err
}

func checkNoopUpdatePreconditions(rule models.AlertRule, delta *ngrulesvc.GroupDelta) error {
	for _, group := range delta.AffectedGroups {
		for _, existing := range group {
			if existing.GetKey() == rule.GetKey() {
				if err := checkUpdatePreconditions(rule, existing); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// prepareNoopUpdate checks an update that changes nothing in the rule and reports whether it must still be written.
// That is the case only when it releases the rule's manager: the rule is then added to delta.Update and the user must
// be allowed to update it, even though nothing else changes.
func (service *legacyRuleService) prepareNoopUpdate(ctx context.Context, user identity.Requester, rule models.AlertRule, delta *ngrulesvc.GroupDelta, releaseManager bool) (bool, error) {
	if err := checkNoopUpdatePreconditions(rule, delta); err != nil {
		return false, err
	}
	released, err := service.noopUpdateReleasesManager(ctx, rule, delta, releaseManager)
	if err != nil || !released {
		return false, err
	}
	if err := service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
		return false, err
	}
	return true, nil
}

// noopUpdateReleasesManager reports whether an unchanged rule is managed and the update releases it. If so, it adds
// the rule to delta.Update.
func (service *legacyRuleService) noopUpdateReleasesManager(ctx context.Context, rule models.AlertRule, delta *ngrulesvc.GroupDelta, releaseManager bool) (bool, error) {
	if !releaseManager {
		return false, nil
	}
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
	if storedManager.Kind == utils.ManagerKindUnknown {
		return false, nil
	}
	delta.Update = append(delta.Update, ngrulesvc.RuleDelta{Existing: existing, New: &rule})
	return true, nil
}

// checkUpdateManager returns an error if a rule managed by stored cannot be updated by incoming.
// A different manager is refused, except that an explicit release to unmanaged is allowed from API-sourced managers
// for users who may set the provisioning status.
func (service *legacyRuleService) checkUpdateManager(ctx context.Context, user identity.Requester, stored, incoming utils.ManagerProperties, releaseManager bool) error {
	if stored.Kind == incoming.Kind || stored.Kind == utils.ManagerKindUnknown {
		return nil
	}
	if !releaseManager || incoming.Kind != utils.ManagerKindUnknown {
		return validation.MakeErrRuleProvenanceMismatch("update", stored, incoming)
	}
	if !validation.CanUpdateManagerInRuleGroup(stored, incoming) {
		return errProvenanceReleaseNotAllowed.Build(errutil.TemplateData{
			Public: map[string]any{"StoredManager": validation.ManagerKindName(stored.Kind)},
		})
	}
	ok, err := service.authz.CanSetProvisioningStatus(ctx, user)
	if err != nil {
		return err
	}
	if !ok {
		return validation.MakeErrProvenanceChangeNotAllowedWithReason(models.ManagerPropertiesToProvenance(stored), models.ProvenanceNone, "missing permission")
	}
	return nil
}

func checkUpdatePreconditions(rule models.AlertRule, stored *models.AlertRule) error {
	if rule.Version != 0 && rule.Version != stored.Version {
		return fmt.Errorf("%w: alert rule UID %s version %d does not match %d", rulestore.ErrOptimisticLock, rule.UID, rule.Version, stored.Version)
	}
	if rule.GUID != "" && rule.GUID != stored.GUID {
		return fmt.Errorf("%w: alert rule UID %s has been replaced", rulestore.ErrOptimisticLock, rule.UID)
	}
	return nil
}

// DeleteAlertRule deletes an alert rule. With dryRun the delete is authorized but nothing is written.
func (service *legacyRuleService) DeleteAlertRule(ctx context.Context, user identity.Requester, ruleUID string, manager utils.ManagerProperties, dryRun bool) error {
	rule := &models.AlertRule{
		OrgID: user.GetOrgID(),
		UID:   ruleUID,
	}
	if err := service.checkDeleteProvenance(ctx, rule, manager); err != nil {
		return err
	}

	can, err := service.authz.CanWriteAllRules(ctx, user)
	if err != nil {
		return err
	}
	found, err := service.authorizeDelete(ctx, user, rule, can)
	if err != nil {
		return err
	}
	if !found || dryRun {
		return nil
	}

	// The single delete is idempotent, and doesn't error when deleting a group that already doesn't exist.
	// This is different from deleting groups. We delete the rules directly rather than persisting a delta here to keep the semantics the same.
	// TODO: Either persist a delta here as a breaking change, or deprecate this endpoint in favor of the group endpoint.
	return service.deleteRules(ctx, user, rule)
}

// DeleteAlertRules deletes all the given rules in one transaction. Provenance and authorization are checked for every
// rule before anything is deleted, so a single failure rejects the whole batch. Rules that no longer exist are skipped.
// managers maps a rule UID to the manager the caller is acting as. Every UID goes into the store's IN (...) clauses,
// so callers must keep batches small enough for the database's bound-variable limit (32766 for SQLite).
// With dryRun every rule is checked but nothing is deleted.
func (service *legacyRuleService) DeleteAlertRules(ctx context.Context, user identity.Requester, rules []*models.AlertRule, managers map[string]utils.ManagerProperties, dryRun bool) error {
	if len(rules) == 0 {
		return nil
	}
	can, err := service.authz.CanWriteAllRules(ctx, user)
	if err != nil {
		return err
	}
	targets := make([]*models.AlertRule, 0, len(rules))
	for _, rule := range rules {
		if err := service.checkDeleteProvenance(ctx, rule, managers[rule.UID]); err != nil {
			return err
		}
		found, err := service.authorizeDelete(ctx, user, rule, can)
		if err != nil {
			return err
		}
		if found {
			targets = append(targets, rule)
		}
	}
	if dryRun {
		return nil
	}
	return service.deleteRules(ctx, user, targets...)
}

// checkDeleteProvenance returns an error if the stored manager of the rule does not allow the given manager to delete it.
func (service *legacyRuleService) checkDeleteProvenance(ctx context.Context, rule *models.AlertRule, manager utils.ManagerProperties) error {
	storedManager, err := service.provenanceStore.GetManagerProperties(ctx, rule, rule.OrgID)
	if err != nil {
		return err
	}
	if !validation.CanUpdateManagerInRuleGroup(storedManager, manager) {
		return validation.MakeErrRuleProvenanceMismatch("delete", storedManager, manager)
	}
	return nil
}

// authorizeDelete checks that the user may delete the rule. canWriteAll is the result of authz.CanWriteAllRules.
// It returns false if the rule no longer exists, so that non-admin users get the same idempotent behaviour as admins.
func (service *legacyRuleService) authorizeDelete(ctx context.Context, user identity.Requester, rule *models.AlertRule, canWriteAll bool) (bool, error) {
	if canWriteAll {
		return true, nil
	}
	delta, err := ngrulesvc.CalculateRuleDelete(ctx, service.ruleStore, rule.GetKey())
	if err != nil {
		if errors.Is(err, models.ErrAlertRuleNotFound) {
			return false, nil
		}
		return false, err
	}
	if err = service.authz.AuthorizeRuleGroupWrite(ctx, user, delta); err != nil {
		return false, err
	}
	return true, nil
}

// checkLimitsTransactionCtx checks whether the current transaction (as identified by the ctx) breaches configured alert rule limits.
func (service *legacyRuleService) checkLimitsTransactionCtx(ctx context.Context, user identity.Requester) error {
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

// deleteRules deletes a set of target rules and associated data in a single transaction, while checking for database consistency.
func (service *legacyRuleService) deleteRules(ctx context.Context, user identity.Requester, targets ...*models.AlertRule) error {
	uids := make([]string, 0, len(targets))
	for _, tgt := range targets {
		if tgt != nil {
			uids = append(uids, tgt.UID)
		}
	}
	if len(uids) == 0 {
		return nil
	}
	return service.xact.InTransaction(ctx, func(ctx context.Context) error {
		if err := service.ruleStore.DeleteAlertRulesByUID(ctx, user.GetOrgID(), models.NewUserUID(user), false, uids...); err != nil {
			return err
		}
		for _, uid := range uids {
			if err := service.provenanceStore.DeleteProvenance(ctx, &models.AlertRule{UID: uid}, user.GetOrgID()); err != nil {
				// We failed to clean up the record, but this doesn't break things. Log it and move on.
				service.log.Warn("Failed to delete provenance record for rule", "uid", uid, "error", err)
			}
		}
		return nil
	})
}

// ensureNamespace ensures that the rule has a valid namespace UID.
// If the rule does not have a namespace UID or the namespace (folder) does not exist it will return an error.
// If the folder is managed by a manager, it will also return an error.
func (service *legacyRuleService) ensureNamespace(ctx context.Context, user identity.Requester, orgID int64, namespaceUID string) error {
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

func (s *legacyRuleService) saveAlertRuleStatus(ctx context.Context, orgID int64, ruleUID string, data []byte) error {
	return s.ruleStore.SaveAlertRuleStatus(ctx, orgID, ruleUID, data)
}
