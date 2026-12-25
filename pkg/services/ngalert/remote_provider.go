package ngalert

import (
	"context"
	"net/url"

	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/kvstore"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/metrics"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning"
	"github.com/grafana/grafana/pkg/services/ngalert/remote"
	remoteClient "github.com/grafana/grafana/pkg/services/ngalert/remote/client"
	"github.com/grafana/grafana/pkg/setting"
)

// RemoteAlertmanagerDeps are the AlertNG dependencies a RemoteAlertmanagerProvider can use.
type RemoteAlertmanagerDeps struct {
	Cfg            *setting.Cfg
	CfgProvider    configprovider.ConfigProvider
	FeatureToggles featuremgmt.FeatureToggles
	KVStore        kvstore.KVStore
	Crypto         notifier.Crypto
	Metrics        *metrics.NGAlert
	Tracer         tracing.Tracer
	Log            log.Logger
}

// RemoteAlertmanagerSetup is the remote Alertmanager wiring for AlertNG.
type RemoteAlertmanagerSetup struct {
	// Options are passed to the multi-org Alertmanager.
	Options []notifier.Option
	// SkipClustering disables clustering when the remote Alertmanager is used.
	SkipClustering bool
	// LimitsProvider validates template and silence limits. It satisfies both provisioning.LimitsProvider and notifier.LimitsProvider through identical method sets.
	LimitsProvider provisioning.LimitsProvider
}

// RemoteAlertmanagerProvider supplies the remote Alertmanager wiring, so that it can be replaced by an extension.
type RemoteAlertmanagerProvider interface {
	Setup(ctx context.Context, deps RemoteAlertmanagerDeps) RemoteAlertmanagerSetup
}

type ossRemoteAlertmanagerProvider struct{}

func ProvideRemoteAlertmanagerProvider() RemoteAlertmanagerProvider {
	return ossRemoteAlertmanagerProvider{}
}

func (ossRemoteAlertmanagerProvider) Setup(ctx context.Context, deps RemoteAlertmanagerDeps) RemoteAlertmanagerSetup {
	//nolint:staticcheck // not yet migrated to OpenFeature
	if !deps.FeatureToggles.IsEnabled(ctx, featuremgmt.FlagAlertmanagerRemotePrimary) {
		// Limits are enforced at runtime by the alerting library for the local Alertmanager.
		return RemoteAlertmanagerSetup{LimitsProvider: &provisioning.NoopLimitsProvider{}}
	}

	settings := deps.Cfg.UnifiedAlerting.RemoteAlertmanager
	cfg := remote.AlertmanagerConfig{
		BasicAuthPassword: settings.Password,
		DefaultConfig:     deps.Cfg.UnifiedAlerting.DefaultConfiguration,
		TenantID:          settings.TenantID,
		URL:               settings.URL,
		ExternalURL:       deps.Cfg.AppURL,
		SmtpConfig:        remote.LiveSmtpConfig(deps.CfgProvider, deps.Cfg),
		Timeout:           settings.Timeout,
		RuntimeConfig: remoteClient.RuntimeConfig{
			DispatchTimer: notifier.GetDispatchTimer(deps.FeatureToggles).String(),
		},
	}

	deps.Log.Debug("Starting Grafana with remote Alertmanager enabled")
	metrics.RegisterRemoteAlertmanagerInfo(deps.Metrics.Registerer)
	m := deps.Metrics.GetRemoteAlertmanagerMetrics()
	override := remote.NewFactory(cfg, deps.KVStore, deps.Crypto, m, deps.Tracer, deps.FeatureToggles)

	return RemoteAlertmanagerSetup{
		Options:        []notifier.Option{notifier.WithAlertmanagerOverride(override)},
		SkipClustering: true,
		LimitsProvider: remoteLimitsProvider(deps),
	}
}

// remoteLimitsProvider falls back to noop limits when the remote client can not be created.
func remoteLimitsProvider(deps RemoteAlertmanagerDeps) provisioning.LimitsProvider {
	settings := deps.Cfg.UnifiedAlerting.RemoteAlertmanager
	remoteURL, err := url.Parse(settings.URL)
	if err != nil {
		deps.Log.Warn("Failed to parse remote alertmanager URL for limits provider, using noop limits", "error", err)
		return &provisioning.NoopLimitsProvider{}
	}
	mimirCfg := &remoteClient.Config{
		URL:      remoteURL,
		TenantID: settings.TenantID,
		Password: settings.Password,
		Logger:   log.New("ngalert.remote.limits"),
		Timeout:  settings.Timeout,
	}
	mimirClient, err := remoteClient.New(mimirCfg, deps.Metrics.GetRemoteAlertmanagerMetrics(), deps.Tracer)
	if err != nil {
		deps.Log.Warn("Failed to create MimirClient for limits provider, using noop limits", "error", err)
		return &provisioning.NoopLimitsProvider{}
	}
	return provisioning.NewRemoteLimitsProvider(mimirClient)
}
