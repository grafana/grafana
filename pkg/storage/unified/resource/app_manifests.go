package resource

// Generated: edits are overwritten. To add a manifest that is compiled into a
// distribution but lives outside apps/, see RegisterAppManifest.

//go:generate sh -c "cd ../../../.. && bash pkg/storage/unified/resource/generate_manifests.sh"

import (
	"github.com/grafana/grafana-app-sdk/app"

	alerting_historian "github.com/grafana/alerting/apps/historian/pkg/apis"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	advisor "github.com/grafana/grafana/apps/advisor/pkg/apis"
	alerting_notifications "github.com/grafana/grafana/apps/alerting/notifications/pkg/apis"
	alerting_rules "github.com/grafana/grafana/apps/alerting/rules/pkg/apis/manifestdata"
	annotation "github.com/grafana/grafana/apps/annotation/pkg/apis"
	collections "github.com/grafana/grafana/apps/collections/pkg/apis/manifestdata"
	correlations "github.com/grafana/grafana/apps/correlations/pkg/apis"
	custom "github.com/grafana/grafana/apps/custom/pkg/apis/manifestdata"
	dashboard "github.com/grafana/grafana/apps/dashboard/pkg/apis"
	dashboardviews "github.com/grafana/grafana/apps/dashboardviews/pkg/apis/manifestdata"
	dashvalidator "github.com/grafana/grafana/apps/dashvalidator/pkg/apis/manifestdata"
	dashvalidator1 "github.com/grafana/grafana/apps/dashvalidator/pkg/generated/manifestdata"
	folder "github.com/grafana/grafana/apps/folder/pkg/apis/manifestdata"
	iam "github.com/grafana/grafana/apps/iam/pkg/apis"
	live "github.com/grafana/grafana/apps/live/pkg/apis/manifestdata"
	logsdrilldown "github.com/grafana/grafana/apps/logsdrilldown/pkg/apis"
	playlist "github.com/grafana/grafana/apps/playlist/pkg/apis/manifestdata"
	plugins "github.com/grafana/grafana/apps/plugins/pkg/apis"
	preferences "github.com/grafana/grafana/apps/preferences/pkg/apis/manifestdata"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/manifestdata"
	quotas "github.com/grafana/grafana/apps/quotas/pkg/apis"
	secret "github.com/grafana/grafana/apps/secret/pkg/apis"
	shorturl "github.com/grafana/grafana/apps/shorturl/pkg/apis"
	userstorage "github.com/grafana/grafana/apps/userstorage/pkg/apis/manifestdata"
	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
)

func generatedAppManifests() []*app.ManifestData {
	// TODO: don't use hardcoded list of manifests when possible.
	return []*app.ManifestData{
		advisor.LocalManifest().ManifestData,
		alerting_notifications.LocalManifest().ManifestData,
		alerting_rules.LocalManifest().ManifestData,
		annotation.LocalManifest().ManifestData,
		coreManifest(collections.Group()),
		correlations.LocalManifest().ManifestData,
		custom.LocalManifest().ManifestData,
		dashboard.LocalManifest().ManifestData,
		dashboardviews.LocalManifest().ManifestData,
		dashvalidator.LocalManifest().ManifestData,
		dashvalidator1.LocalManifest().ManifestData,
		folder.LocalManifest().ManifestData,
		iam.LocalManifest().ManifestData,
		live.LocalManifest().ManifestData,
		logsdrilldown.LocalManifest().ManifestData,
		coreManifest(playlist.Group()),
		plugins.LocalManifest().ManifestData,
		coreManifest(preferences.Group()),
		provisioning.LocalManifest().ManifestData,
		quotas.LocalManifest().ManifestData,
		secret.LocalManifest().ManifestData,
		shorturl.LocalManifest().ManifestData,
		coreManifest(userstorage.Group()),
		alerting_historian.LocalManifest().ManifestData,
	}
}

func coreManifest(group manifest.GroupDefinition) *app.ManifestData {
	md, err := manifestcompat.CoreAppManifest(group)
	if err != nil {
		panic(err)
	}
	return md
}
