package conversion

import (
	"k8s.io/apimachinery/pkg/conversion"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/schemaversion"
)

func Convert_V0_to_V2(in *dashv0.Dashboard, out *dashv2.Dashboard, scope conversion.Scope, dsIndexProvider schemaversion.DataSourceIndexProvider, leIndexProvider schemaversion.LibraryElementIndexProvider) error {
	return convertV0ToV2(in, out, scope, dsIndexProvider, leIndexProvider, migration.Migrate)
}

func convertV0ToV2(in *dashv0.Dashboard, out *dashv2.Dashboard, scope conversion.Scope, dsIndexProvider schemaversion.DataSourceIndexProvider, leIndexProvider schemaversion.LibraryElementIndexProvider, migrate migrateDashboardFunc) error {
	intermediate := &dashv2beta1.Dashboard{}
	if err := convertV0ToV2beta1(in, intermediate, scope, dsIndexProvider, leIndexProvider, migrate); err != nil {
		return err
	}
	if err := Convert_V2beta1_to_V2(intermediate, out, scope); err != nil {
		return err
	}
	setDefaultGridLayoutPreference(out)
	return nil
}
