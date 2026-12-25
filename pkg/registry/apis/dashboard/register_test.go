package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/mux"
	"github.com/grafana/authlib/authn"
	authlib "github.com/grafana/authlib/types"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/managedfields"
	"k8s.io/apiserver/pkg/admission"
	openapinamer "k8s.io/apiserver/pkg/endpoints/openapi"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/storage/storagebackend"
	"k8s.io/client-go/dynamic"
	openapibuilder3 "k8s.io/kube-openapi/pkg/builder3"
	kubecommon "k8s.io/kube-openapi/pkg/common"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana/apps/dashboard/pkg/apis"
	dashinternal "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard"
	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	dashv2 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2"
	dashv2alpha1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2alpha1"
	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration"
	"github.com/grafana/grafana/apps/dashboard/pkg/migration/testutil"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/snapshot"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	"github.com/grafana/grafana/pkg/registry/apis/iam/resourcepermission/rpclient"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	acmock "github.com/grafana/grafana/pkg/services/accesscontrol/mock"
	apiserverbuilder "github.com/grafana/grafana/pkg/services/apiserver/builder"
	apiserverrequest "github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/apiserver/restoptions"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/dashboardsnapshots"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/quota/quotatest"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/storage/legacysql/dualwrite"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/builders"
)

const registeredManagerKind utils.ManagerKind = "test-registered-kind"

const registeredKindService = "test-manager-service"

type testManagerKind struct{}

func (testManagerKind) Kind() utils.ManagerKind { return registeredManagerKind }

func (testManagerKind) CheckAssignment(auth authlib.AuthInfo, _ utils.GrafanaMetaAccessor) error {
	if auth != nil {
		if ids := auth.GetExtra()[authn.ServiceIdentityKey]; len(ids) == 1 && ids[0] == registeredKindService {
			return nil
		}
	}
	return errors.New("not the manager")
}

func (testManagerKind) CheckTransition(oldObj, newObj utils.GrafanaMetaAccessor) (bool, error) {
	oldManager, _ := oldObj.GetManagerProperties()
	newManager, _ := newObj.GetManagerProperties()
	return oldManager.Kind == utils.ManagerKindClassicFP && newManager.Kind == registeredManagerKind, nil //nolint:staticcheck
}

func init() {
	identity.RegisterManagerKind(testManagerKind{})
}

func TestDashboardAPIBuilder_Validate(t *testing.T) {
	oneInt64 := int64(1)
	zeroInt64 := int64(0)

	classicFP := map[string]string{
		utils.AnnoKeyManagerKind:     string(utils.ManagerKindClassicFP), //nolint:staticcheck
		utils.AnnoKeyManagerIdentity: "some-provisioner",
	}
	registered := map[string]string{
		utils.AnnoKeyManagerKind:     string(registeredManagerKind),
		utils.AnnoKeyManagerIdentity: "some-manager",
	}
	kindService := &identity.StaticRequester{
		Type:    authlib.TypeAccessPolicy,
		UserUID: "6f1c2a90-policy",
		AccessTokenClaims: &authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{ServiceIdentity: registeredKindService},
		},
	}
	serverAdmin := &identity.StaticRequester{Type: authlib.TypeUser, UserUID: "server-admin", IsGrafanaAdmin: true}
	newDashboard := func(annotations map[string]string) *dashv1.Dashboard {
		return &dashv1.Dashboard{
			Spec:       common.Unstructured{},
			TypeMeta:   metav1.TypeMeta{Kind: "Dashboard"},
			ObjectMeta: metav1.ObjectMeta{Name: "test", Annotations: annotations},
		}
	}

	tests := []struct {
		name             string
		existingObj      runtime.Object
		collectionDelete bool
		caller           identity.Requester
		deletionOptions  metav1.DeleteOptions
		expectedError    bool
		expectBadRequest bool
	}{
		{
			name:             "should block deletion of provisioned dashboard (classic file provisioning)",
			existingObj:      newDashboard(classicFP),
			deletionOptions:  metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:    true,
			expectBadRequest: true,
		},
		{
			name:             "should block deletion of a dashboard managed by a registered kind",
			existingObj:      newDashboard(registered),
			deletionOptions:  metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:    true,
			expectBadRequest: true,
		},
		{
			name:             "should block a server admin deleting a dashboard managed by a registered kind",
			existingObj:      newDashboard(registered),
			caller:           serverAdmin,
			deletionOptions:  metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:    true,
			expectBadRequest: true,
		},
		{
			name:            "should allow the registered kind's manager to delete its dashboard",
			existingObj:     newDashboard(registered),
			caller:          kindService,
			deletionOptions: metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:   false,
		},
		{
			name:             "should block the registered kind's manager from deleting a classic file provisioned dashboard",
			existingObj:      newDashboard(classicFP),
			caller:           kindService,
			deletionOptions:  metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:    true,
			expectBadRequest: true,
		},
		{
			name:            "should not run the check for a registered kind if grace period is set to 0",
			existingObj:     newDashboard(registered),
			deletionOptions: metav1.DeleteOptions{GracePeriodSeconds: &zeroInt64},
			expectedError:   false,
		},
		{
			name:             "should not run the check for a registered kind on DeleteCollection requests",
			existingObj:      newDashboard(registered),
			collectionDelete: true,
			deletionOptions:  metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:    false,
		},
		{
			name: "should allow deletion of a registered kind without a manager identity",
			existingObj: newDashboard(map[string]string{
				utils.AnnoKeyManagerKind: string(registeredManagerKind),
			}),
			deletionOptions: metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:   false,
		},
		{
			name:            "should return an error if the existing dashboard is missing",
			deletionOptions: metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:   true,
		},
		{
			name:            "should allow deletion of non-provisioned dashboard",
			existingObj:     newDashboard(nil),
			deletionOptions: metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:   false,
		},
		{
			name: "should allow deletion of dashboard managed by a non-classic-FP manager",
			existingObj: newDashboard(map[string]string{
				utils.AnnoKeyManagerKind:     "some-other-manager",
				utils.AnnoKeyManagerIdentity: "some-identity",
			}),
			deletionOptions: metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:   false,
		},
		{
			name:             "should still run the check for delete if grace period is not 0",
			existingObj:      newDashboard(classicFP),
			deletionOptions:  metav1.DeleteOptions{GracePeriodSeconds: &oneInt64},
			expectedError:    true,
			expectBadRequest: true,
		},
		{
			name:            "should not run the check for delete if grace period is set to 0",
			existingObj:     newDashboard(classicFP),
			deletionOptions: metav1.DeleteOptions{GracePeriodSeconds: &zeroInt64},
			expectedError:   false,
		},
		{
			name:             "should not run the check for DeleteCollection requests",
			existingObj:      newDashboard(classicFP),
			collectionDelete: true,
			deletionOptions:  metav1.DeleteOptions{GracePeriodSeconds: nil},
			expectedError:    false,
		},
	}
	for _, standalone := range []bool{false, true} {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("standalone=%t/%s", standalone, tt.name), func(t *testing.T) {
				name := "test"
				if tt.collectionDelete {
					name = ""
				}

				ctx := t.Context()
				if tt.caller != nil {
					ctx = identity.WithRequester(ctx, tt.caller)
				}

				b := &DashboardsAPIBuilder{isStandalone: standalone}
				err := b.Validate(ctx, admission.NewAttributesRecord(
					nil,
					tt.existingObj,
					dashv1.DashboardResourceInfo.GroupVersionKind(),
					"stacks-123",
					name,
					dashv1.DashboardResourceInfo.GroupVersionResource(),
					"",
					admission.Operation("DELETE"),
					&tt.deletionOptions,
					true,
					&user.SignedInUser{},
				), nil)

				if tt.expectedError {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
				if tt.expectBadRequest {
					require.True(t, apierrors.IsBadRequest(err), "expected a 400, got %v", err)
					require.EqualError(t, err, dashboards.ErrDashboardCannotDeleteProvisionedDashboard.Reason)
				}
			})
		}
	}
}

func TestDashboardAPIBuilder_ValidateRejectsV2SpecOnV0AndV1(t *testing.T) {
	v2Spec := map[string]any{
		"title":    "Provisioned dashboard",
		"elements": map[string]any{},
		"layout":   map[string]any{"kind": "GridLayout"},
	}
	v1Spec := map[string]any{"title": "Provisioned dashboard", "panels": []any{}}
	objectMeta := metav1.ObjectMeta{Name: "test", Namespace: "default"}
	v1Dashboard := func(spec map[string]any) *dashv1.Dashboard {
		return &dashv1.Dashboard{ObjectMeta: objectMeta, Spec: common.Unstructured{Object: spec}}
	}
	v0Dashboard := func(spec map[string]any) *dashv0.Dashboard {
		return &dashv0.Dashboard{ObjectMeta: objectMeta, Spec: common.Unstructured{Object: spec}}
	}

	tests := []struct {
		name    string
		op      admission.Operation
		obj     runtime.Object
		oldObj  runtime.Object
		gvk     schema.GroupVersionKind
		gvr     schema.GroupVersionResource
		wantErr bool
	}{
		{
			name:    "rejects a v2 spec created through v1",
			op:      admission.Create,
			obj:     v1Dashboard(v2Spec),
			gvk:     dashv1.DashboardResourceInfo.GroupVersionKind(),
			gvr:     dashv1.DashboardResourceInfo.GroupVersionResource(),
			wantErr: true,
		},
		{
			name:    "rejects a v2 spec created through v0alpha1",
			op:      admission.Create,
			obj:     v0Dashboard(v2Spec),
			gvk:     dashv0.DashboardResourceInfo.GroupVersionKind(),
			gvr:     dashv0.DashboardResourceInfo.GroupVersionResource(),
			wantErr: true,
		},
		{
			name:    "rejects a v2 spec updated through v1",
			op:      admission.Update,
			obj:     v1Dashboard(v2Spec),
			oldObj:  v1Dashboard(v1Spec),
			gvk:     dashv1.DashboardResourceInfo.GroupVersionKind(),
			gvr:     dashv1.DashboardResourceInfo.GroupVersionResource(),
			wantErr: true,
		},
		{
			name:    "rejects a v2 spec updated through v0alpha1",
			op:      admission.Update,
			obj:     v0Dashboard(v2Spec),
			oldObj:  v0Dashboard(v1Spec),
			gvk:     dashv0.DashboardResourceInfo.GroupVersionKind(),
			gvr:     dashv0.DashboardResourceInfo.GroupVersionResource(),
			wantErr: true,
		},
		{
			name:   "allows a v1 spec updated through v1",
			op:     admission.Update,
			obj:    v1Dashboard(v1Spec),
			oldObj: v1Dashboard(v1Spec),
			gvk:    dashv1.DashboardResourceInfo.GroupVersionKind(),
			gvr:    dashv1.DashboardResourceInfo.GroupVersionResource(),
		},
		{
			// Dashboards already stored with a v2 spec must stay repairable with a v1 write
			name:   "allows a v1 spec over a stored v2 spec through v0alpha1",
			op:     admission.Update,
			obj:    v0Dashboard(v1Spec),
			oldObj: v0Dashboard(v2Spec),
			gvk:    dashv0.DashboardResourceInfo.GroupVersionKind(),
			gvr:    dashv0.DashboardResourceInfo.GroupVersionResource(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dashboardService := dashboards.NewFakeDashboardService(t)
			dashboardService.On("ValidateBasicDashboardProperties", mock.Anything, mock.Anything, mock.Anything).Return(nil)
			b := &DashboardsAPIBuilder{
				dashboardService: dashboardService,
				QuotaService:     quotatest.New(false, nil),
			}

			var opts runtime.Object = &metav1.CreateOptions{}
			if tt.op == admission.Update {
				opts = &metav1.UpdateOptions{}
			}
			err := b.Validate(t.Context(), admission.NewAttributesRecord(
				tt.obj, tt.oldObj, tt.gvk, "default", "test", tt.gvr, "", tt.op, opts, false, nil,
			), nil)

			if tt.wantErr {
				require.True(t, apierrors.IsBadRequest(err), "expected a 400, got %v", err)
				require.EqualError(t, err, dashboards.LooksLikeV2SpecMessage)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// Storage rejects a root folder create the user may not make with a 403 that carries no reason or
// message, so v2 creates are checked at admission instead, the way every other folder already is.
func TestDashboardAPIBuilder_ValidateCreateInRootFolder(t *testing.T) {
	requester := &identity.StaticRequester{Type: authlib.TypeUser, OrgID: 1, UserID: 1, UserUID: "u1", Namespace: "default"}
	v2Dashboard := &dashv2.Dashboard{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "new-"},
		Spec:       dashv2.DashboardSpec{Title: "New dashboard"},
	}
	v2InGeneralFolder := &dashv2.Dashboard{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: "new-",
			Annotations:  map[string]string{utils.AnnoKeyFolder: accesscontrol.GeneralFolderUID},
		},
		Spec: dashv2.DashboardSpec{Title: "New dashboard"},
	}
	v2beta1Dashboard := &dashv2beta1.Dashboard{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "new-"},
		Spec:       dashv2beta1.DashboardSpec{Title: "New dashboard"},
	}
	v2alpha1Dashboard := &dashv2alpha1.Dashboard{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "new-"},
		Spec:       dashv2alpha1.DashboardSpec{Title: "New dashboard"},
	}
	v1Dashboard := &dashv1.Dashboard{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "new-"},
		Spec:       common.Unstructured{Object: map[string]any{"title": "New dashboard"}},
	}

	tests := []struct {
		name           string
		obj            runtime.Object
		gvk            schema.GroupVersionKind
		gvr            schema.GroupVersionResource
		allowed        bool
		noAccessClient bool
		dryRun         bool
		wantChecks     int
		wantFolder     string
		wantErr        string
	}{
		{
			name:       "rejects a v2 create the user may not make with a Forbidden status",
			obj:        v2Dashboard,
			gvk:        dashv2.DashboardResourceInfo.GroupVersionKind(),
			gvr:        dashv2.DashboardResourceInfo.GroupVersionResource(),
			wantChecks: 1,
			wantErr:    "folders.folder.grafana.app is forbidden: access denied to folder",
		},
		{
			name:       "allows a v2 create the user may make",
			obj:        v2Dashboard,
			gvk:        dashv2.DashboardResourceInfo.GroupVersionKind(),
			gvr:        dashv2.DashboardResourceInfo.GroupVersionResource(),
			allowed:    true,
			wantChecks: 1,
		},
		{
			name:       "checks a v2 create in the general folder against that folder",
			obj:        v2InGeneralFolder,
			gvk:        dashv2.DashboardResourceInfo.GroupVersionKind(),
			gvr:        dashv2.DashboardResourceInfo.GroupVersionResource(),
			wantChecks: 1,
			wantFolder: accesscontrol.GeneralFolderUID,
			wantErr:    `folders.folder.grafana.app "general" is forbidden: access denied to folder`,
		},
		{
			name:       "rejects a v2beta1 create the user may not make",
			obj:        v2beta1Dashboard,
			gvk:        dashv2beta1.DashboardResourceInfo.GroupVersionKind(),
			gvr:        dashv2beta1.DashboardResourceInfo.GroupVersionResource(),
			wantChecks: 1,
			wantErr:    "folders.folder.grafana.app is forbidden: access denied to folder",
		},
		{
			name:       "rejects a v2alpha1 create the user may not make",
			obj:        v2alpha1Dashboard,
			gvk:        dashv2alpha1.DashboardResourceInfo.GroupVersionKind(),
			gvr:        dashv2alpha1.DashboardResourceInfo.GroupVersionResource(),
			wantChecks: 1,
			wantErr:    "folders.folder.grafana.app is forbidden: access denied to folder",
		},
		{
			name:   "skips the check for a dry run",
			obj:    v2Dashboard,
			gvk:    dashv2.DashboardResourceInfo.GroupVersionKind(),
			gvr:    dashv2.DashboardResourceInfo.GroupVersionResource(),
			dryRun: true,
		},
		{
			name: "leaves a v1 create to storage",
			obj:  v1Dashboard,
			gvk:  dashv1.DashboardResourceInfo.GroupVersionKind(),
			gvr:  dashv1.DashboardResourceInfo.GroupVersionResource(),
		},
		{
			name:           "leaves a v2 create to storage when no access client is configured",
			obj:            v2Dashboard,
			gvk:            dashv2.DashboardResourceInfo.GroupVersionKind(),
			gvr:            dashv2.DashboardResourceInfo.GroupVersionResource(),
			noAccessClient: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var checks []authlib.CheckRequest
			var folders []string
			dashboardService := dashboards.NewFakeDashboardService(t)
			dashboardService.On("ValidateBasicDashboardProperties", mock.Anything, mock.Anything, mock.Anything).Return(nil)
			b := &DashboardsAPIBuilder{
				dashboardService: dashboardService,
				QuotaService:     quotatest.New(false, nil),
			}
			if !tt.noAccessClient {
				b.accessClient = &recordingAccessClient{
					check: func(_ context.Context, _ authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
						checks = append(checks, req)
						folders = append(folders, folder)
						return authlib.CheckResponse{Allowed: tt.allowed, Zookie: authlib.NoopZookie{}}, nil
					},
				}
			}

			err := b.Validate(identity.WithRequester(t.Context(), requester), admission.NewAttributesRecord(
				tt.obj, nil, tt.gvk, "default", "", tt.gvr, "", admission.Create, &metav1.CreateOptions{}, tt.dryRun, nil,
			), nil)

			if tt.wantErr != "" {
				require.True(t, apierrors.IsForbidden(err), "expected Forbidden, got: %v", err)
				require.Equal(t, metav1.StatusReasonForbidden, apierrors.ReasonForError(err))
				require.EqualError(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, checks, tt.wantChecks)
			for i := range checks {
				require.Equal(t, authlib.CheckRequest{
					Verb:      utils.VerbCreate,
					Group:     dashv1.DashboardResourceInfo.GroupVersionResource().Group,
					Resource:  dashv1.DashboardResourceInfo.GroupVersionResource().Resource,
					Namespace: "default",
				}, checks[i])
				require.Equal(t, tt.wantFolder, folders[i], "the root folder is checked the way storage checks it")
			}
		})
	}
}

func TestDashboardAPIBuilder_StandaloneLibraryPanelAdmissionEnforcesAccess(t *testing.T) {
	requester := &identity.StaticRequester{
		Type:      authlib.TypeServiceAccount,
		UserID:    42,
		UserUID:   "viewer-service-account",
		OrgID:     1,
		Namespace: "stacks-1",
	}

	tests := []struct {
		name           string
		operation      admission.Operation
		expectedVerb   string
		folderUID      string
		expectedFolder string
	}{
		{
			name:           "create in a folder",
			operation:      admission.Create,
			expectedVerb:   utils.VerbCreate,
			folderUID:      "folder-a",
			expectedFolder: "folder-a",
		},
		{
			name:           "update at the root",
			operation:      admission.Update,
			expectedVerb:   utils.VerbUpdate,
			expectedFolder: accesscontrol.GeneralFolderUID,
		},
		{
			name:           "delete from a folder",
			operation:      admission.Delete,
			expectedVerb:   utils.VerbDelete,
			folderUID:      "folder-b",
			expectedFolder: "folder-b",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotIdentity authlib.AuthInfo
			var gotRequest authlib.CheckRequest
			var gotFolder string
			accessClient := &recordingAccessClient{
				check: func(_ context.Context, info authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
					gotIdentity = info
					gotRequest = req
					gotFolder = folder
					return authlib.CheckResponse{Allowed: false, Zookie: authlib.NoopZookie{}}, nil
				},
			}
			dashboardBuilder := NewAPIService(
				accessClient,
				nil,
				testutil.NewDataSourceProvider(testutil.StandardTestConfig),
				testutil.NewLibraryElementProvider(),
				nil,
				nil,
				nil,
				nil,
				NoopDashboardLifecycleExtras{},
				NoopNotebookDeleteExtras{},
			)
			require.True(t, dashboardBuilder.isStandalone)
			admissionPlugin := apiserverbuilder.NewAdmissionFromBuilders([]apiserverbuilder.APIGroupBuilder{dashboardBuilder})

			panel := &dashv0.LibraryPanel{
				TypeMeta: metav1.TypeMeta{
					APIVersion: dashv0.LibraryPanelResourceInfo.GroupVersion().String(),
					Kind:       dashv0.LibraryPanelResourceInfo.GroupVersionKind().Kind,
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      "panel-a",
					Namespace: "stacks-1",
				},
			}
			if tt.folderUID != "" {
				panel.SetAnnotations(map[string]string{utils.AnnoKeyFolder: tt.folderUID})
			}

			var object, oldObject runtime.Object
			switch tt.operation {
			case admission.Delete:
				oldObject = panel
			case admission.Update:
				object = panel
				oldObject = panel.DeepCopy()
			default:
				object = panel
			}
			ctx := identity.WithRequester(t.Context(), requester)
			err := admissionPlugin.Validate(ctx, admission.NewAttributesRecord(
				object,
				oldObject,
				dashv0.LibraryPanelResourceInfo.GroupVersionKind(),
				"stacks-1",
				panel.Name,
				dashv0.LibraryPanelResourceInfo.GroupVersionResource(),
				"",
				tt.operation,
				nil,
				false,
				requester,
			), nil)

			require.True(t, apierrors.IsForbidden(err), "standalone admission must reject a denied %s", tt.operation)
			require.Same(t, requester, gotIdentity)
			require.Equal(t, authlib.CheckRequest{
				Verb:      tt.expectedVerb,
				Group:     dashv0.LibraryPanelResourceInfo.GroupVersionResource().Group,
				Resource:  dashv0.LibraryPanelResourceInfo.GroupVersionResource().Resource,
				Namespace: "stacks-1",
				Name:      "panel-a",
			}, gotRequest)
			require.Equal(t, tt.expectedFolder, gotFolder)
		})
	}
}

func TestDashboardAPIBuilder_EmbeddedLibraryPanelFinalStorageKeepsAccessBoundary(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, dashv0.AddToScheme(scheme))
	codecs := serializer.NewCodecFactory(scheme)
	optsGetter, err := restoptions.NewRESTOptionsGetterMemory(storagebackend.Config{
		Codec: codecs.LegacyCodec(dashv0.LibraryPanelResourceInfo.GroupVersion()),
	}, nil)
	require.NoError(t, err)

	tests := []struct {
		name          string
		selectStorage func(legacy, unified grafanarest.Storage) grafanarest.Storage
	}{
		{
			name: "legacy storage selected",
			selectStorage: func(legacy, _ grafanarest.Storage) grafanarest.Storage {
				return legacy
			},
		},
		{
			name: "unified storage selected",
			selectStorage: func(_, unified grafanarest.Storage) grafanarest.Storage {
				return unified
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var selectedStorage grafanarest.Storage
			builder := &DashboardsAPIBuilder{
				iamFeatures: iamapi.Features{ResourcePermissionsAPI: true},
			}
			groupInfo := &genericapiserver.APIGroupInfo{
				VersionedResourcesStorageMap: map[string]map[string]rest.Storage{},
			}
			err := builder.storageForVersion(
				groupInfo,
				apiserverbuilder.APIGroupOptions{
					Scheme:     scheme,
					OptsGetter: optsGetter,
					DualWriteBuilder: func(_ schema.GroupResource, legacy, unified grafanarest.Storage) (grafanarest.Storage, error) {
						selectedStorage = tt.selectStorage(legacy, unified)
						return selectedStorage, nil
					},
				},
				dashv0.DashboardResourceInfo,
				&dashv0.LibraryPanelResourceInfo,
				nil,
				func(runtime.Object, *dashinternal.DashboardAccess) (runtime.Object, error) {
					return &dashv0.DashboardWithAccessInfo{}, nil
				},
			)
			require.NoError(t, err)

			versionStorage := groupInfo.VersionedResourcesStorageMap[dashv0.LibraryPanelResourceInfo.GroupVersion().Version]
			installedStorage := versionStorage[dashv0.LibraryPanelResourceInfo.StoragePath()]
			var wrapper *libraryPanelAccessStorage
			switch typed := installedStorage.(type) {
			case *libraryPanelAccessStorage:
				wrapper = typed
			case *libraryPanelAccessStorageWithWatch:
				wrapper = typed.libraryPanelAccessStorage
			}
			ok := wrapper != nil
			require.True(t, ok)
			require.Same(t, selectedStorage, wrapper.store)

			_, dashboardWrapped := versionStorage[dashv0.DashboardResourceInfo.StoragePath()].(*libraryPanelAccessStorage)
			require.False(t, dashboardWrapped, "library panel authorization must not wrap dashboard storage")
		})
	}
}

func TestDashboardAPIBuilder_LibraryPanelFolderValidationForProvisioningIdentity(t *testing.T) {
	ctx, _, err := identity.WithProvisioningIdentity(t.Context(), "stacks-1")
	require.NoError(t, err)
	ctx = k8srequest.WithNamespace(ctx, "stacks-1")
	missingFolderBuilder := &DashboardsAPIBuilder{
		folderClientProvider: &staticHandlerProvider{handler: &variableFolderAccessHandler{notFoundAccessSubresource: true}},
	}

	t.Run("allows a repository managed resource when the folder is not visible yet", func(t *testing.T) {
		panel := testLibraryPanel("panel-a", "provisioned-folder")
		accessor, err := utils.MetaAccessor(panel)
		require.NoError(t, err)
		accessor.SetManagerProperties(utils.ManagerProperties{
			Kind:     utils.ManagerKindRepo,
			Identity: "library-panels-repo",
		})

		require.NoError(t, missingFolderBuilder.validateLibraryPanelFolder(ctx, panel))
	})

	t.Run("still rejects an unmanaged resource with a missing folder", func(t *testing.T) {
		err := missingFolderBuilder.validateLibraryPanelFolder(ctx, testLibraryPanel("panel-a", "missing-folder"))
		require.True(t, apierrors.IsNotFound(err))
	})
}

func TestDashboardAPIBuilder_StandaloneLibraryPanelMoveRequiresSourceAndDestinationAccess(t *testing.T) {
	requester := &identity.StaticRequester{
		Type:      authlib.TypeServiceAccount,
		UserID:    42,
		UserUID:   "folder-limited-service-account",
		OrgID:     1,
		Namespace: "stacks-1",
	}
	type authorizationCheck struct {
		verb   string
		folder string
	}
	checks := make([]authorizationCheck, 0, 2)
	accessClient := &recordingAccessClient{
		check: func(_ context.Context, _ authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
			checks = append(checks, authorizationCheck{verb: req.Verb, folder: folder})
			return authlib.CheckResponse{
				Allowed: req.Verb == utils.VerbUpdate && folder == "source-folder",
				Zookie:  authlib.NoopZookie{},
			}, nil
		},
	}
	dashboardBuilder := NewAPIService(
		accessClient,
		nil,
		testutil.NewDataSourceProvider(testutil.StandardTestConfig),
		testutil.NewLibraryElementProvider(),
		nil,
		nil,
		nil,
		nil,
		NoopDashboardLifecycleExtras{},
		NoopNotebookDeleteExtras{},
	)
	admissionPlugin := apiserverbuilder.NewAdmissionFromBuilders([]apiserverbuilder.APIGroupBuilder{dashboardBuilder})

	oldPanel := &dashv0.LibraryPanel{ObjectMeta: metav1.ObjectMeta{
		Name:        "panel-a",
		Namespace:   "stacks-1",
		Annotations: map[string]string{utils.AnnoKeyFolder: "source-folder"},
	}}
	updatedPanel := oldPanel.DeepCopy()
	updatedPanel.SetAnnotations(map[string]string{utils.AnnoKeyFolder: "destination-folder"})
	ctx := identity.WithRequester(t.Context(), requester)
	err := admissionPlugin.Validate(ctx, admission.NewAttributesRecord(
		updatedPanel,
		oldPanel,
		dashv0.LibraryPanelResourceInfo.GroupVersionKind(),
		"stacks-1",
		updatedPanel.Name,
		dashv0.LibraryPanelResourceInfo.GroupVersionResource(),
		"",
		admission.Update,
		nil,
		false,
		requester,
	), nil)

	require.True(t, apierrors.IsForbidden(err), "moving a panel must require destination-folder access")
	require.Equal(t, []authorizationCheck{
		{verb: utils.VerbUpdate, folder: "source-folder"},
		{verb: utils.VerbCreate, folder: "destination-folder"},
	}, checks)
}

type recordingAccessClient struct {
	check func(context.Context, authlib.AuthInfo, authlib.CheckRequest, string) (authlib.CheckResponse, error)
}

func TestValidateLibraryPanelDeleteChecksUnifiedReferences(t *testing.T) {
	tests := []struct {
		name      string
		totalHits int64
		forbidden bool
	}{
		{name: "unreferenced panel", totalHits: 0},
		{name: "connected panel", totalHits: 1, forbidden: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var captured *resourcepb.ResourceSearchRequest
			client := &recordingResourceClient{search: func(ctx context.Context, request *resourcepb.ResourceSearchRequest) (*resourcepb.ResourceSearchResponse, error) {
				require.True(t, identity.IsServiceIdentity(ctx), "referential-integrity search must include hidden dashboards")
				requester, err := identity.GetRequester(ctx)
				require.NoError(t, err)
				require.Equal(t, "stacks-1", requester.GetNamespace())
				captured = request
				return &resourcepb.ResourceSearchResponse{TotalHits: tt.totalHits}, nil
			}}
			builder := &DashboardsAPIBuilder{unified: client}

			err := builder.validateLibraryPanelDelete(t.Context(), "panel-a", "stacks-1")
			if tt.forbidden {
				require.True(t, apierrors.IsForbidden(err))
			} else {
				require.NoError(t, err)
			}
			require.NotNil(t, captured)
			require.Equal(t, int64(1), captured.Limit)
			require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, captured.ResultFormat)
			require.Equal(t, []string{resource.SEARCH_FIELD_NAME}, captured.Fields)
			require.Equal(t, "stacks-1", captured.Options.Key.Namespace)
			require.Equal(t, dashv0.DASHBOARD_RESOURCE, captured.Options.Key.Resource)
			require.Equal(t, builders.DASHBOARD_LIBRARY_PANEL_REFERENCE, captured.Options.Fields[0].Key)
			require.Equal(t, []string{"panel-a"}, captured.Options.Fields[0].Values)
		})
	}
}

type recordingResourceClient struct {
	resource.ResourceClient
	search func(context.Context, *resourcepb.ResourceSearchRequest) (*resourcepb.ResourceSearchResponse, error)
}

func (c *recordingResourceClient) Search(ctx context.Context, request *resourcepb.ResourceSearchRequest, _ ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	return c.search(ctx, request)
}

func (c *recordingAccessClient) Check(ctx context.Context, info authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
	return c.check(ctx, info, req, folder)
}

func (c *recordingAccessClient) Compile(_ context.Context, _ authlib.AuthInfo, _ authlib.ListRequest) (authlib.ItemChecker, authlib.Zookie, error) {
	return nil, authlib.NoopZookie{}, nil
}

func (c *recordingAccessClient) BatchCheck(_ context.Context, _ authlib.AuthInfo, _ authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	return authlib.BatchCheckResponse{}, nil
}

// TestCodecPathResourcesRegisterOneVersionPerType guards apimachinery's LegacyCodec version-order
// fallback (see assertNoTypeSpansMultipleGVKs).
func TestCodecPathResourcesRegisterOneVersionPerType(t *testing.T) {
	migration.ResetForTesting()
	migration.Initialize(testutil.NewDataSourceProvider(testutil.StandardTestConfig), testutil.NewLibraryElementProvider(), migration.DefaultCacheTTL)

	scheme := runtime.NewScheme()
	b := &DashboardsAPIBuilder{}
	require.NoError(t, b.InstallSchema(scheme))

	assertNoTypeSpansMultipleGVKs(t, scheme)
}

// commonMultiVersionTypes are known-safe external version exceptions to assertNoTypeSpansMultipleGVKs: k8s bookkeeping
// types every group-version registers by convention (never round-trip through Storage.Create), plus
// v1beta1's documented type aliases to v1 (Dashboard's StorageOptions sets Scheme, so it never takes
// the codec path, and declares a per-version GVK, so the shared type cannot resolve to the wrong
// version either; DashboardWithAccessInfo is a read-only /dto response, also never written).
// Add here on exception basis with a description.
var commonMultiVersionTypes = func() map[reflect.Type]bool {
	m := map[reflect.Type]bool{}
	for _, o := range []runtime.Object{
		&metav1.WatchEvent{}, &metav1.InternalEvent{}, &metav1.ListOptions{}, &metav1.GetOptions{},
		&metav1.DeleteOptions{}, &metav1.CreateOptions{}, &metav1.UpdateOptions{}, &metav1.PatchOptions{},
		&metav1.PartialObjectMetadata{}, &metav1.PartialObjectMetadataList{},
		&dashv1.Dashboard{}, &dashv1.DashboardList{}, &dashv1.DashboardWithAccessInfo{},
	} {
		m[reflect.TypeOf(o).Elem()] = true
	}
	return m
}()

// assertNoTypeSpansMultipleGVKs fails if any type a real InstallSchema registers has 2+
// GroupVersionKinds, or is registered at runtime.APIVersionInternal before any external version. Either shape activates
// apimachinery's LegacyCodec order-fallback (a type sharing a GVK with the internal version, or with
// another external version, has no exact match in the codec's version list), which would let
// preferred_api_version silently pick the persisted version instead of only discovery order. A
// same-struct hub isn't required: a distinct internal-only struct plus distinct external structs hits
// the same fallback, since the fallback keys on the object's own GVK never exactly matching the
// codec's target list, not on the Go type being reused. Walks every registered type rather than a
// hardcoded list, so a new resource is covered too.
func assertNoTypeSpansMultipleGVKs(t *testing.T, scheme *runtime.Scheme) {
	t.Helper()
	byType := map[reflect.Type][]schema.GroupVersionKind{}
	for gvk, typ := range scheme.AllKnownTypes() {
		internal := gvk.Version == runtime.APIVersionInternal
		if commonMultiVersionTypes[typ] && (!internal || typ == reflect.TypeFor[metav1.InternalEvent]()) {
			continue
		}
		obj, ok := reflect.TypeAssert[runtime.Object](reflect.New(typ))
		if !ok {
			continue
		}
		if unversioned, ok := scheme.IsUnversioned(obj); ok && unversioned {
			continue // e.g. metav1.Status - genuinely version-independent, not a codec-fallback risk
		}
		if internal {
			kinds, _, err := scheme.ObjectKinds(obj)
			require.NoError(t, err)
			require.NotEqualf(t, runtime.APIVersionInternal, kinds[0].Version,
				"%s is registered at the internal version (%v) before any external version - a hub type never "+
					"exactly matches any external version in the LegacyCodec's list, so encoding it always hits "+
					"the order-fallback and lets preferred_api_version pick the persisted version", typ, gvk)
			continue
		}
		byType[typ] = append(byType[typ], gvk)
	}
	for typ, gvks := range byType {
		require.Lenf(t, gvks, 1,
			"%s is registered at %v - a Go type shared across group versions activates the LegacyCodec "+
				"order-fallback, so preferred_api_version would now silently pick the persisted version "+
				"for this type instead of only ordering API discovery", typ, gvks)
	}
}

// gvkRecorder captures the GVK each store's storage options declare.
type gvkRecorder struct {
	recorded []apistore.StorageOptions
}

func (r *gvkRecorder) GetRESTOptions(schema.GroupResource, runtime.Object) (generic.RESTOptions, error) {
	return generic.RESTOptions{}, nil
}

func (r *gvkRecorder) WithStorageOptions(opts apistore.StorageOptions) generic.RESTOptionsGetter {
	r.recorded = append(r.recorded, opts)
	return r
}

// Every dashboard version installs its own store against the one shared
// GroupResource, so the version a store persists as can only come from its
// declared GVK. It matters most for v1beta1 and v1: they are the same Go type
// (see commonMultiVersionTypes), so nothing about the type itself tells the two
// stores apart.
func TestDashboardStorageDeclaresPerVersionGVK(t *testing.T) {
	recorder := &gvkRecorder{}
	opts := apiserverbuilder.APIGroupOptions{
		Scheme:     runtime.NewScheme(),
		OptsGetter: recorder,
	}
	// Standalone keeps dashboardStorageOpts off the feature toggles and the
	// legacy permission service, which a bare builder does not have.
	b := &DashboardsAPIBuilder{isStandalone: true}

	for _, info := range []utils.ResourceInfo{
		dashv0.DashboardResourceInfo,
		dashv1beta1.DashboardResourceInfo,
		dashv1.DashboardResourceInfo,
		dashv2alpha1.DashboardResourceInfo,
		dashv2beta1.DashboardResourceInfo,
		dashv2.DashboardResourceInfo,
	} {
		opts.StorageOptsGetterFor(info, b.dashboardStorageOpts())
	}

	got := make([]schema.GroupVersionKind, 0, len(recorder.recorded))
	for _, so := range recorder.recorded {
		got = append(got, so.GVK)
		// The options every version shares must survive being paired per version.
		require.True(t, so.EnableFolderSupport, "%s lost folder support", so.GVK)
		require.Equal(t, apistore.DeprecatedID_Required, so.DeprecatedInternalID, "%s lost the internal ID", so.GVK)
		require.NotNil(t, so.Permissions, "%s lost its default permission setter", so.GVK)
	}

	group := dashv0.DashboardResourceInfo.GroupResource().Group
	require.Equal(t, []schema.GroupVersionKind{
		{Group: group, Version: "v0alpha1", Kind: "Dashboard"},
		{Group: group, Version: "v1beta1", Kind: "Dashboard"},
		{Group: group, Version: "v1", Kind: "Dashboard"},
		{Group: group, Version: "v2alpha1", Kind: "Dashboard"},
		{Group: group, Version: "v2beta1", Kind: "Dashboard"},
		{Group: group, Version: "v2", Kind: "Dashboard"},
	}, got, "each version declares itself, and v1 is not conflated with v1beta1")
}

func TestLegacyOnlySnapshotCreateAfterModeChanges(t *testing.T) {
	require.NoError(t, openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagSnapshotsKubernetesSnapshots: {
			Key: featuremgmt.FlagSnapshotsKubernetesSnapshots, DefaultVariant: "enabled",
			Variants: map[string]any{"enabled": true},
		},
	})))
	t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })

	service := dashboardsnapshots.NewMockService(t)
	service.On("CreateDashboardSnapshot", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			cmd := args.Get(1).(*dashboardsnapshots.CreateDashboardSnapshotCommand)
			require.Equal(t, "CPU", cmd.Dashboard.Object["title"])
		}).Return(&dashboardsnapshots.DashboardSnapshot{
		Key: "snap-1", OrgID: 1, Dashboard: simplejson.New(),
		Created: time.Now(), Updated: time.Now(), Expires: time.Now().Add(time.Hour),
	}, nil)
	legacy := &snapshot.SnapshotLegacyStore{
		ResourceInfo: dashv0.SnapshotResourceInfo, Service: service,
		Namespacer: authlib.OrgNamespaceFormatter,
	}
	mode := dualwrite.NewMockService(t)
	mode.On("ReadFromUnified", mock.Anything, dashv0.SnapshotResourceInfo.GroupResource()).Return(true, nil).Maybe()
	b := &DashboardsAPIBuilder{snapshotStorage: legacy, dualWriter: mode}
	blobs := resource.NewMockResourceClient(t)
	dashboardService := dashboards.NewFakeDashboardService(t)
	dashboardService.On("GetDashboard", mock.Anything, &dashboards.GetDashboardQuery{
		UID: "dash-1", OrgID: 1,
	}).Return(&dashboards.Dashboard{UID: "dash-1", OrgID: 1}, nil)
	routes := snapshot.GetRoutes(
		dashv0.SnapshotSharingOptions{SnapshotsEnabled: true},
		acmock.New().WithPermissions([]accesscontrol.Permission{
			{Action: dashboards.ActionSnapshotsCreate},
			{Action: dashboards.ActionDashboardsRead, Scope: "dashboards:uid:dash-1"},
		}),
		map[string]kubecommon.OpenAPIDefinition{},
		func() rest.Storage { return b.snapshotStorage }, dashboardService, blobs, b.snapshotReadFromUnified,
	)
	body := []byte(`{"dashboard":{"uid":"dash-1","title":"CPU"},"name":"legacy snapshot"}`)
	req := httptest.NewRequest(http.MethodPost, "/snapshots/create", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(identity.WithRequester(req.Context(), &user.SignedInUser{UserID: 1, OrgID: 1}))
	req = mux.SetURLVars(req, map[string]string{"namespace": "default"})
	response := httptest.NewRecorder()
	routes.Namespace[0].Handler(response, req)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	blobs.AssertNotCalled(t, "PutBlob", mock.Anything, mock.Anything)
}

func TestSnapshotBlobEligibilityWithLegacyOnlyStore(t *testing.T) {
	mode := dualwrite.NewMockService(t)
	b := &DashboardsAPIBuilder{
		snapshotStorage: &snapshot.SnapshotLegacyStore{},
		dualWriter:      mode,
	}

	// Even if another instance finishes migration, this instance retains its legacy-only store.
	enabled, err := b.snapshotReadFromUnified(t.Context())
	require.NoError(t, err)
	require.False(t, enabled)

	b.snapshotStorage = grafanarest.NewMockStorage(t)
	mode.On("ReadFromUnified", t.Context(), dashv0.SnapshotResourceInfo.GroupResource()).Return(true, nil)
	enabled, err = b.snapshotReadFromUnified(t.Context())
	require.NoError(t, err)
	require.True(t, enabled)
}

// Library panels are keyed by their own GroupResource and served only in
// v0alpha1, so their store declares that kind rather than a dashboard one.
func TestLibraryPanelStorageDeclaresGVK(t *testing.T) {
	recorder := &gvkRecorder{}
	opts := apiserverbuilder.APIGroupOptions{
		Scheme:     runtime.NewScheme(),
		OptsGetter: recorder,
	}
	b := &DashboardsAPIBuilder{}

	info := dashv0.LibraryPanelResourceInfo
	opts.StorageOptsGetterFor(info, b.libraryPanelStorageOpts())

	require.Len(t, recorder.recorded, 1)
	so := recorder.recorded[0]
	require.Equal(t, info.GroupVersionKind(), so.GVK)
	require.Equal(t, "LibraryPanel", so.GVK.Kind)
	require.True(t, so.EnableFolderSupport, "panels are synced into managed folders")
	require.False(t, so.RequireFolder, "panels may live at the root")
	require.Equal(t, apistore.DeprecatedID_Optional, so.DeprecatedInternalID,
		"Mode 1 must preserve the SQL ID when copying a panel to unified storage")

	standalone := (&DashboardsAPIBuilder{isStandalone: true}).libraryPanelStorageOpts()
	require.Equal(t, apistore.DeprecatedID_None, standalone.DeprecatedInternalID,
		"standalone writes must not accept client-supplied SQL IDs")
}

// TestSnapshotRegistrationFiltersEveryServedVersion is a registration-level guard:
// it discovers every served Snapshot version from the manifest, exercises the GET
// and LIST endpoints actually registered for that version, and verifies the
// ownership filtering and sensitive-field stripping are applied. A newly served
// Snapshot version is picked up automatically and fails here if its registration
// or access wrapper is missing.
func TestSnapshotRegistrationFiltersEveryServedVersion(t *testing.T) {
	snapshotKind := dashv0.SnapshotResourceInfo.GroupVersionKind().Kind

	servedSnapshotVersions := map[string]bool{}
	for _, v := range apis.LocalManifest().ManifestData.Versions {
		if !v.Served {
			continue
		}
		for _, k := range v.Kinds {
			if k.Kind == snapshotKind {
				servedSnapshotVersions[v.Name] = true
			}
		}
	}
	require.NotEmpty(t, servedSnapshotVersions, "expected at least one served Snapshot version in the manifest")

	// Each served Snapshot version must be wired here. A new served version with no
	// entry fails this guard, forcing its registration and access wrapper to be added.
	type versionWiring struct {
		dashboards utils.ResourceInfo
		snapshots  *utils.ResourceInfo
	}
	wiring := map[string]versionWiring{
		dashv0.VERSION: {dashv0.DashboardResourceInfo, &dashv0.SnapshotResourceInfo},
	}

	names := func(list *dashv0.SnapshotList) []string {
		out := make([]string, 0, len(list.Items))
		for i := range list.Items {
			out = append(out, list.Items[i].Name)
		}
		return out
	}

	for version := range servedSnapshotVersions {
		wire, ok := wiring[version]
		require.Truef(t, ok, "served Snapshot version %q is not wired into the registration guard; add its registration and access wrapper", version)

		t.Run(version, func(t *testing.T) {
			deleteKey := "secret"
			blobs := dashv0.SnapshotBlobs{Dashboard: &dashv0.SnapshotBlobReference{Data: new("e30="), ContentType: new("application/json")}}
			mine := dashv0.Snapshot{ObjectMeta: metav1.ObjectMeta{Name: "mine"}, Spec: dashv0.SnapshotSpec{DeleteKey: &deleteKey}, Blobs: blobs}
			mine.SetCreatedBy("user:alice")
			theirs := dashv0.Snapshot{ObjectMeta: metav1.ObjectMeta{Name: "theirs"}, Spec: dashv0.SnapshotSpec{DeleteKey: &deleteKey}, Blobs: blobs}
			theirs.SetCreatedBy("user:bob")

			mockStore := grafanarest.NewMockStorage(t)
			mockStore.On("List", mock.Anything, mock.Anything).Return(&dashv0.SnapshotList{Items: []dashv0.Snapshot{*mine.DeepCopy(), *theirs.DeepCopy()}}, nil)

			scheme := runtime.NewScheme()
			require.NoError(t, dashv0.AddToScheme(scheme))
			codecs := serializer.NewCodecFactory(scheme)
			optsGetter, err := restoptions.NewRESTOptionsGetterMemory(storagebackend.Config{
				Codec: codecs.LegacyCodec(wire.snapshots.GroupVersion()),
			}, nil)
			require.NoError(t, err)

			builder := &DashboardsAPIBuilder{
				iamFeatures:     iamapi.Features{ResourcePermissionsAPI: true},
				accessControl:   acmock.New(),
				namespacer:      apiserverrequest.GetNamespaceMapper(nil),
				snapshotService: dashboardsnapshots.NewMockService(t),
			}
			groupInfo := &genericapiserver.APIGroupInfo{VersionedResourcesStorageMap: map[string]map[string]rest.Storage{}}
			err = builder.storageForVersion(groupInfo, apiserverbuilder.APIGroupOptions{
				Scheme:     scheme,
				OptsGetter: optsGetter,
				DualWriteBuilder: func(_ schema.GroupResource, _, _ grafanarest.Storage) (grafanarest.Storage, error) {
					return mockStore, nil
				},
			}, wire.dashboards, nil, wire.snapshots, func(runtime.Object, *dashinternal.DashboardAccess) (runtime.Object, error) {
				return &dashv0.DashboardWithAccessInfo{}, nil
			})
			require.NoError(t, err)

			versionStorage := groupInfo.VersionedResourcesStorageMap[version]
			snapStorage, ok := versionStorage[wire.snapshots.StoragePath()]
			require.Truef(t, ok, "version %q did not register snapshot storage", version)

			getter, ok := snapStorage.(rest.Getter)
			require.True(t, ok, "registered snapshot storage must support Get")
			_, canCreate := snapStorage.(rest.Creater)
			require.False(t, canCreate)
			_, canUpdate := snapStorage.(rest.Updater)
			require.False(t, canUpdate)
			lister, ok := snapStorage.(rest.Lister)
			require.True(t, ok, "registered snapshot storage must support List")

			ctx := k8srequest.WithNamespace(t.Context(), authlib.OrgNamespaceFormatter(1))

			// GET omits deleteKey and dashboard payload.
			getObj, err := getter.Get(identity.WithRequester(ctx, &user.SignedInUser{OrgID: 1, UserID: 1, UserUID: "alice"}), "mine", &metav1.GetOptions{})
			require.NoError(t, err)
			gotSnap, ok := getObj.(*dashv0.Snapshot)
			require.True(t, ok)
			require.Nil(t, gotSnap.Spec.DeleteKey)
			require.Nil(t, gotSnap.Blobs.Dashboard)

			// Non-admin LIST excludes other creators' snapshots and omits sensitive fields.
			nonAdminObj, err := lister.List(identity.WithRequester(ctx, &user.SignedInUser{OrgID: 1, UserID: 1, UserUID: "alice", OrgRole: org.RoleEditor}), &internalversion.ListOptions{})
			require.NoError(t, err)
			nonAdminList, ok := nonAdminObj.(*dashv0.SnapshotList)
			require.True(t, ok)
			require.Equal(t, []string{"mine"}, names(nonAdminList))
			for i := range nonAdminList.Items {
				require.Nil(t, nonAdminList.Items[i].Spec.DeleteKey)
				require.Nil(t, nonAdminList.Items[i].Blobs.Dashboard)
			}

			// Admin LIST includes other creators' snapshots (still stripped).
			adminObj, err := lister.List(identity.WithRequester(ctx, &user.SignedInUser{OrgID: 1, UserID: 2, OrgRole: org.RoleAdmin}), &internalversion.ListOptions{})
			require.NoError(t, err)
			adminList, ok := adminObj.(*dashv0.SnapshotList)
			require.True(t, ok)
			require.ElementsMatch(t, []string{"mine", "theirs"}, names(adminList))
			for i := range adminList.Items {
				require.Nil(t, adminList.Items[i].Spec.DeleteKey)
				require.Nil(t, adminList.Items[i].Blobs.Dashboard)
			}
		})
	}
}

// The remaining resources in the group -- variables, notebooks, snapshots and
// dashboard preferences -- are each served by a single version, but they share
// the dashboard group with six dashboard versions. Nothing about a stored
// object's group says which kind it is, so each of these has to declare its own
// GVK or the codec would be free to persist it under some other kind in the group.
func TestOtherDashboardGroupResourcesDeclareGVK(t *testing.T) {
	group := dashv0.DashboardResourceInfo.GroupResource().Group

	for _, tc := range []struct {
		name   string
		info   utils.ResourceInfo
		opts   apistore.StorageOptions
		folder bool
	}{
		{"variables", dashv2beta1.VariableResourceInfo, variableStorageOpts(), true},
		{"variables v2", dashv2.VariableResourceInfo, variableStorageOpts(), true},
		{"notebooks", dashv2beta1.NotebookResourceInfo, notebookStorageOpts(), false},
		{"snapshots", dashv0.SnapshotResourceInfo, snapshotStorageOpts(), false},
		{"dashboardpreferences", dashv2beta1.DashboardPreferencesResourceInfo, dashboardPreferencesStorageOpts(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &gvkRecorder{}
			opts := apiserverbuilder.APIGroupOptions{
				Scheme:     runtime.NewScheme(),
				OptsGetter: recorder,
			}

			opts.StorageOptsGetterFor(tc.info, tc.opts)

			require.Len(t, recorder.recorded, 1)
			so := recorder.recorded[0]
			require.Equal(t, tc.info.GroupVersionKind(), so.GVK)
			require.Equal(t, group, so.GVK.Group)
			require.NotEmpty(t, so.GVK.Version, "an empty version persists without an apiVersion")
			require.NotEmpty(t, so.GVK.Kind)
			require.Equal(t, tc.name == "snapshots", so.EnableInlineBlobs)
			// For notebooks folder support is load-bearing: their RBAC grant is a flat notebooks:*
			// wildcard, so a folder-scoped notebook would bypass the folder's ACL.
			require.Equal(t, tc.folder, so.EnableFolderSupport)
			require.False(t, so.RequireFolder)
		})
	}
}

// storageOptionsRecorder captures the storage options each store is built with. Unlike gvkRecorder, it
// builds a real store, from the getter it wraps.
type storageOptionsRecorder struct {
	apistore.StorageOptionsGetter
	recorded []apistore.StorageOptions
}

func (r *storageOptionsRecorder) WithStorageOptions(opts apistore.StorageOptions) generic.RESTOptionsGetter {
	r.recorded = append(r.recorded, opts)
	return r.StorageOptionsGetter.WithStorageOptions(opts)
}

// Unified storage does no per-user filtering for dashboard preferences, so what is served has to be the
// wrapper that keeps a list to the caller's tiers, and it must serve neither watch nor deletecollection,
// which span every tier.
func TestDashboardPreferencesRegisteredAsWrapper(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, dashv2beta1.AddToScheme(scheme))
	codecs := serializer.NewCodecFactory(scheme)
	optsGetter, err := restoptions.NewRESTOptionsGetterMemory(storagebackend.Config{
		Codec: codecs.LegacyCodec(dashv2beta1.DashboardPreferencesResourceInfo.GroupVersion()),
	}, nil)
	require.NoError(t, err)
	recorder := &storageOptionsRecorder{StorageOptionsGetter: optsGetter}
	opts := apiserverbuilder.APIGroupOptions{Scheme: scheme, OptsGetter: recorder}

	b := &DashboardsAPIBuilder{
		accessClient:         &dashboardPreferencesAccessClient{},
		accessControl:        acimpl.ProvideAccessControl(featuremgmt.WithFeatures()),
		folderClientProvider: &staticHandlerProvider{},
	}
	groupInfo := &genericapiserver.APIGroupInfo{VersionedResourcesStorageMap: map[string]map[string]rest.Storage{dashv2beta1.VERSION: {}}}
	require.NoError(t, b.registerDashboardPreferencesStorage(groupInfo, opts))
	s := groupInfo.VersionedResourcesStorageMap[dashv2beta1.VERSION]["dashboardpreferences"]
	storage, isWrapper := s.(*dashboardPreferencesStorage)
	_, isWatcher := s.(rest.Watcher)
	_, isCollectionDeleter := s.(rest.CollectionDeleter)
	require.True(t, isWrapper)
	require.False(t, isWatcher)
	require.False(t, isCollectionDeleter)
	// The merged route reads the tiers through it.
	require.Same(t, storage, b.dashboardPreferencesStorage)

	// Without an access client every list silently leaves out the folder tier.
	require.Same(t, b.accessClient, storage.accessClient)
	// Without it, a list would judge the org tier by the org role instead of the org preferences permission.
	require.Same(t, b.accessControl, storage.accessControl)
	// Without it, every list fails: the folder tier is read by paging through the caller's folders.
	require.Same(t, b.folderClientProvider, storage.folders)

	// With folder support, storage would hold the folder tier to its folder's rules for content, and a
	// folder synced from a repository takes only that repository's objects.
	require.Len(t, recorder.recorded, 1)
	so := recorder.recorded[0]
	require.Equal(t, dashv2beta1.DashboardPreferencesResourceInfo.GroupVersionKind(), so.GVK)
	require.False(t, so.EnableFolderSupport)
	require.False(t, so.RequireFolder)
}

func TestAfterDeleteStopsWaitingForAStalledPermissionDelete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var client dynamic.NamespaceableResourceInterface = &stalledPermissionClient{}
		b := &DashboardsAPIBuilder{resourcePermissions: rpclient.New(rpclient.Static(client), dashv1.DashboardResourceInfo.GroupVersionResource().GroupResource())}

		start := time.Now()
		b.afterDelete(&dashv1.Dashboard{ObjectMeta: metav1.ObjectMeta{Name: "dash-uid", Namespace: "stacks-1"}}, &metav1.DeleteOptions{})

		require.Equal(t, afterDeleteTimeout, time.Since(start))
	})
}

type stalledPermissionClient struct {
	dynamic.NamespaceableResourceInterface
}

func (c *stalledPermissionClient) Namespace(string) dynamic.ResourceInterface {
	return c
}

func (c *stalledPermissionClient) Delete(ctx context.Context, _ string, _ metav1.DeleteOptions, _ ...string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Hour):
		return nil
	}
}

// The apiserver builds its managedFields type converter from these definitions. When a v2 schema stops
// matching the JSON on the wire (the {kind, spec} unions), every write logs "failed to update
// managedFields" and the object is stored without them.
func TestOpenAPIDefinitionsMatchV2DashboardJSON(t *testing.T) {
	migration.ResetForTesting()
	migration.Initialize(testutil.NewDataSourceProvider(testutil.StandardTestConfig), testutil.NewLibraryElementProvider(), migration.DefaultCacheTTL)

	scheme := runtime.NewScheme()
	b := &DashboardsAPIBuilder{}
	require.NoError(t, b.InstallSchema(scheme))

	oas, err := openapibuilder3.BuildOpenAPIDefinitionsForResources(&kubecommon.OpenAPIV3Config{
		Info:              &spec.Info{InfoProps: spec.InfoProps{Title: "dashboard", Version: "test"}},
		GetDefinitions:    apiserverbuilder.GetOpenAPIDefinitions([]apiserverbuilder.APIGroupBuilder{b}),
		GetDefinitionName: openapinamer.NewDefinitionNamer(scheme).GetDefinitionName,
	}, dashv2alpha1.Dashboard{}.OpenAPIModelName(), dashv2beta1.Dashboard{}.OpenAPIModelName(), dashv2.Dashboard{}.OpenAPIModelName(), dashv2beta1.Notebook{}.OpenAPIModelName(),
		dashv2beta1.Variable{}.OpenAPIModelName(), dashv2.Variable{}.OpenAPIModelName())
	require.NoError(t, err)
	converter, err := managedfields.NewTypeConverter(oas, false)
	require.NoError(t, err)

	checked := map[string]int{}
	fixtures := os.DirFS("../../../../apps/dashboard/pkg/migration/conversion/testdata/input")
	err = fs.WalkDir(fixtures, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".json" {
			return err
		}
		raw, err := fs.ReadFile(fixtures, path)
		require.NoError(t, err)
		var typeMeta metav1.TypeMeta
		require.NoError(t, json.Unmarshal(raw, &typeMeta))

		var obj runtime.Object
		switch typeMeta.APIVersion {
		case dashv2alpha1.APIVERSION:
			obj = &dashv2alpha1.Dashboard{}
		case dashv2beta1.APIVERSION:
			obj = &dashv2beta1.Dashboard{}
		default:
			return nil
		}
		if typeMeta.Kind != "Dashboard" {
			return nil
		}
		require.NoError(t, json.Unmarshal(raw, obj))

		converted := &dashv2.Dashboard{}
		require.NoError(t, scheme.Convert(obj, converted, nil))
		converted.APIVersion = dashv2.APIVERSION

		for _, o := range []runtime.Object{obj, converted} {
			_, err := converter.ObjectToTyped(o)
			require.NoError(t, err, "%s as %s", filepath.Base(path), o.GetObjectKind().GroupVersionKind().Version)
			checked[o.GetObjectKind().GroupVersionKind().Version]++
		}
		return nil
	})
	require.NoError(t, err)
	require.NotZero(t, checked[dashv2alpha1.VERSION])
	require.NotZero(t, checked[dashv2beta1.VERSION])
	require.NotZero(t, checked[dashv2.VERSION])

	notebook := &dashv2beta1.Notebook{}
	require.NoError(t, json.Unmarshal([]byte(`{"apiVersion":"dashboard.grafana.app/v2beta1","kind":"Notebook","metadata":{"name":"n"},"spec":{"title":"t","tags":[],"timeSettings":{"from":"now-1h","to":"now"},"elements":{"a":{"kind":"Cell","spec":{"content":{"kind":"Markdown","spec":{"text":"x"}}}}},"layout":{"kind":"NotebookLayout","spec":{"cells":[{"kind":"NotebookLayoutItem","spec":{"element":{"kind":"ElementReference","name":"a"},"source":"user"}}]}}}}`), notebook))
	_, err = converter.ObjectToTyped(notebook)
	require.NoError(t, err, "notebook")

	// The origin of links and variables has a definition that is only a $ref, which the converter cannot resolve.
	origin := `"origin":{"type":"datasource","group":"prometheus"}`
	for apiVersion, dashboard := range map[string]runtime.Object{dashv2beta1.APIVERSION: &dashv2beta1.Dashboard{}, dashv2.APIVERSION: &dashv2.Dashboard{}} {
		body := fmt.Sprintf(`{"apiVersion":%q,"kind":"Dashboard","metadata":{"name":"d"},"spec":{"title":"t","elements":{},"layout":{"kind":"GridLayout","spec":{"items":[]}},"links":[{"title":"l","type":"link","icon":"external link","tooltip":"","tags":[],"asDropdown":false,"targetBlank":false,"includeVars":false,"keepTime":false,%s}]}}`, apiVersion, origin)
		require.NoError(t, json.Unmarshal([]byte(body), dashboard))
		_, err = converter.ObjectToTyped(dashboard)
		require.NoError(t, err, "dashboard link origin in %s", apiVersion)
	}

	for apiVersion, variable := range map[string]runtime.Object{dashv2beta1.APIVERSION: &dashv2beta1.Variable{}, dashv2.APIVERSION: &dashv2.Variable{}} {
		body := fmt.Sprintf(`{"apiVersion":%q,"kind":"Variable","metadata":{"name":"v"},"spec":{"kind":"TextVariable","spec":{"name":"v","current":{"text":"x","value":"x"},"query":"x","hide":"dontHide","skipUrlSync":false,%s}}}`, apiVersion, origin)
		require.NoError(t, json.Unmarshal([]byte(body), variable))
		_, err = converter.ObjectToTyped(variable)
		require.NoError(t, err, apiVersion)
	}
	for _, specKey := range []string{dashv2beta1.VariableSpec{}.OpenAPIModelName(), dashv2.VariableSpec{}.OpenAPIModelName()} {
		require.NotEmpty(t, oas[specKey].OneOf, specKey)
	}
}

func TestDashboardsAPIBuilderCollectsConversionMetrics(t *testing.T) {
	migration.ResetForTesting()
	b := NewAPIService(authlib.FixedAccessClient(true), nil, testutil.NewDataSourceProvider(testutil.StandardTestConfig), testutil.NewLibraryElementProvider(), nil, nil, nil, nil, NoopDashboardLifecycleExtras{}, NoopNotebookDeleteExtras{})

	reg := prometheus.NewPedanticRegistry()
	require.NoError(t, reg.Register(b))

	scheme := runtime.NewScheme()
	require.NoError(t, b.InstallSchema(scheme))

	src := &dashv0.Dashboard{
		ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: "default"},
		Spec:       common.Unstructured{Object: map[string]any{"title": "test", "schemaVersion": 41}},
	}
	require.NoError(t, scheme.Convert(src, &dashv1.Dashboard{}, nil))

	families, err := reg.Gather()
	require.NoError(t, err)

	names := make([]string, 0, len(families))
	for _, f := range families {
		names = append(names, f.GetName())
	}
	require.Contains(t, names, "grafana_dashboard_migration_conversion_success_total")
}
