// The v1beta1 Dashboard is a thin wrapper around v1. LibraryPanel has its own schema.

package v1beta1

import (
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-app-sdk/resource"
	v1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

const (
	GROUP      = "dashboard.grafana.app"
	VERSION    = "v1beta1"
	APIVERSION = GROUP + "/" + VERSION

	// Resource constants
	DASHBOARD_RESOURCE     = "dashboards"
	LIBRARY_PANEL_RESOURCE = "librarypanels"
)

// Type aliases - v1beta1 and v1 have identical schemas, so we re-use all types directly.
type (
	Dashboard                 = v1.Dashboard
	DashboardList             = v1.DashboardList
	DashboardSpec             = v1.DashboardSpec
	DashboardStatus           = v1.DashboardStatus
	DashboardConversionStatus = v1.DashboardConversionStatus
	DashboardWithAccessInfo   = v1.DashboardWithAccessInfo
	DashboardAccess           = v1.DashboardAccess
	AnnotationPermission      = v1.AnnotationPermission
	AnnotationActions         = v1.AnnotationActions
	DashboardJSONCodec        = v1.DashboardJSONCodec
)

var (
	NewDashboard       = v1.NewDashboard
	NewDashboardSpec   = v1.NewDashboardSpec
	NewDashboardStatus = v1.NewDashboardStatus

	ValidateDashboardSpec = v1.ValidateDashboardSpec
)

var (
	schemaDashboard *resource.SimpleSchema
	kindDashboard   resource.Kind
)

func DashboardKind() resource.Kind            { return kindDashboard }
func DashboardSchema() *resource.SimpleSchema { return schemaDashboard }

var LibraryPanelResourceInfo = utils.NewResourceInfo(GROUP, VERSION,
	LIBRARY_PANEL_RESOURCE, "librarypanel", "LibraryPanel",
	func() runtime.Object { return &LibraryPanel{} },
	func() runtime.Object { return &LibraryPanelList{} },
	utils.TableColumns{},
)

var DashboardResourceInfo = utils.NewResourceInfo(GROUP, VERSION,
	"dashboards", "dashboard", "Dashboard",
	func() runtime.Object { return &Dashboard{} },
	func() runtime.Object { return &DashboardList{} },
	utils.TableColumns{
		Definition: []metav1.TableColumnDefinition{
			{Name: "Name", Type: "string", Format: "name"},
			{Name: "Title", Type: "string", Description: "The dashboard name"},
			{Name: "Tags", Type: "array", Format: "string", Description: "Dashboard tags"},
			{Name: "Created At", Type: "date"},
		},
		Reader: func(obj any) ([]any, error) {
			dash, ok := obj.(*Dashboard)
			if !ok || dash == nil {
				return nil, fmt.Errorf("expected dashboard")
			}
			tags, _, _ := unstructured.NestedStringSlice(dash.Spec.Object, "tags")
			return []any{
				dash.Name,
				dash.Spec.GetNestedString("title"),
				tags,
				dash.CreationTimestamp.UTC().Format(time.RFC3339),
			}, nil
		},
	},
)

var (
	SchemeBuilder      runtime.SchemeBuilder
	localSchemeBuilder = &SchemeBuilder
	AddToScheme        = localSchemeBuilder.AddToScheme
	schemeGroupVersion = schema.GroupVersion{Group: GROUP, Version: VERSION}
)

func init() {
	k := v1.DashboardKind()
	schemaDashboard = resource.NewSimpleSchema(GROUP, VERSION, k.ZeroValue(), k.ZeroListValue(),
		resource.WithKind(k.Kind()), resource.WithPlural(k.Plural()), resource.WithScope(k.Scope()))
	kindDashboard = resource.Kind{Codecs: k.Codecs, Schema: schemaDashboard}
	kindLibraryPanel.Codecs[resource.KindEncodingJSON] = &libraryPanelClientCodec{}
	localSchemeBuilder.Register(addKnownTypes)
}

// addKnownTypes registers v1 types under the v1beta1 group version.
// Since v1beta1 and v1 have identical schemas, the same Go types serve both API versions.
func addKnownTypes(scheme *runtime.Scheme) error {
	scheme.AddKnownTypes(schemeGroupVersion,
		&Dashboard{},
		&DashboardList{},
		&DashboardWithAccessInfo{},
		&LibraryPanel{},
		&LibraryPanelList{},
		&metav1.PartialObjectMetadata{},
		&metav1.PartialObjectMetadataList{},
	)
	metav1.AddToGroupVersion(scheme, schemeGroupVersion)
	return nil
}
