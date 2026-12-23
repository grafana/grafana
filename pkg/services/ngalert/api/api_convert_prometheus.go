package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/prometheus/client_golang/prometheus"
	prommodel "github.com/prometheus/common/model"
	"go.yaml.in/yaml/v3"

	k8svalidation "k8s.io/apimachinery/pkg/util/validation"

	"github.com/grafana/grafana/pkg/api/response"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	contextmodel "github.com/grafana/grafana/pkg/services/contexthandler/model"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/folder/folderimpl"
	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/api/validation"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/merge"
	"github.com/grafana/grafana/pkg/services/ngalert/prom"
	"github.com/grafana/grafana/pkg/services/ngalert/prom/groupwriter"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrations/ualert"
	"github.com/grafana/grafana/pkg/setting"
)

const (
	// datasourceUIDHeader is the name of the header that specifies the UID of the datasource to be used for the rules.
	datasourceUIDHeader = "X-Grafana-Alerting-Datasource-UID"
	// targetDatasourceUIDHeader is the name of the header that specifies the UID of the target datasource to be used for recording rules.
	targetDatasourceUIDHeader = "X-Grafana-Alerting-Target-Datasource-UID"

	// If the folderUIDHeader is present, namespaces and rule groups will be created in the specified folder.
	// If not, the root folder will be used as the default.
	folderUIDHeader = "X-Grafana-Alerting-Folder-UID"

	// These headers control the paused state of newly created rules. By default, rules are not paused.
	recordingRulesPausedHeader = "X-Grafana-Alerting-Recording-Rules-Paused"
	alertRulesPausedHeader     = "X-Grafana-Alerting-Alert-Rules-Paused"

	// notificationSettingsHeader is the header that specifies the notification settings to be used for the rules.
	// The value should be a JSON-encoded AlertRuleNotificationSettings object.
	notificationSettingsHeader = "X-Grafana-Alerting-Notification-Settings"

	// extraLabelsHeader is the header that specifies extra labels to be added to all imported rules.
	// The value should be comma-separated key=value pairs, e.g., "environment=production,team=alerting".
	extraLabelsHeader = "X-Grafana-Alerting-Extra-Labels"

	// configIdentifierHeader is the header that specifies the identifier for imported Alertmanager config.
	configIdentifierHeader  = "X-Grafana-Alerting-Config-Identifier"
	defaultConfigIdentifier = "imported"
	// configForceReplaceHeader if specified, will forcibly replace existing configuration ignoring same identifier restriction
	configForceReplaceHeader = "X-Grafana-Alerting-Config-Force-Replace"
	// dryRunHeader if specified, will validate the configuration without saving it
	dryRunHeader = "X-Grafana-Alerting-Dry-Run"
	// promoteHeader if specified, will promote the merge imported configuration into Grafana and save. This is a one-off operation
	promoteHeader = "X-Grafana-Alerting-Promote"

	// execErrStateHeader is the header that sets the error state of all imported alert rules.
	// If it is not set, the rules get the converter default.
	execErrStateHeader = "X-Grafana-Alerting-Exec-Err-State"

	// importSourceHeader names the Grafana screen that made the request. Unknown values count as "other".
	importSourceHeader = "X-Grafana-Alerting-Import-Source"
	// versionMessageHeader is the header that specifies an optional message for rule versions.
	versionMessageHeader = "X-Grafana-Alerting-Version-Message"
)

var (
	errDatasourceUIDHeaderMissing = errutil.ValidationFailed(
		"alerting.datasourceUIDHeaderMissing",
		errutil.WithPublicMessage(fmt.Sprintf("Missing datasource UID header: %s", datasourceUIDHeader)),
	).Errorf("missing datasource UID header")

	errInvalidHeaderValueMsg  = "Invalid value for header {{.Public.Header}}: {{.Public.Error}}"
	errInvalidHeaderValueBase = errutil.ValidationFailed("alerting.invalidHeaderValue").MustTemplate(errInvalidHeaderValueMsg, errutil.WithPublic(errInvalidHeaderValueMsg))

	errRecordingRulesNotEnabled = errutil.ValidationFailed(
		"alerting.recordingRulesNotEnabled",
		errutil.WithPublicMessage("Cannot import recording rules: Feature not enabled."),
	).Errorf("recording rules not enabled")
)

func errInvalidHeaderValue(header string, err error) error {
	return errInvalidHeaderValueBase.Build(errutil.TemplateData{Public: map[string]any{"Header": header, "Error": err}})
}

// ConvertPrometheusSrv converts Prometheus rules to Grafana rules
// and retrieves them in a Prometheus-compatible format.
//
// It is designed to support mimirtool integration, so that rules that work with Mimir
// can be imported into Grafana. It works similarly to the provisioning API,
// where once a rule group is created, it is marked as "provisioned" (via provenance mechanism)
// and is not editable in the UI.
//
// This service returns only rule groups that were initially imported from Prometheus-compatible sources.
// Rule groups not imported from Prometheus are excluded because their original rule definitions are unavailable.
// When a rule group is converted from Prometheus to Grafana, the original definition is preserved alongside
// the Grafana rule and used for reading requests here.
//
// Folder Structure Handling:
// mimirtool does not support nested folder structures, while Grafana allows folder nesting.
// To keep compatibility, this service only returns direct child folders of the working folder
// as namespaces, and rule groups and rules that are directly in these child folders.
//
// For example, given this folder structure in Grafana:
//
//	grafana/
//	├── production/
//	│   ├── service1/
//	│   │   └── alerts/
//	│   └── service2/
//	└── testing/
//	    └── service3/
//
// If the working folder is "grafana":
//   - Only namespaces "production" and "testing" are returned
//   - Only rule groups directly within these folders are included
//
// If the working folder is "production":
//   - Only namespaces "service1" and "service2" are returned
//   - Only rule groups directly within these folders are included
//
// The "working folder" is specified by the X-Grafana-Alerting-Folder-UID header, which can be set to any folder UID,
// and defaults to the root folder if not provided.
type ConvertPrometheusSrv struct {
	cfg              *setting.UnifiedAlertingSettings
	logger           log.Logger
	ruleStore        RuleStore
	datasourceCache  datasources.CacheService
	alertRuleService *provisioning.AlertRuleService
	featureToggles   featuremgmt.FeatureToggles
	am               Alertmanager
	importsAuthz     notifier.ExtraConfigAuthz
	rulerSync        externalRulerSyncChecker
	groups           *groupwriter.Writer
	requests         *prometheus.CounterVec
}

// externalRulerSyncChecker reports whether external Mimir ruler sync is
// configured for an org and whether a folder is part of the sync's managed
// subtree. The convert API uses it to reject manual imports that target the
// sync-managed folder (the sync worker owns those rules), while allowing imports
// into unrelated folders. Satisfied by *rulesync.ExternalRulerSyncer.
type externalRulerSyncChecker interface {
	IsConfiguredForOrg(ctx context.Context, orgID int64) (bool, error)
	IsManagedFolder(ctx context.Context, orgID int64, folderUID string) (bool, error)
}

type Alertmanager interface {
	DeleteExtraConfiguration(ctx context.Context, org int64, user identity.Requester, authz notifier.ExtraConfigAuthz, identifier string) error
	SaveAndApplyExtraConfiguration(ctx context.Context, org int64, user identity.Requester, authz notifier.ExtraConfigAuthz, extraConfig v1.ExtraConfiguration, replace, dryRun, promote bool) (merge.MergeResult, error)
	GetAlertmanagerConfiguration(ctx context.Context, org int64, withAutogen bool) (apimodels.GettableUserConfig, error)
	IsExternalAMSyncConfiguredForOrg(ctx context.Context, orgID int64) (bool, error)
	PromoteExtraConfiguration(ctx context.Context, org int64, user identity.Requester, authz notifier.ExtraConfigAuthz, identifier string) (merge.MergeResult, error)
}

func NewConvertPrometheusSrv(
	cfg *setting.UnifiedAlertingSettings,
	logger log.Logger,
	ruleStore RuleStore,
	datasourceCache datasources.CacheService,
	alertRuleService *provisioning.AlertRuleService,
	featureToggles featuremgmt.FeatureToggles,
	am Alertmanager,
	importsAuthz notifier.ExtraConfigAuthz,
	rulerSync externalRulerSyncChecker,
	groups *groupwriter.Writer,
	requests *prometheus.CounterVec,
) *ConvertPrometheusSrv {
	return &ConvertPrometheusSrv{
		cfg:              cfg,
		logger:           logger,
		ruleStore:        ruleStore,
		datasourceCache:  datasourceCache,
		alertRuleService: alertRuleService,
		featureToggles:   featureToggles,
		am:               am,
		importsAuthz:     importsAuthz,
		rulerSync:        rulerSync,
		groups:           groups,
		requests:         requests,
	}
}

const (
	operationPostRules           = "post_rules"
	operationDeleteRules         = "delete_rules"
	operationPostAlertmanager    = "post_alertmanager"
	operationPromoteAlertmanager = "promote_alertmanager"
	operationDeleteAlertmanager  = "delete_alertmanager"

	importSourceWizard         = "wizard"
	importSourceImportSettings = "import_settings"
	importSourceOther          = "other"

	resultAccepted = "accepted"
	resultFailed   = "failed"
)

// importSource keeps the metric label bounded: the header is client-supplied.
func importSource(c *contextmodel.ReqContext) string {
	switch v := strings.TrimSpace(c.Req.Header.Get(importSourceHeader)); v {
	case importSourceWizard, importSourceImportSettings:
		return v
	default:
		return importSourceOther
	}
}

func (srv *ConvertPrometheusSrv) requestLogger(c *contextmodel.ReqContext) log.Logger {
	return srv.logger.FromContext(c.Req.Context()).New("source", importSource(c))
}

// recordRequest counts one finished import call. Alertmanager dry runs are skipped since they change nothing.
// Requests rejected before the handler, such as by authorization, are not counted.
func (srv *ConvertPrometheusSrv) recordRequest(c *contextmodel.ReqContext, operation string, resp response.Response) response.Response {
	if srv.requests == nil {
		return resp
	}
	// An invalid dry-run header is rejected with a 400 by the handler, so it counts as a failed import here.
	if dryRun, _ := parseBooleanHeader(c.Req.Header.Get(dryRunHeader), dryRunHeader); dryRun && operation == operationPostAlertmanager {
		return resp
	}
	result := resultAccepted
	if resp.Status() >= http.StatusBadRequest {
		result = resultFailed
	}
	srv.requests.WithLabelValues(operation, importSource(c), result).Inc()
	return resp
}

// RouteConvertPrometheusGetRules returns all Grafana-managed alert rules in all namespaces (folders)
// that were imported from a Prometheus-compatible source.
// It responds with JSON or YAML containing a mapping of folders to arrays of Prometheus rule groups.
func (srv *ConvertPrometheusSrv) RouteConvertPrometheusGetRules(c *contextmodel.ReqContext) response.Response {
	logger := srv.logger.FromContext(c.Req.Context())

	workingFolderUID := getWorkingFolderUID(c)
	logger = logger.New("working_folder_uid", workingFolderUID)

	folders, err := srv.ruleStore.GetNamespaceChildren(c.Req.Context(), workingFolderUID, c.GetOrgID(), c.SignedInUser)
	if len(folders) == 0 || errors.Is(err, dashboards.ErrFolderNotFound) {
		// If there is no such folder or no children, return empty response
		// because mimirtool expects 200 OK response in this case.
		return convertPrometheusResponse(c, http.StatusOK, map[string][]apimodels.PrometheusRuleGroup{})
	}
	if err != nil {
		logger.Error("Failed to get folders", "error", err)
		return errorToResponse(err)
	}
	folderUIDs := make([]string, 0, len(folders))
	for _, f := range folders {
		folderUIDs = append(folderUIDs, f.UID)
	}

	filterOpts := &provisioning.FilterOptions{
		HasPrometheusRuleDefinition: new(true),
		NamespaceUIDs:               folderUIDs,
	}
	groups, err := srv.alertRuleService.GetAlertGroupsWithFolderFullpath(c.Req.Context(), c.SignedInUser, filterOpts)
	if err != nil {
		logger.Error("Failed to get alert groups", "error", err)
		return errorToResponse(err)
	}

	namespaces, err := grafanaNamespacesToPrometheus(groups)
	if err != nil {
		logger.Error("Failed to convert Grafana rules to Prometheus format", "error", err)
		return errorToResponse(err)
	}

	return convertPrometheusResponse(c, http.StatusOK, namespaces)
}

// RouteConvertPrometheusDeleteNamespace deletes all rule groups that were imported from a Prometheus-compatible source
// within a specified namespace.
func (srv *ConvertPrometheusSrv) RouteConvertPrometheusDeleteNamespace(c *contextmodel.ReqContext, namespaceTitle string) response.Response {
	return srv.recordRequest(c, operationDeleteRules, srv.deleteNamespace(c, namespaceTitle))
}

// writesThroughRulesAPI reports whether converted groups are written through the rules API, with a rule
// sequence for each group that has a recording rule, rather than through the provisioning service.
func writesThroughRulesAPI(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagAlertingPrometheusConversionRuleSequences, false, openfeature.TransactionContext(ctx))
}

func (srv *ConvertPrometheusSrv) deleteNamespace(c *contextmodel.ReqContext, namespaceTitle string) response.Response {
	logger := srv.requestLogger(c)

	workingFolderUID := getWorkingFolderUID(c)
	logger = logger.New("working_folder_uid", workingFolderUID)

	if resp := srv.rejectManagedFolderChange(c, logger, workingFolderUID); resp != nil {
		return resp
	}

	logger.Debug("Looking up folder by title", "folder_title", namespaceTitle)
	namespace, err := srv.ruleStore.GetNamespaceByTitle(c.Req.Context(), namespaceTitle, c.GetOrgID(), c.SignedInUser, workingFolderUID)
	if err != nil {
		return namespaceErrorResponse(err)
	}
	if resp := srv.rejectManagedFolderChange(c, logger, namespace.UID); resp != nil {
		return resp
	}
	logger.Info("Deleting all Prometheus-imported rule groups", "folder_uid", namespace.UID, "folder_title", namespaceTitle)

	manager := getManagerProperties(c)
	if writesThroughRulesAPI(c.Req.Context()) {
		err = srv.groups.DeleteFolder(c.Req.Context(), c.GetOrgID(), namespace.UID, manager)
	} else {
		filterOpts := &provisioning.FilterOptions{
			NamespaceUIDs:               []string{namespace.UID},
			HasPrometheusRuleDefinition: new(true),
		}
		err = srv.alertRuleService.DeleteRuleGroups(c.Req.Context(), c.SignedInUser, manager, filterOpts)
	}
	if errors.Is(err, models.ErrAlertRuleGroupNotFound) {
		return response.Empty(http.StatusNotFound)
	}
	if err != nil {
		logger.Error("Failed to delete rule groups", "folder_uid", namespace.UID, "error", err)
		return errorToResponse(err)
	}

	return successfulResponse()
}

// RouteConvertPrometheusDeleteRuleGroup deletes a specific rule group if it was imported from a Prometheus-compatible source.
func (srv *ConvertPrometheusSrv) RouteConvertPrometheusDeleteRuleGroup(c *contextmodel.ReqContext, namespaceTitle string, group string) response.Response {
	return srv.recordRequest(c, operationDeleteRules, srv.deleteRuleGroup(c, namespaceTitle, group))
}

func (srv *ConvertPrometheusSrv) deleteRuleGroup(c *contextmodel.ReqContext, namespaceTitle string, group string) response.Response {
	logger := srv.requestLogger(c)

	workingFolderUID := getWorkingFolderUID(c)
	logger = logger.New("working_folder_uid", workingFolderUID)

	if resp := srv.rejectManagedFolderChange(c, logger, workingFolderUID); resp != nil {
		return resp
	}

	logger.Debug("Looking up folder by title", "folder_title", namespaceTitle)
	folder, err := srv.ruleStore.GetNamespaceByTitle(c.Req.Context(), namespaceTitle, c.GetOrgID(), c.SignedInUser, workingFolderUID)
	if err != nil {
		return namespaceErrorResponse(err)
	}
	if resp := srv.rejectManagedFolderChange(c, logger, folder.UID); resp != nil {
		return resp
	}
	logger.Info("Deleting Prometheus-imported rule group", "folder_uid", folder.UID, "folder_title", namespaceTitle, "group", group)

	manager := getManagerProperties(c)
	if writesThroughRulesAPI(c.Req.Context()) {
		err = srv.groups.DeleteGroups(c.Req.Context(), c.GetOrgID(), []groupwriter.GroupKey{{FolderUID: folder.UID, Title: group}}, manager)
	} else {
		filterOpts := &provisioning.FilterOptions{
			NamespaceUIDs:               []string{folder.UID},
			RuleGroups:                  []string{group},
			HasPrometheusRuleDefinition: new(true),
		}
		err = srv.alertRuleService.DeleteRuleGroups(c.Req.Context(), c.SignedInUser, manager, filterOpts)
	}
	if errors.Is(err, models.ErrAlertRuleGroupNotFound) {
		return response.Empty(http.StatusNotFound)
	}
	if err != nil {
		logger.Error("Failed to delete rule group", "folder_uid", folder.UID, "group", group, "error", err)
		return errorToResponse(err)
	}

	return successfulResponse()
}

// RouteConvertPrometheusGetNamespace returns the Grafana-managed alert rules for a specified namespace (folder).
// It responds with JSON or YAML containing a mapping of a single folder to an array of Prometheus rule groups.
func (srv *ConvertPrometheusSrv) RouteConvertPrometheusGetNamespace(c *contextmodel.ReqContext, namespaceTitle string) response.Response {
	logger := srv.logger.FromContext(c.Req.Context())

	workingFolderUID := getWorkingFolderUID(c)
	logger = logger.New("working_folder_uid", workingFolderUID)

	logger.Debug("Looking up folder by title", "folder_title", namespaceTitle)
	namespace, err := srv.ruleStore.GetNamespaceByTitle(c.Req.Context(), namespaceTitle, c.GetOrgID(), c.SignedInUser, workingFolderUID)
	if err != nil {
		logger.Error("Failed to get folder", "error", err)
		return namespaceErrorResponse(err)
	}

	filterOpts := &provisioning.FilterOptions{
		HasPrometheusRuleDefinition: new(true),
		NamespaceUIDs:               []string{namespace.UID},
	}
	groups, err := srv.alertRuleService.GetAlertGroupsWithFolderFullpath(c.Req.Context(), c.SignedInUser, filterOpts)
	if err != nil {
		logger.Error("Failed to get alert groups", "error", err)
		return errorToResponse(err)
	}

	ns, err := grafanaNamespacesToPrometheus(groups)
	if err != nil {
		logger.Error("Failed to convert Grafana rules to Prometheus format", "error", err)
		return errorToResponse(err)
	}

	return convertPrometheusResponse(c, http.StatusOK, ns)
}

// RouteConvertPrometheusGetRuleGroup retrieves a single rule group for a given namespace (folder)
// in Prometheus-compatible JSON or YAML format if it was imported from a Prometheus-compatible source.
func (srv *ConvertPrometheusSrv) RouteConvertPrometheusGetRuleGroup(c *contextmodel.ReqContext, namespaceTitle string, group string) response.Response {
	logger := srv.logger.FromContext(c.Req.Context())

	workingFolderUID := getWorkingFolderUID(c)
	logger = logger.New("working_folder_uid", workingFolderUID)

	logger.Debug("Looking up folder by title", "folder_title", namespaceTitle)
	namespace, err := srv.ruleStore.GetNamespaceByTitle(c.Req.Context(), namespaceTitle, c.GetOrgID(), c.SignedInUser, workingFolderUID)
	if err != nil {
		logger.Error("Failed to get folder", "error", err)
		return namespaceErrorResponse(err)
	}
	if namespace == nil {
		return response.Error(http.StatusNotFound, "Folder not found", nil)
	}

	filterOpts := &provisioning.FilterOptions{
		HasPrometheusRuleDefinition: new(true),
		NamespaceUIDs:               []string{namespace.UID},
		RuleGroups:                  []string{group},
	}
	groupsWithFolders, err := srv.alertRuleService.GetAlertGroupsWithFolderFullpath(c.Req.Context(), c.SignedInUser, filterOpts)
	if err != nil {
		logger.Error("Failed to get alert group", "error", err)
		return errorToResponse(err)
	}
	if len(groupsWithFolders) == 0 {
		return response.Error(http.StatusNotFound, "Rule group not found", nil)
	}
	if len(groupsWithFolders) > 1 {
		logger.Error("Multiple rule groups found when only one was expected", "folder_title", namespaceTitle, "group", group)
		// It shouldn't happen, but if we get more than 1 group, we return an error.
		return response.Error(http.StatusInternalServerError, "Multiple rule groups found", nil)
	}

	promGroup, err := grafanaRuleGroupToPrometheus(groupsWithFolders[0].Title, groupsWithFolders[0].Rules)
	if err != nil {
		logger.Error("Failed to convert Grafana rule to Prometheus format", "error", err)
		return errorToResponse(err)
	}

	return convertPrometheusResponse(c, http.StatusOK, promGroup)
}

// rejectManagedFolderChange returns a 409 response when external ruler sync is
// configured for the org and folderUID is inside the sync-managed folder
// subtree, so manual convert-API mutations (imports and deletes) can't collide
// with the rules the sync worker owns. Returns nil when the operation may
// proceed (sync disabled, or folder not managed by the sync worker).
func (srv *ConvertPrometheusSrv) rejectManagedFolderChange(c *contextmodel.ReqContext, logger log.Logger, folderUID string) response.Response {
	syncConfigured, err := srv.rulerSync.IsConfiguredForOrg(c.Req.Context(), c.GetOrgID())
	if err != nil {
		logger.Error("Failed to check external ruler sync configuration", "error", err)
		return response.Error(http.StatusInternalServerError, "failed to check external ruler sync configuration", err)
	}
	if !syncConfigured {
		return nil
	}
	managed, err := srv.rulerSync.IsManagedFolder(c.Req.Context(), c.GetOrgID(), folderUID)
	if err != nil {
		logger.Error("Failed to check external ruler sync managed folder", "error", err)
		return response.Error(http.StatusInternalServerError, "failed to check external ruler sync configuration", err)
	}
	if managed {
		return response.Error(http.StatusConflict, fmt.Sprintf("rule changes are disabled for folder %q while external ruler sync is configured for it", folderUID), nil)
	}
	return nil
}

// RouteConvertPrometheusPostRuleGroup converts a Prometheus rule group into a Grafana rule group
// and creates or updates it within the specified namespace (folder).
//
// If the group already exists and was not imported from a Prometheus-compatible source initially,
// it will not be replaced and an error will be returned.
func (srv *ConvertPrometheusSrv) RouteConvertPrometheusPostRuleGroup(c *contextmodel.ReqContext, namespaceTitle string, promGroup apimodels.PrometheusRuleGroup) response.Response {
	return srv.RouteConvertPrometheusPostRuleGroups(c, map[string][]apimodels.PrometheusRuleGroup{namespaceTitle: {promGroup}})
}

func (srv *ConvertPrometheusSrv) RouteConvertPrometheusPostRuleGroups(c *contextmodel.ReqContext, promNamespaces map[string][]apimodels.PrometheusRuleGroup) response.Response {
	return srv.recordRequest(c, operationPostRules, srv.postRuleGroups(c, promNamespaces))
}

func (srv *ConvertPrometheusSrv) postRuleGroups(c *contextmodel.ReqContext, promNamespaces map[string][]apimodels.PrometheusRuleGroup) response.Response {
	logger := srv.requestLogger(c)

	// 1. Parse the appropriate headers
	workingFolderUID := getWorkingFolderUID(c)
	logger = logger.New("working_folder_uid", workingFolderUID)

	// Refuse manual changes that target the sync-managed folder subtree when
	// external ruler sync is configured: the sync worker owns those rules.
	// Changes to unrelated folders are still allowed.
	if resp := srv.rejectManagedFolderChange(c, logger, workingFolderUID); resp != nil {
		return resp
	}

	pauseRecordingRules, err := parseBooleanHeader(c.Req.Header.Get(recordingRulesPausedHeader), recordingRulesPausedHeader)
	if err != nil {
		return errorToResponse(err)
	}

	pauseAlertRules, err := parseBooleanHeader(c.Req.Header.Get(alertRulesPausedHeader), alertRulesPausedHeader)
	if err != nil {
		return errorToResponse(err)
	}

	datasourceUID := strings.TrimSpace(c.Req.Header.Get(datasourceUIDHeader))
	if datasourceUID == "" {
		datasourceUID = srv.cfg.PrometheusConversion.DefaultDatasourceUID
	}
	if datasourceUID == "" {
		return response.Err(errDatasourceUIDHeaderMissing)
	}
	ds, err := srv.datasourceCache.GetDatasourceByUID(c.Req.Context(), datasourceUID, c.SignedInUser, c.SkipDSCache)
	if err != nil {
		logger.Error("Failed to get datasource", "datasource_uid", datasourceUID, "error", err)
		return errorToResponse(fmt.Errorf("failed to get datasource: %w", err))
	}

	// By default the target datasource is the same as the query datasource,
	// but if the header "X-Grafana-Alerting-Target-Datasource-UID" is present, we use that instead.
	tds := ds
	if uid := strings.TrimSpace(c.Req.Header.Get(targetDatasourceUIDHeader)); uid != "" {
		tds, err = srv.datasourceCache.GetDatasourceByUID(c.Req.Context(), uid, c.SignedInUser, c.SkipDSCache)
		if err != nil {
			logger.Error("Failed to get target datasource for recording rules", "datasource_uid", uid, "error", err)
			return errorToResponse(fmt.Errorf("failed to get recording rules target datasource: %w", err))
		}
	}

	manager := getManagerProperties(c)

	// If the manager is not ConvertedPrometheus, we don't keep the original rule definition.
	// This is because the rules can be modified through the UI, which may break compatibility
	// with the Prometheus format. We only preserve the original rule definition
	// to ensure we can return them in this API in Prometheus format.
	keepOriginalRuleDefinition := manager.Kind == utils.ManagerKindClassicConvertedPrometheus //nolint:staticcheck

	notificationSettings, err := parseNotificationSettingsHeader(c)
	if err != nil {
		logger.Error("Failed to parse notification settings header", "error", err)
		return errorToResponse(err)
	}

	extraLabels, err := parseExtraLabelsHeader(c)
	if err != nil {
		logger.Error("Failed to parse extra labels header", "error", err)
		return errorToResponse(err)
	}

	versionMessage, err := parseVersionMessageHeader(c)
	if err != nil {
		logger.Error("Failed to parse version message header", "error", err)
		return errorToResponse(err)
	}

	execErrState, err := parseExecErrStateHeader(c)
	if err != nil {
		logger.Error("Failed to parse exec err state header", "error", err)
		return errorToResponse(err)
	}
	// 2. Convert Prometheus Rules to GMA
	grafanaGroups := make([]*models.AlertRuleGroup, 0, len(promNamespaces))
	for ns, rgs := range promNamespaces {
		logger.Debug("Creating a new namespace", "title", ns)
		namespace, errResp := srv.getOrCreateNamespace(c, ns, logger, workingFolderUID)
		if errResp != nil {
			logger.Error("Failed to create a new namespace", "folder_uid", workingFolderUID)
			return errResp
		}

		// The namespace title can resolve into the sync-managed subtree even when the
		// working folder isn't managed (e.g. the sync root's own title at the root
		// level), so re-check the resolved folder.
		if resp := srv.rejectManagedFolderChange(c, logger, namespace.UID); resp != nil {
			return resp
		}

		for _, rg := range rgs {
			if ns == "synthetic_monitoring" && rg.Name == "default" {
				rg = stampLegacySyntheticsAlerts(rg)
			}
			logger.Info("Converting Prometheus rules to Grafana rules", "rules", len(rg.Rules), "folder_uid", namespace.UID, "datasource_uid", ds.UID, "datasource_type", ds.Type)
			grafanaGroup, err := prom.ConvertRuleGroup(
				srv.cfg,
				ds,
				tds,
				c.GetOrgID(),
				namespace.UID,
				rg,
				prom.Options{
					PauseRecordingRules:        pauseRecordingRules,
					PauseAlertRules:            pauseAlertRules,
					KeepOriginalRuleDefinition: keepOriginalRuleDefinition,
					NotificationSettings:       notificationSettings,
					ExtraLabels:                extraLabels,
					ExecErrState:               execErrState,
				},
			)
			if err != nil {
				// The group has recording rules but the recording rules feature is
				// disabled: surface the existing public HTTP error/message.
				if errors.Is(err, prom.ErrRecordingRulesNotEnabled) {
					logger.Error("Cannot import recording rules", "error", errRecordingRulesNotEnabled)
					return errorToResponse(errRecordingRulesNotEnabled)
				}
				logger.Error("Failed to convert Prometheus rules to Grafana rules", "error", err)
				return errorToResponse(err)
			}

			grafanaGroups = append(grafanaGroups, grafanaGroup)
		}
	}

	// 3. Write the GMA rules, and their rule sequences when they're written through the rules API
	ctx := utils.WithPrometheusRuleConversion(c.Req.Context())
	if writesThroughRulesAPI(ctx) {
		err = srv.groups.ReplaceGroups(ctx, c.GetOrgID(), grafanaGroups, manager, versionMessage)
	} else {
		err = srv.alertRuleService.ReplaceRuleGroups(ctx, c.SignedInUser, grafanaGroups, manager, versionMessage)
	}
	if err != nil {
		logger.Error("Failed to replace rule groups", "error", err)
		return errorToResponse(err)
	}

	return successfulResponse()
}

func (srv *ConvertPrometheusSrv) getOrCreateNamespace(c *contextmodel.ReqContext, title string, logger log.Logger, workingFolderUID string) (*folder.FolderReference, response.Response) {
	logger.Debug("Getting or creating a new folder")

	ns, created, err := srv.ruleStore.GetOrCreateNamespaceByTitle(
		c.Req.Context(),
		title,
		c.GetOrgID(),
		c.SignedInUser,
		workingFolderUID,
	)
	if err != nil {
		logger.Error("Failed to get or create a new folder", "error", err)
		return nil, namespaceErrorResponse(err)
	}

	// Not all users have global-scoped permissions, even if they can create folders.
	// For example, Editor users can create folders, but they have UID-scoped folder permissions.
	// Permissions are populated in a middleware before this handler, and the folder we just created
	// is not included in the permissions yet. We add it manually.
	if created {
		orgID := c.GetOrgID()
		if c.Permissions == nil {
			c.Permissions = make(map[int64]map[string][]string)
		}
		if c.Permissions[orgID] == nil {
			c.Permissions[orgID] = make(map[string][]string)
		}

		folderScope := folder.ScopeFoldersProvider.GetResourceScopeUID(ns.UID)
		if c.Permissions[orgID][folder.ActionFoldersRead] == nil {
			c.Permissions[orgID][folder.ActionFoldersRead] = []string{}
		}
		c.Permissions[orgID][folder.ActionFoldersRead] = append(c.Permissions[orgID][folder.ActionFoldersRead], folderScope)
	}

	logger.Debug("Using folder for the converted rules", "folder_uid", ns.UID)

	return ns, nil
}

func (srv *ConvertPrometheusSrv) RouteConvertPrometheusPostAlertmanagerConfig(c *contextmodel.ReqContext, amCfg apimodels.AlertmanagerUserConfig) response.Response {
	return srv.recordRequest(c, operationPostAlertmanager, srv.postAlertmanagerConfig(c, amCfg))
}

func (srv *ConvertPrometheusSrv) postAlertmanagerConfig(c *contextmodel.ReqContext, amCfg apimodels.AlertmanagerUserConfig) response.Response {
	//nolint:staticcheck // not yet migrated to OpenFeature
	if !srv.featureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingImportAlertmanagerAPI) {
		return response.Error(http.StatusNotImplemented, "Not Implemented", nil)
	}

	logger := srv.requestLogger(c)
	ctx := c.Req.Context()

	// Refuse manual imports when external Alertmanager sync is configured for
	// this org (either via the operator-level ini setting or per-org admin
	// config): the sync worker would overwrite the imported config on its next
	// tick.
	syncConfigured, err := srv.am.IsExternalAMSyncConfiguredForOrg(ctx, c.GetOrgID())
	if err != nil {
		logger.Error("Failed to check external AM sync configuration", "error", err)
		return response.Error(http.StatusInternalServerError, "failed to check external alertmanager sync configuration", err)
	}
	if syncConfigured {
		return response.Error(http.StatusConflict, "alertmanager configuration import is disabled while external alertmanager sync is configured for this organization", nil)
	}

	dryRun, err := parseBooleanHeader(c.Req.Header.Get(dryRunHeader), dryRunHeader)
	if err != nil {
		logger.Error("Failed to parse dry run header", "error", err)
		return errorToResponse(err)
	}

	promote, err := parseBooleanHeader(c.Req.Header.Get(promoteHeader), promoteHeader)
	if err != nil {
		logger.Error("Failed to parse promote header", "error", err)
		return errorToResponse(err)
	}

	identifier, err := parseConfigIdentifierHeader(c)
	if err != nil {
		logger.Error("Failed to parse config identifier header", "error", err)
		return errorToResponse(err)
	}
	logger = logger.New("identifier", identifier)

	ec := v1.ExtraConfiguration{
		Identifier:         identifier,
		TemplateFiles:      amCfg.TemplateFiles,
		AlertmanagerConfig: amCfg.AlertmanagerConfig,
	}
	err = ec.ValidateStrict()
	if err != nil {
		logger.Error("Invalid alertmanager configuration", "error", err)
		return errorToResponse(err)
	}

	replace, err := parseBooleanHeader(c.Req.Header.Get(configForceReplaceHeader), configForceReplaceHeader)
	if err != nil {
		logger.Error("Failed to parse boolean header", "error", err, "header", configForceReplaceHeader)
		return errorToResponse(err)
	}

	result, err := srv.am.SaveAndApplyExtraConfiguration(c.Req.Context(), c.GetOrgID(), c.SignedInUser, srv.importsAuthz, ec, replace, dryRun, promote)
	if err != nil {
		logger.Error("Failed to save alertmanager configuration", "error", err)
		return errorToResponse(fmt.Errorf("failed to save alertmanager configuration: %w", err))
	}

	apiResp := buildConvertResponse(result)

	logCtx := append(result.LogContext(), "replace", replace)
	if dryRun {
		logger.Debug("Dry run: alertmanager configuration validated successfully", logCtx...)
		return response.JSON(http.StatusOK, apiResp)
	}
	if promote {
		logger.Info("Successfully imported and promoted alertmanager configuration", logCtx...)
	} else {
		logger.Info("Successfully updated alertmanager configuration with imported Prometheus config", logCtx...)
	}
	return response.JSON(http.StatusAccepted, apiResp)
}

func buildConvertResponse(result merge.MergeResult) apimodels.ConvertAlertmanagerResponse {
	resp := apimodels.ConvertAlertmanagerResponse{
		Status: "success",
		Stats: &apimodels.MergeStats{
			AddedRoute:           result.AddedRoute,
			AddedReceivers:       result.AddedReceivers,
			AddedTimeIntervals:   result.AddedTimeIntervals,
			AddedTemplates:       result.AddedTemplates,
			AddedInhibitionRules: result.AddedInhibitionRules,
		},
	}
	if len(result.Receivers) > 0 || len(result.TimeIntervals) > 0 {
		resp.RenameResources = &apimodels.RenameResources{
			Receivers:     result.Receivers,
			TimeIntervals: result.TimeIntervals,
		}
	}
	return resp
}

func (srv *ConvertPrometheusSrv) RouteConvertPrometheusGetAlertmanagerConfig(c *contextmodel.ReqContext) response.Response {
	//nolint:staticcheck // not yet migrated to OpenFeature
	if !srv.featureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingImportAlertmanagerAPI) {
		return response.Error(http.StatusNotImplemented, "Not Implemented", nil)
	}

	logger := srv.logger.FromContext(c.Req.Context())
	ctx := c.Req.Context()

	identifier, err := parseConfigIdentifierHeader(c)
	if err != nil {
		logger.Error("Failed to parse config identifier header", "error", err)
		return errorToResponse(err)
	}

	cfg, err := srv.am.GetAlertmanagerConfiguration(ctx, c.GetOrgID(), false)
	if err != nil {
		logger.Error("failed to get alertmanager configuration", "err", err)
		return errorToResponse(err)
	}

	var extraCfg *apimodels.ExtraConfiguration
	for i := range cfg.ExtraConfigs {
		if cfg.ExtraConfigs[i].Identifier == identifier {
			extraCfg = &cfg.ExtraConfigs[i]
			break
		}
	}

	if extraCfg == nil {
		return errorToResponse(notifier.ErrAlertmanagerExtraConfigNotFound.Errorf("extra configuration not found"))
	}

	sanitizedConfig, err := extraCfg.GetSanitizedAlertmanagerConfigYAML()
	if err != nil {
		return response.Error(http.StatusBadRequest, "Invalid Alertmanager configuration format", err)
	}

	respBody := apimodels.AlertmanagerUserConfig{
		AlertmanagerConfig: sanitizedConfig,
		TemplateFiles:      extraCfg.TemplateFiles,
	}

	resp := convertPrometheusResponse(c, http.StatusOK, respBody)
	resp.SetHeader(configIdentifierHeader, extraCfg.Identifier)

	return resp
}

func (srv *ConvertPrometheusSrv) RouteConvertPrometheusDeleteAlertmanagerConfig(c *contextmodel.ReqContext) response.Response {
	return srv.recordRequest(c, operationDeleteAlertmanager, srv.deleteAlertmanagerConfig(c))
}

func (srv *ConvertPrometheusSrv) deleteAlertmanagerConfig(c *contextmodel.ReqContext) response.Response {
	//nolint:staticcheck // not yet migrated to OpenFeature
	if !srv.featureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingImportAlertmanagerAPI) {
		return response.Error(http.StatusNotImplemented, "Not Implemented", nil)
	}

	logger := srv.requestLogger(c)

	identifier, err := parseConfigIdentifierHeader(c)
	if err != nil {
		logger.Error("Failed to parse config identifier header", "error", err)
		return errorToResponse(err)
	}

	err = srv.am.DeleteExtraConfiguration(c.Req.Context(), c.GetOrgID(), c.SignedInUser, srv.importsAuthz, identifier)
	if err != nil {
		logger.Error("Failed to delete alertmanager configuration", "error", err, "identifier", identifier)
		return errorToResponse(fmt.Errorf("failed to delete alertmanager configuration: %w", err))
	}

	logger.Info("Successfully deleted extra alertmanager configuration", "identifier", identifier)
	return successfulResponse()
}

func (srv *ConvertPrometheusSrv) RouteConvertPrometheusPromoteAlertmanagerConfig(c *contextmodel.ReqContext, identifier string) response.Response {
	return srv.recordRequest(c, operationPromoteAlertmanager, srv.promoteAlertmanagerConfig(c, identifier))
}

func (srv *ConvertPrometheusSrv) promoteAlertmanagerConfig(c *contextmodel.ReqContext, identifier string) response.Response {
	//nolint:staticcheck // not yet migrated to OpenFeature
	if !srv.featureToggles.IsEnabledGlobally(featuremgmt.FlagAlertingImportAlertmanagerAPI) {
		return response.Error(http.StatusNotImplemented, "Not Implemented", nil)
	}

	logger := srv.requestLogger(c)

	stats, err := srv.am.PromoteExtraConfiguration(c.Req.Context(), c.GetOrgID(), c.SignedInUser, srv.importsAuthz, identifier)
	if err != nil {
		logger.Error("Failed to promote alertmanager configuration", "error", err, "identifier", identifier)
		return errorToResponse(fmt.Errorf("failed to promote alertmanager configuration: %w", err))
	}

	logger.Info("Successfully promoted extra alertmanager configuration to main configuration", append(stats.LogContext(), "identifier", identifier)...)
	return response.JSON(http.StatusAccepted, buildConvertResponse(stats))
}

// parseBooleanHeader parses a boolean header value, returning an error if the header
// is present but invalid. If the header is not present, returns (false, nil).
func parseBooleanHeader(header string, headerName string) (bool, error) {
	if header == "" {
		return false, nil
	}
	val, err := strconv.ParseBool(header)
	if err != nil {
		return false, errInvalidHeaderValue(headerName, errors.New("must be 'true' or 'false'"))
	}
	return val, nil
}

func grafanaNamespacesToPrometheus(groups []models.AlertRuleGroupWithFolderFullpath) (map[string][]apimodels.PrometheusRuleGroup, error) {
	result := map[string][]apimodels.PrometheusRuleGroup{}

	for _, group := range groups {
		// Since the folder can be nested but mimirtool does not support nested paths,
		// we need to use only the last folder in the full path.
		// For example, if the current working folder is "general" and the full path is "grafana/some folder/general/production",
		// we should use the "production" folder.

		// SplitFullpath (not filepath.Base) is used because the full path escapes separators
		// within titles and is OS-independent, whereas filepath.Base treats "\" as a separator
		// on Windows and would not unescape titles that contain a slash.
		folder := group.FolderFullpath
		if titles := folderimpl.SplitFullpath(group.FolderFullpath); len(titles) > 0 {
			folder = titles[len(titles)-1]
		}

		promGroup, err := grafanaRuleGroupToPrometheus(group.Title, group.Rules)
		if err != nil {
			return nil, err
		}
		result[folder] = append(result[folder], promGroup)
	}

	return result, nil
}

func grafanaRuleGroupToPrometheus(group string, rules []models.AlertRule) (apimodels.PrometheusRuleGroup, error) {
	if len(rules) == 0 {
		return apimodels.PrometheusRuleGroup{}, nil
	}

	interval := time.Duration(rules[0].IntervalSeconds) * time.Second
	promGroup := apimodels.PrometheusRuleGroup{
		Name:     group,
		Interval: prommodel.Duration(interval),
		Rules:    make([]apimodels.PrometheusRule, len(rules)),
	}

	for i, rule := range rules {
		promDefinition, err := rule.PrometheusRuleDefinition()
		if err != nil {
			return apimodels.PrometheusRuleGroup{}, fmt.Errorf("failed to get the Prometheus definition of the rule with UID %s: %w", rule.UID, err)
		}
		var r apimodels.PrometheusRule
		if err := yaml.Unmarshal([]byte(promDefinition), &r); err != nil {
			return apimodels.PrometheusRuleGroup{}, fmt.Errorf("failed to unmarshal Prometheus rule definition of the rule with UID %s: %w", rule.UID, err)
		}
		promGroup.Rules[i] = r
	}

	return promGroup, nil
}

func successfulResponse() response.Response {
	return response.JSON(http.StatusAccepted, apimodels.ConvertPrometheusResponse{
		Status: "success",
	})
}

// getWorkingFolderUID returns the value of the folderUIDHeader
// if present. Otherwise, it returns the UID of the root folder.
func getWorkingFolderUID(c *contextmodel.ReqContext) string {
	folderUID := strings.TrimSpace(c.Req.Header.Get(folderUIDHeader))
	if folder.IsRootFolderUID(folderUID) {
		return folder.LegacyRootFolderUID // nolint:staticcheck // ""
	}
	return folderUID
}

func namespaceErrorResponse(err error) response.Response {
	if errors.Is(err, dashboards.ErrFolderNotFound) {
		return response.Empty(http.StatusNotFound)
	}

	return toNamespaceErrorResponse(err)
}

// getManagerProperties determines the ManagerProperties to use for rules created via the Prometheus conversion API.
// If the X-Disable-Provenance header is present in the request, returns empty (unmanaged),
// otherwise returns ManagerKindClassicConvertedPrometheus.
func getManagerProperties(ctx *contextmodel.ReqContext) utils.ManagerProperties {
	if _, disabled := ctx.Req.Header[disableProvenanceHeaderName]; disabled {
		return utils.ManagerProperties{}
	}
	return utils.ManagerProperties{Kind: utils.ManagerKindClassicConvertedPrometheus} //nolint:staticcheck
}

func parseNotificationSettingsHeader(ctx *contextmodel.ReqContext) (*models.NotificationSettings, error) {
	var notificationSettings *models.NotificationSettings
	notificationSettingsJSON := ctx.Req.Header.Get(notificationSettingsHeader)

	if notificationSettingsJSON != "" {
		var settings apimodels.AlertRuleNotificationSettings
		var err error

		if err := json.Unmarshal([]byte(notificationSettingsJSON), &settings); err != nil {
			return nil, errInvalidHeaderValue(notificationSettingsHeader, errors.New("invalid JSON"))
		}
		notificationSettings, err = validation.ValidateNotificationSettings(&settings)
		if err != nil {
			return nil, errInvalidHeaderValue(notificationSettingsHeader, err)
		}
	}

	return notificationSettings, nil
}

// parseKeyValuePairs parses a comma-separated list of key=value pairs.
// Expected format: "key1=value1,key2=value2"
func parseKeyValuePairs(input string, headerName string) (map[string]string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return nil, nil
	}

	result := make(map[string]string)

	for pair := range strings.SplitSeq(input, ",") {
		parts := strings.SplitN(strings.TrimSpace(pair), "=", 2)
		if len(parts) != 2 {
			return nil, errInvalidHeaderValue(headerName, errors.New("format should be 'key=value,key2=value2'"))
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		if key == "" || value == "" {
			return nil, errInvalidHeaderValue(headerName, errors.New("keys and values cannot be empty"))
		}

		result[key] = value
	}

	return result, nil
}

// parseExtraLabelsHeader parses the extra labels header value.
// Expected format: "key1=value1,key2=value2"
func parseExtraLabelsHeader(c *contextmodel.ReqContext) (map[string]string, error) {
	labelsStr := strings.TrimSpace(c.Req.Header.Get(extraLabelsHeader))
	return parseKeyValuePairs(labelsStr, extraLabelsHeader)
}

// parseVersionMessageHeader obtains and validates the message header value.
func parseVersionMessageHeader(c *contextmodel.ReqContext) (string, error) {
	str := strings.TrimSpace(c.Req.Header.Get(versionMessageHeader))
	// Limit message to the same as the dashboards message.
	if len(str) > 500 {
		return "", errInvalidHeaderValue(versionMessageHeader, errors.New("must be less than 500 characters"))
	}
	return str, nil
}

// parseExecErrStateHeader returns the error state from the header, or an empty
// state if the header is not set. Values are matched exactly, as in models.ErrStateFromString.
func parseExecErrStateHeader(c *contextmodel.ReqContext) (models.ExecutionErrorState, error) {
	value := strings.TrimSpace(c.Req.Header.Get(execErrStateHeader))
	if value == "" {
		return "", nil
	}
	state, err := models.ErrStateFromString(value)
	if err != nil {
		return "", errInvalidHeaderValue(execErrStateHeader, errors.New("must be one of: OK, Alerting, Error, KeepLast"))
	}
	return state, nil
}

func readConfigIdentifierHeader(c *contextmodel.ReqContext) string {
	if id := strings.TrimSpace(c.Req.Header.Get(configIdentifierHeader)); id != "" {
		return id
	}
	return defaultConfigIdentifier
}

func parseConfigIdentifierHeader(c *contextmodel.ReqContext) (string, error) {
	identifier := readConfigIdentifierHeader(c)
	if errs := k8svalidation.IsDNS1123Subdomain(identifier); len(errs) > 0 {
		return "", errInvalidHeaderValue(configIdentifierHeader, errors.New(strings.Join(errs, ",")))
	}
	if len(identifier) > ualert.UIDMaxLength {
		return "", errInvalidHeaderValue(configIdentifierHeader,
			fmt.Errorf("must be less than %d characters", ualert.UIDMaxLength))
	}
	return identifier, nil
}

// convertPrometheusResponse returns a JSON or YAML response based on the Accept header.
// Default is YAML for backward compatibility with mimirtool.
func convertPrometheusResponse(c *contextmodel.ReqContext, status int, body interface{}) *response.NormalResponse {
	acceptHeader := c.Req.Header.Get("Accept")

	for accept := range strings.SplitSeq(acceptHeader, ",") {
		mediaType, _, err := mime.ParseMediaType(accept)
		if err != nil {
			continue
		}

		if mediaType == "application/json" {
			return response.JSON(status, body)
		}
	}

	return response.YAML(status, body)
}
