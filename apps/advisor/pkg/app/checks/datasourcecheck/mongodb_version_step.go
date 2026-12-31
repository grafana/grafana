package datasourcecheck

import (
	"context"
	"errors"
	"fmt"

	"github.com/Masterminds/semver/v3"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana-app-sdk/logging"
	advisor "github.com/grafana/grafana/apps/advisor/pkg/apis/advisor/v0alpha1"
	"github.com/grafana/grafana/apps/advisor/pkg/app/checks"
	"github.com/grafana/grafana/apps/advisor/pkg/app/metrics"
	"github.com/grafana/grafana/apps/advisor/pkg/translations"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
)

const (
	mongoDBPluginID          = "grafana-mongodb-datasource"
	minSupportedMongoDBMajor = 7
	mongoDBPluginDocsURL     = "https://grafana.com/docs/plugins/grafana-mongodb-datasource"
)

var _ checks.Step = (*mongoDBVersionStep)(nil)

type mongoDBVersionStep struct {
	versionGetter checks.MongoDBVersionGetter
	pluginStore   pluginstore.Store
	isCloud       bool
}

func (s *mongoDBVersionStep) Title() string {
	return translations.StepTitle(CheckID, MongoDBVersionStepID)
}

func (s *mongoDBVersionStep) Description() string {
	return translations.StepDescription(CheckID, MongoDBVersionStepID)
}

func (s *mongoDBVersionStep) Resolution() string {
	return translations.StepResolution(CheckID, MongoDBVersionStepID)
}

func (s *mongoDBVersionStep) ID() string {
	return MongoDBVersionStepID
}

func (s *mongoDBVersionStep) Run(ctx context.Context, log logging.Logger, _ *advisor.CheckSpec, it any) ([]advisor.CheckReportFailure, error) {
	ds, ok := it.(*datasources.DataSource)
	if !ok {
		return nil, fmt.Errorf("invalid item type %T", it)
	}
	if ds.Type != mongoDBPluginID {
		return nil, nil
	}

	// The missing-plugin step already reports these, and without the plugin there is
	// nothing to query.
	if _, exists := s.pluginStore.Plugin(ctx, ds.Type); !exists {
		log.Debug("Skipping MongoDB version check because the plugin is not installed", "datasource_uid", ds.UID)
		return nil, nil
	}

	// The metrics can't carry the stack, so these logs are how affected stacks get listed.
	log = log.With("namespace", request.NamespaceValue(ctx), "datasource_uid", ds.UID)

	// With Forward OAuth Identity the query would run as the check runner rather than the
	// end user, so the result can't be trusted.
	if ds.JsonData != nil && ds.JsonData.Get("oauthPassThru").MustBool(false) {
		log.Info("Unable to query the MongoDB server version", "reason", "data source uses Forward OAuth Identity")
		metrics.MongoDBVersionQueryErrorsTotal.WithLabelValues(metrics.MongoDBVersionReasonUnsupported).Inc()
		return s.unknownVersionFailure(ds), nil
	}

	rawVersion, err := s.versionGetter.GetMongoDBVersion(ctx, ds)
	if errors.Is(err, checks.ErrMongoDBVersionCheckSkipped) {
		log.Debug("Skipping MongoDB version check", "reason", err)
		return nil, nil
	}
	if errors.Is(err, checks.ErrMongoDBVersionUnverifiable) {
		log.Info("Unable to query the MongoDB server version", "reason", err)
		metrics.MongoDBVersionQueryErrorsTotal.WithLabelValues(metrics.MongoDBVersionReasonUnsupported).Inc()
		return s.unknownVersionFailure(ds), nil
	}
	if err != nil {
		log.Error("Failed to query the MongoDB server version", "error", err)
		metrics.MongoDBVersionQueryErrorsTotal.WithLabelValues(metrics.MongoDBVersionReasonQueryFailed).Inc()
		return s.unknownVersionFailure(ds), nil
	}

	version, err := semver.NewVersion(rawVersion)
	if err != nil {
		log.Error("Unable to parse the MongoDB server version", "version", rawVersion, "error", err)
		metrics.MongoDBVersionQueryErrorsTotal.WithLabelValues(metrics.MongoDBVersionReasonUnparseable).Inc()
		return s.failure(ds, fmt.Sprintf("Unable to parse the MongoDB server version %q of data source %s (UID: %s). Verify that the server runs MongoDB %d or later.", rawVersion, ds.Name, ds.UID, minSupportedMongoDBMajor)), nil
	}

	if version.Major() >= minSupportedMongoDBMajor {
		return nil, nil
	}
	log.Info("MongoDB data source is connected to an unsupported MongoDB version", "version", rawVersion)
	return s.failure(ds, fmt.Sprintf("Data source %s (UID: %s) is connected to MongoDB %s. The next version of the MongoDB data source plugin will not support MongoDB versions older than %d.", ds.Name, ds.UID, rawVersion, minSupportedMongoDBMajor)), nil
}

func (s *mongoDBVersionStep) unknownVersionFailure(ds *datasources.DataSource) []advisor.CheckReportFailure {
	return s.failure(ds, fmt.Sprintf("Unable to determine the MongoDB server version of data source %s (UID: %s). Verify that the server runs MongoDB %d or later.", ds.Name, ds.UID, minSupportedMongoDBMajor))
}

func (s *mongoDBVersionStep) failure(ds *datasources.DataSource, moreInfo string) []advisor.CheckReportFailure {
	return []advisor.CheckReportFailure{checks.NewCheckReportFailureWithMoreInfo(
		advisor.CheckReportFailureSeverityHigh,
		s.ID(),
		ds.Name,
		ds.UID,
		s.links(ds),
		moreInfo,
	)}
}

// Cloud users can't change the plugin version, so they only get the upgrade guidance.
func (s *mongoDBVersionStep) links(ds *datasources.DataSource) []advisor.CheckErrorLink {
	links := []advisor.CheckErrorLink{}
	if !s.isCloud {
		links = append(links, checks.NewErrorLink("fix-me", fmt.Sprintf("/connections/datasources/edit/%s", ds.UID)))
	}
	return append(links, checks.NewErrorLink("check-the-documentation", mongoDBPluginDocsURL))
}
