package legacy

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/expr"

	prom_model "github.com/prometheus/common/model"

	"github.com/grafana/grafana/apps/alerting/rules/pkg/apis/alerting/v1beta1"
	"github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
)

var (
	ErrNotAlertingRule = fmt.Errorf("rule is not a alerting rule")
)

var alertRuleKind = v1beta1.AlertRuleKind()

// alertRuleTypeMeta is the TypeMeta the registry derives for the AlertRule resource.
func alertRuleTypeMeta() metav1.TypeMeta {
	return metav1.TypeMeta{
		Kind:       alertRuleKind.Kind(),
		APIVersion: alertRuleKind.Group() + "/" + alertRuleKind.Version(),
	}
}

func AlertRuleToK8s(
	orgID int64,
	rule *ngmodels.AlertRule,
	managerProps utils.ManagerProperties,
	namespaceMapper request.NamespaceMapper,
) (*v1beta1.AlertRule, error) {
	if rule.Type() != ngmodels.RuleTypeAlerting {
		return nil, ErrNotAlertingRule
	}
	interval, err := prom_model.ParseDuration(fmt.Sprintf("%ds", rule.IntervalSeconds))
	if err != nil {
		return nil, fmt.Errorf("failed to parse interval: %w", err)
	}
	noDataState, err := ConvertToK8sNoDataState(rule.NoDataState)
	if err != nil {
		return nil, err
	}

	execErrState, err := ConvertToK8sExecErrState(rule.ExecErrState)
	if err != nil {
		return nil, err
	}

	k8sRule := &v1beta1.AlertRule{
		// The apiserver converts the object to the requested version, which
		// starts from the version named here.
		TypeMeta: alertRuleTypeMeta(),
		ObjectMeta: metav1.ObjectMeta{
			Name:            rule.UID,
			UID:             types.UID(rule.GUID),
			Namespace:       namespaceMapper(orgID),
			ResourceVersion: fmt.Sprint(rule.Version),
			Generation:      rule.Version,
			Labels:          make(map[string]string),
		},
		Spec: v1beta1.AlertRuleSpec{
			Title:       rule.Title,
			Expressions: make(v1beta1.AlertRuleExpressionMap),
			Trigger: v1beta1.AlertRuleIntervalTrigger{
				Interval: v1beta1.AlertRulePromDuration(interval.String()),
			},
			Labels:                      make(map[string]v1beta1.AlertRuleTemplateString),
			Annotations:                 make(map[string]v1beta1.AlertRuleTemplateString),
			NoDataState:                 noDataState,
			ExecErrState:                execErrState,
			MissingSeriesEvalsToResolve: rule.MissingSeriesEvalsToResolve,
		},
	}

	if rule.IsPaused {
		k8sRule.Spec.Paused = new(true)
	}

	if rule.RuleGroup != "" && !ngmodels.IsNoGroupRuleGroup(rule.RuleGroup) {
		k8sRule.Labels[v1beta1.GroupLabelKey] = rule.RuleGroup
		k8sRule.Labels[v1beta1.GroupIndexLabelKey] = strconv.Itoa(rule.RuleGroupIndex)
	}

	if rule.For != 0 {
		k8sRule.Spec.For = new(rule.For.String())
	}

	if rule.KeepFiringFor != 0 {
		k8sRule.Spec.KeepFiringFor = new(rule.KeepFiringFor.String())
	}

	if rule.PanelID != nil && rule.DashboardUID != nil &&
		*rule.PanelID > 0 && *rule.DashboardUID != "" {
		k8sRule.Spec.PanelRef = &v1beta1.AlertRulePanelRef{
			PanelID:      *rule.PanelID,
			DashboardUID: *rule.DashboardUID,
		}
	}

	for k, v := range rule.Annotations {
		k8sRule.Spec.Annotations[k] = v1beta1.AlertRuleTemplateString(v)
	}

	for k, v := range rule.Labels {
		k8sRule.Spec.Labels[k] = v1beta1.AlertRuleTemplateString(v)
	}

	for _, query := range rule.Data {
		k8sRule.Spec.Expressions[query.RefID] = alertRuleExpressionToK8s(query, rule)
	}

	if ns := alertRuleNotificationSettingsToK8s(rule); ns != nil {
		k8sRule.Spec.NotificationSettings = ns
	}

	meta, err := utils.MetaAccessor(k8sRule)
	if err != nil {
		return nil, fmt.Errorf("failed to get metadata: %w", err)
	}
	meta.SetFolder(rule.NamespaceUID)
	// Keep metadata label in sync with folder annotation for downstream consumers
	if rule.NamespaceUID != "" {
		k8sRule.Labels[v1beta1.FolderLabelKey] = rule.NamespaceUID
	}
	if rule.UpdatedBy != nil {
		meta.SetUpdatedBy(string(*rule.UpdatedBy))
		k8sRule.SetUpdatedBy(string(*rule.UpdatedBy))
	}
	meta.SetUpdatedTimestamp(&rule.Updated)
	k8sRule.SetUpdateTimestamp(rule.Updated)

	provenance := ngmodels.ManagerPropertiesToProvenance(managerProps)
	if err := k8sRule.SetProvenanceStatus(string(provenance)); err != nil {
		return nil, fmt.Errorf("failed to set provenance status: %w", err)
	}
	if managerProps.Kind != utils.ManagerKindUnknown {
		meta.SetManagerProperties(managerProps)
	}
	if rule.SourceURL != nil {
		meta.SetSourceProperties(utils.SourceProperties{Path: *rule.SourceURL})
	}

	if def, err := rule.PrometheusRuleDefinition(); err == nil {
		if k8sRule.Annotations == nil {
			k8sRule.Annotations = make(map[string]string, 1)
		}
		k8sRule.Annotations[v1beta1.PrometheusRuleDefinitionAnnotationKey] = def
	}

	// FIXME: we don't have a creation timestamp in the domain model, so we can't set it here.
	// We should consider adding it to the domain model. Migration can set it to the Updated timestamp for existing
	// k8sRule.SetCreationTimestamp(rule.)

	if len(rule.K8sStatus) > 0 {
		// Status is best-effort: a malformed blob degrades to empty status rather
		// than failing the rule read. Versions/tombstones carry no status blob, so
		// they naturally serialize with empty status.
		_ = json.Unmarshal(rule.K8sStatus, &k8sRule.Status)
	}

	return k8sRule, nil
}

// alertRuleNotificationSettingsToK8s maps the domain rule's routing configuration into k8s
// notification settings. It returns nil when the rule has no routing configured.
func alertRuleNotificationSettingsToK8s(rule *ngmodels.AlertRule) *v1beta1.AlertRuleNotificationSettings {
	if setting := rule.ContactPointRouting(); setting != nil {
		simplifiedRouting := v1beta1.AlertRuleSimplifiedRouting{
			Type:     v1beta1.AlertRuleNotificationSettingsTypeSimplifiedRouting,
			Receiver: setting.Receiver,
			GroupBy:  setting.GroupBy,
		}
		if setting.GroupWait != nil {
			simplifiedRouting.GroupWait = new(v1beta1.AlertRulePromDuration(setting.GroupWait.String()))
		}
		if setting.GroupInterval != nil {
			simplifiedRouting.GroupInterval = new(v1beta1.AlertRulePromDuration(setting.GroupInterval.String()))
		}
		if setting.RepeatInterval != nil {
			simplifiedRouting.RepeatInterval = new(v1beta1.AlertRulePromDuration(setting.RepeatInterval.String()))
		}
		if setting.MuteTimeIntervals != nil {
			simplifiedRouting.MuteTimeIntervals = make([]v1beta1.AlertRuleTimeIntervalRef, 0, len(setting.MuteTimeIntervals))
			for _, m := range setting.MuteTimeIntervals {
				simplifiedRouting.MuteTimeIntervals = append(simplifiedRouting.MuteTimeIntervals, v1beta1.AlertRuleTimeIntervalRef(m))
			}
		}
		if setting.ActiveTimeIntervals != nil {
			simplifiedRouting.ActiveTimeIntervals = make([]v1beta1.AlertRuleTimeIntervalRef, 0, len(setting.ActiveTimeIntervals))
			for _, a := range setting.ActiveTimeIntervals {
				simplifiedRouting.ActiveTimeIntervals = append(simplifiedRouting.ActiveTimeIntervals, v1beta1.AlertRuleTimeIntervalRef(a))
			}
		}
		return &v1beta1.AlertRuleNotificationSettings{
			SimplifiedRouting: &simplifiedRouting,
		}
	}

	if setting := rule.PolicyRouting(); setting != nil {
		return &v1beta1.AlertRuleNotificationSettings{
			NamedRoutingTree: &v1beta1.AlertRuleNamedRoutingTree{
				Type:        v1beta1.AlertRuleNotificationSettingsTypeNamedRoutingTree,
				RoutingTree: setting.Policy,
			},
		}
	}

	return nil
}

func ConvertToK8sNoDataState(state ngmodels.NoDataState) (v1beta1.AlertRuleNoDataState, error) {
	switch state {
	case ngmodels.OK:
		return v1beta1.AlertRuleNoDataStateOk, nil
	case ngmodels.NoData:
		return v1beta1.AlertRuleNoDataStateNoData, nil
	case ngmodels.KeepLast:
		return v1beta1.AlertRuleNoDataStateKeepLast, nil
	case ngmodels.Alerting:
		return v1beta1.AlertRuleNoDataStateAlerting, nil
	default:
		return "", fmt.Errorf("invalid NoDataState value")
	}
}

func ConvertToK8sExecErrState(state ngmodels.ExecutionErrorState) (v1beta1.AlertRuleExecErrState, error) {
	switch state {
	case ngmodels.AlertingErrState:
		return v1beta1.AlertRuleExecErrStateAlerting, nil
	case ngmodels.ErrorErrState:
		return v1beta1.AlertRuleExecErrStateError, nil
	case ngmodels.OkErrState:
		return v1beta1.AlertRuleExecErrStateOk, nil
	case ngmodels.KeepLastErrState:
		return v1beta1.AlertRuleExecErrStateKeepLast, nil
	default:
		return "", fmt.Errorf("invalid ExecErrState value")
	}
}

func alertRuleExpressionToK8s(query ngmodels.AlertQuery, rule *ngmodels.AlertRule) v1beta1.AlertRuleExpression {
	expression := v1beta1.AlertRuleExpression{
		Model: query.Model,
	}
	if query.QueryType != "" {
		expression.QueryType = new(query.QueryType)
	}
	// DatasourceUID is optional and defaults to expr datasource
	if !expr.IsDataSource(query.DatasourceUID) {
		expression.DatasourceUID = new(v1beta1.AlertRuleDatasourceUID(query.DatasourceUID))
	}
	if time.Duration(query.RelativeTimeRange.From) > 0 || time.Duration(query.RelativeTimeRange.To) > 0 {
		expression.RelativeTimeRange = &v1beta1.AlertRuleRelativeTimeRange{
			From: v1beta1.AlertRulePromDurationWMillis(query.RelativeTimeRange.From.String()),
			To:   v1beta1.AlertRulePromDurationWMillis(query.RelativeTimeRange.To.String()),
		}
	}
	if rule.Condition == query.RefID {
		expression.Source = new(true)
	}
	return expression
}

func AlertRulesToK8s(
	orgID int64,
	rules []*ngmodels.AlertRule,
	managerPropsMap map[string]utils.ManagerProperties,
	namespaceMapper request.NamespaceMapper,
	continueToken string,
) (*v1beta1.AlertRuleList, error) {
	k8sRules := &v1beta1.AlertRuleList{
		ListMeta: metav1.ListMeta{
			Continue: continueToken,
		},
		Items: make([]v1beta1.AlertRule, 0, len(rules)),
	}
	for _, rule := range rules {
		managerProps := managerPropsMap[rule.UID]
		k8sRule, err := AlertRuleToK8s(orgID, rule, managerProps, namespaceMapper)
		if err != nil {
			return nil, fmt.Errorf("failed to convert to k8s resource: %w", err)
		}
		k8sRules.Items = append(k8sRules.Items, *k8sRule)
	}
	return k8sRules, nil
}

// alertRuleVersionToK8s converts an AlertRuleVersion into a k8s AlertRule resource.
// The version's revision message is preserved on the message annotation so callers iterating
// history can display per-revision context the same way the unified storage history list does.
func alertRuleVersionToK8s(
	orgID int64,
	version *ngmodels.AlertRuleVersion,
	namespaceMapper request.NamespaceMapper,
) (*v1beta1.AlertRule, error) {
	if version == nil {
		return nil, fmt.Errorf("nil version")
	}
	k8sRule, err := AlertRuleToK8s(orgID, &version.AlertRule, utils.ManagerProperties{}, namespaceMapper)
	if err != nil {
		return nil, err
	}
	if version.Message != "" {
		meta, err := utils.MetaAccessor(k8sRule)
		if err != nil {
			return nil, fmt.Errorf("failed to get metadata: %w", err)
		}
		meta.SetMessage(version.Message)
	}
	return k8sRule, nil
}

// AlertRuleVersionsToK8s converts a list of AlertRuleVersion into a k8s AlertRuleList.
// The Version on each rule is reflected via ResourceVersion so paginating clients can identify revisions.
// Recording rule versions share storage with alerting rules, so they are skipped.
func AlertRuleVersionsToK8s(
	orgID int64,
	versions []*ngmodels.AlertRuleVersion,
	namespaceMapper request.NamespaceMapper,
) (*v1beta1.AlertRuleList, error) {
	out := &v1beta1.AlertRuleList{Items: make([]v1beta1.AlertRule, 0, len(versions))}
	for _, v := range versions {
		if v == nil || v.Type() != ngmodels.RuleTypeAlerting {
			continue
		}
		k8sRule, err := alertRuleVersionToK8s(orgID, v, namespaceMapper)
		if err != nil {
			return nil, fmt.Errorf("failed to convert version to k8s resource: %w", err)
		}
		out.Items = append(out.Items, *k8sRule)
	}
	return out, nil
}

// DeletedAlertRulesToK8s converts soft-deleted alert rules into a k8s AlertRuleList,
// stamping each item with a deletion timestamp. Deleted recording rules are skipped.
func DeletedAlertRulesToK8s(
	orgID int64,
	rules []*ngmodels.AlertRule,
	namespaceMapper request.NamespaceMapper,
) (*v1beta1.AlertRuleList, error) {
	out := &v1beta1.AlertRuleList{Items: make([]v1beta1.AlertRule, 0, len(rules))}
	for _, rule := range rules {
		if rule == nil || rule.Type() != ngmodels.RuleTypeAlerting {
			continue
		}
		// Tombstone rows clear the UID; the converter requires a non-empty Name, so fall back to the GUID.
		copy := *rule
		if copy.UID == "" {
			copy.UID = copy.GUID
		}
		k8sRule, err := AlertRuleToK8s(orgID, &copy, utils.ManagerProperties{}, namespaceMapper)
		if err != nil {
			return nil, fmt.Errorf("failed to convert deleted rule to k8s resource: %w", err)
		}
		deleted := metav1.NewTime(rule.Updated)
		k8sRule.SetDeletionTimestamp(&deleted)
		out.Items = append(out.Items, *k8sRule)
	}
	return out, nil
}

func AlertRuleFromK8sForWrite(orgID int64, k8sRule *v1beta1.AlertRule) (*ngmodels.AlertRule, utils.ManagerProperties, error) {
	domainRule, err := alertRuleBaseToModel(orgID, k8sRule)
	if err != nil {
		return nil, utils.ManagerProperties{}, fmt.Errorf("failed to convert to domain model: %w", err)
	}

	// Prefer ManagerProperties when set — they carry more specific manager info
	// (e.g. ManagerKindTerraform) than the coarser provenance annotation.
	meta, err := utils.MetaAccessor(k8sRule)
	if err != nil {
		return nil, utils.ManagerProperties{}, fmt.Errorf("failed to get metadata: %w", err)
	}
	if mp, ok := meta.GetManagerProperties(); ok {
		// Validate consistency: if a provenance annotation is also explicitly set, it must
		// agree with what ManagerPropertiesToProvenance(mp) would derive.
		if sourceProv := k8sRule.GetProvenanceStatus(); sourceProv != "" && sourceProv != string(ngmodels.ProvenanceNone) {
			derivedProv := string(ngmodels.ManagerPropertiesToProvenance(mp))
			if derivedProv != sourceProv {
				return nil, utils.ManagerProperties{},
					fmt.Errorf("manager properties (kind=%s) and provenance annotation (%s) are inconsistent: manager properties imply provenance %q",
						mp.Kind, sourceProv, derivedProv)
			}
		}
		if err := setRuleSourceURL(domainRule, meta, ngmodels.ManagerPropertiesToProvenance(mp)); err != nil {
			return nil, utils.ManagerProperties{}, err
		}
		return domainRule, mp, nil
	}

	// Fall back to the provenance annotation for objects that pre-date ManagerProperties.
	sourceProv := k8sRule.GetProvenanceStatus()
	if !slices.Contains(v1beta1.AcceptedProvenanceStatuses, sourceProv) {
		return nil, utils.ManagerProperties{}, fmt.Errorf("invalid provenance status: %s", sourceProv)
	}
	provenance := ngmodels.Provenance(sourceProv)
	if err := setRuleSourceURL(domainRule, meta, provenance); err != nil {
		return nil, utils.ManagerProperties{}, err
	}
	return domainRule, ngmodels.ProvenanceToManagerProperties(provenance), nil
}

func setRuleSourceURL(rule *ngmodels.AlertRule, meta utils.GrafanaMetaAccessor, provenance ngmodels.Provenance) error {
	path := ""
	if props, ok := meta.GetSourceProperties(); ok {
		path = props.Path
	}
	ptr, err := ngmodels.SourceURLFromAnnotation(path, provenance)
	if err != nil {
		return err
	}
	rule.SourceURL = ptr
	return nil
}

// managerReleaseRequested reports whether a write explicitly asks for the rule to become unmanaged: it carries no
// manager annotations and an empty provenance annotation. An absent provenance annotation does not count, so a client
// that drops annotations it does not know cannot remove the lock by accident.
func managerReleaseRequested(obj metav1.Object) bool {
	annotations := obj.GetAnnotations()
	provenance, ok := annotations[v1beta1.ProvenanceStatusAnnotationKey]
	if !ok || provenance != v1beta1.ProvenanceStatusNone {
		return false
	}
	if annotations[utils.AnnoKeyManagerKind] != "" || annotations[utils.AnnoKeyManagerIdentity] != "" {
		return false
	}
	meta, err := utils.MetaAccessor(obj)
	if err != nil {
		return false
	}
	_, managed := meta.GetManagerProperties()
	return !managed
}

func alertRuleBaseToModel(orgID int64, k8sRule *v1beta1.AlertRule) (*ngmodels.AlertRule, error) {
	noDataState, err := convertToDomainNoDataState(v1beta1.AlertRuleNoDataState(k8sRule.Spec.NoDataStateOrDefault()))
	if err != nil {
		return nil, err
	}

	execErrState, err := convertToDomainExecErrState(v1beta1.AlertRuleExecErrState(k8sRule.Spec.ExecErrStateOrDefault()))
	if err != nil {
		return nil, err
	}

	domainRule := &ngmodels.AlertRule{
		OrgID:        orgID,
		UID:          k8sRule.Name,
		Title:        k8sRule.Spec.Title,
		NamespaceUID: k8sRule.Namespace,
		Data:         make([]ngmodels.AlertQuery, 0, len(k8sRule.Spec.Expressions)),
		IsPaused:     k8sRule.Spec.Paused != nil && *k8sRule.Spec.Paused,
		Labels:       make(map[string]string),
		Annotations:  make(map[string]string),
		NoDataState:  noDataState,
		ExecErrState: execErrState,
	}

	meta, err := utils.MetaAccessor(k8sRule)
	if err != nil {
		return nil, fmt.Errorf("failed to get metadata: %w", err)
	}

	if group, ok := k8sRule.Labels[v1beta1.GroupLabelKey]; ok {
		domainRule.RuleGroup = group
	}
	if groupIndexStr, ok := k8sRule.Labels[v1beta1.GroupIndexLabelKey]; ok {
		groupIndex, err := strconv.Atoi(groupIndexStr)
		if err != nil {
			return nil, fmt.Errorf("failed to parse group index: %w", err)
		}
		domainRule.RuleGroupIndex = groupIndex
	}

	domainRule.NamespaceUID = meta.GetFolder()

	for k, v := range k8sRule.Spec.Annotations {
		domainRule.Annotations[k] = string(v)
	}

	for k, v := range k8sRule.Spec.Labels {
		domainRule.Labels[k] = string(v)
	}

	if k8sRule.Spec.PanelRef != nil {
		domainRule.PanelID = &k8sRule.Spec.PanelRef.PanelID
		domainRule.DashboardUID = &k8sRule.Spec.PanelRef.DashboardUID
	}

	if k8sRule.Spec.MissingSeriesEvalsToResolve != nil {
		src := *k8sRule.Spec.MissingSeriesEvalsToResolve
		domainRule.MissingSeriesEvalsToResolve = &src
	}

	if k8sRule.Spec.For != nil {
		pendingPeriod, err := prom_model.ParseDuration(*k8sRule.Spec.For)
		if err != nil {
			return nil, fmt.Errorf("failed to parse duration: %w", err)
		}
		domainRule.For = time.Duration(pendingPeriod)
	}

	if k8sRule.Spec.KeepFiringFor != nil {
		keepFiringFor, err := prom_model.ParseDuration(*k8sRule.Spec.KeepFiringFor)
		if err != nil {
			return nil, fmt.Errorf("failed to parse duration: %w", err)
		}
		domainRule.KeepFiringFor = time.Duration(keepFiringFor)
	}

	interval, err := prom_model.ParseDuration(string(k8sRule.Spec.Trigger.Interval))
	if err != nil {
		return nil, fmt.Errorf("failed to parse interval: %w", err)
	}
	domainRule.IntervalSeconds = int64(time.Duration(interval).Seconds())

	refIDs := make([]string, 0, len(k8sRule.Spec.Expressions))
	for refID := range k8sRule.Spec.Expressions {
		refIDs = append(refIDs, refID)
	}
	slices.Sort(refIDs)
	for _, refID := range refIDs {
		expression := k8sRule.Spec.Expressions[refID]
		domainQuery, err := alertRuleQueryToModel(expression, refID)
		if err != nil {
			return nil, err
		}
		domainRule.Data = append(domainRule.Data, domainQuery)
		if expression.Source != nil && *expression.Source {
			if domainRule.Condition != "" {
				return nil, fmt.Errorf("multiple queries marked as source: %s and %s", domainRule.Condition, refID)
			}
			domainRule.Condition = refID
		}
	}
	if domainRule.Condition == "" {
		return nil, fmt.Errorf("no query marked as source")
	}

	sourceSettings := k8sRule.Spec.NotificationSettings
	if sourceSettings != nil {
		settings, err := ConvertNotificationSettings(sourceSettings)
		if err != nil {
			return nil, err
		}
		domainRule.NotificationSettings = &settings
	}

	if def := k8sRule.Annotations[v1beta1.PrometheusRuleDefinitionAnnotationKey]; def != "" {
		domainRule.Metadata.PrometheusStyleRule = &ngmodels.PrometheusStyleRule{
			OriginalRuleDefinition: def,
		}
	}

	return domainRule, nil
}

func convertToDomainNoDataState(state v1beta1.AlertRuleNoDataState) (ngmodels.NoDataState, error) {
	switch state {
	case v1beta1.AlertRuleNoDataStateOk:
		return ngmodels.OK, nil
	case v1beta1.AlertRuleNoDataStateNoData:
		return ngmodels.NoData, nil
	case v1beta1.AlertRuleNoDataStateKeepLast:
		return ngmodels.KeepLast, nil
	case v1beta1.AlertRuleNoDataStateAlerting:
		return ngmodels.Alerting, nil
	default:
		return "", fmt.Errorf("invalid NoDataState value")
	}
}

func convertToDomainExecErrState(state v1beta1.AlertRuleExecErrState) (ngmodels.ExecutionErrorState, error) {
	switch state {
	case v1beta1.AlertRuleExecErrStateAlerting:
		return ngmodels.AlertingErrState, nil
	case v1beta1.AlertRuleExecErrStateError:
		return ngmodels.ErrorErrState, nil
	case v1beta1.AlertRuleExecErrStateOk:
		return ngmodels.OkErrState, nil
	case v1beta1.AlertRuleExecErrStateKeepLast:
		return ngmodels.KeepLastErrState, nil
	default:
		return "", fmt.Errorf("invalid ExecErrState value")
	}
}

func ConvertNotificationSettings(sourceSettings *v1beta1.AlertRuleNotificationSettings) (ngmodels.NotificationSettings, error) {
	res := ngmodels.NotificationSettings{}

	if sourceSettings.SimplifiedRouting != nil {
		simplifiedRouting := sourceSettings.SimplifiedRouting
		settings := ngmodels.ContactPointRouting{
			Receiver: simplifiedRouting.Receiver,
			GroupBy:  simplifiedRouting.GroupBy,
		}

		if simplifiedRouting.GroupWait != nil {
			groupWait, err := prom_model.ParseDuration(string(*simplifiedRouting.GroupWait))
			if err != nil {
				return ngmodels.NotificationSettings{}, fmt.Errorf("failed to parse duration: %w", err)
			}
			settings.GroupWait = &groupWait
		}
		if simplifiedRouting.GroupInterval != nil {
			groupInterval, err := prom_model.ParseDuration(string(*simplifiedRouting.GroupInterval))
			if err != nil {
				return ngmodels.NotificationSettings{}, fmt.Errorf("failed to parse duration: %w", err)
			}
			settings.GroupInterval = &groupInterval
		}
		if simplifiedRouting.RepeatInterval != nil {
			repeatInterval, err := prom_model.ParseDuration(string(*simplifiedRouting.RepeatInterval))
			if err != nil {
				return ngmodels.NotificationSettings{}, fmt.Errorf("failed to parse duration: %w", err)
			}
			settings.RepeatInterval = &repeatInterval
		}
		if simplifiedRouting.MuteTimeIntervals != nil {
			settings.MuteTimeIntervals = make([]string, 0, len(simplifiedRouting.MuteTimeIntervals))
			for _, m := range simplifiedRouting.MuteTimeIntervals {
				muteInterval := string(m)
				settings.MuteTimeIntervals = append(settings.MuteTimeIntervals, muteInterval)
			}
		}
		if simplifiedRouting.ActiveTimeIntervals != nil {
			settings.ActiveTimeIntervals = make([]string, 0, len(simplifiedRouting.ActiveTimeIntervals))
			for _, a := range simplifiedRouting.ActiveTimeIntervals {
				activeTimeInterval := string(a)
				settings.ActiveTimeIntervals = append(settings.ActiveTimeIntervals, activeTimeInterval)
			}
		}

		res.ContactPointRouting = &settings
	}

	if sourceSettings.NamedRoutingTree != nil {
		res.PolicyRouting = &ngmodels.PolicyRouting{
			Policy: sourceSettings.NamedRoutingTree.RoutingTree,
		}
	}

	return res, nil
}

func alertRuleQueryToModel(expression v1beta1.AlertRuleExpression, refID string) (ngmodels.AlertQuery, error) {
	modelJson, err := json.Marshal(expression.Model)
	if err != nil {
		return ngmodels.AlertQuery{}, fmt.Errorf("failed to marshal model: %w", err)
	}
	domainQuery := ngmodels.AlertQuery{
		RefID: refID,
		Model: modelJson,
	}
	if expression.QueryType != nil {
		domainQuery.QueryType = *expression.QueryType
	}
	if expression.DatasourceUID != nil {
		domainQuery.DatasourceUID = string(*expression.DatasourceUID)
	} else {
		domainQuery.DatasourceUID = expr.DatasourceUID
	}
	if expression.RelativeTimeRange != nil {
		from, err := prom_model.ParseDuration(string(expression.RelativeTimeRange.From))
		if err != nil {
			return ngmodels.AlertQuery{}, fmt.Errorf("failed to parse duration: %w", err)
		}
		to, err := prom_model.ParseDuration(string(expression.RelativeTimeRange.To))
		if err != nil {
			return ngmodels.AlertQuery{}, fmt.Errorf("failed to parse duration: %w", err)
		}
		domainQuery.RelativeTimeRange = ngmodels.RelativeTimeRange{
			From: ngmodels.Duration(from),
			To:   ngmodels.Duration(to),
		}
	}
	return domainQuery, nil
}
