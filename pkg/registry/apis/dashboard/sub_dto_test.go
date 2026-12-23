package dashboard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8srequest "k8s.io/apiserver/pkg/endpoints/request"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/user"
)

type dtoTestGetter struct{}

func (dtoTestGetter) Get(_ context.Context, name string, _ *metav1.GetOptions) (runtime.Object, error) {
	return &dashv1.Dashboard{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}}, nil
}

type dtoTestAccessClient struct {
	authlib.AccessClient
	batchCheck func(ctx context.Context, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error)
}

func (c dtoTestAccessClient) BatchCheck(ctx context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	return c.batchCheck(ctx, req)
}

type dtoTestResponder struct {
	obj runtime.Object
	err error
}

func (r *dtoTestResponder) Object(_ int, obj runtime.Object) { r.obj = obj }
func (r *dtoTestResponder) Error(err error)                  { r.err = err }

func dtoErrorCode(t *testing.T, batchCheck func(ctx context.Context, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error)) int32 {
	t.Helper()
	connector := &DTOConnector{
		getter:       dtoTestGetter{},
		accessClient: dtoTestAccessClient{AccessClient: authlib.FixedAccessClient(true), batchCheck: batchCheck},
		builder: func(obj runtime.Object, _ *dashboard.DashboardAccess) (runtime.Object, error) {
			return obj, nil
		},
	}
	ctx := identity.WithRequester(k8srequest.WithNamespace(t.Context(), "default"), &user.SignedInUser{UserID: 1, OrgID: 1})
	responder := &dtoTestResponder{}

	handler, err := connector.Connect(ctx, "dash-uid", nil, responder)
	require.NoError(t, err)
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/dto", nil))

	require.Error(t, responder.err)
	var apiStatus apierrors.APIStatus
	if !errors.As(responder.err, &apiStatus) {
		return http.StatusInternalServerError
	}
	return apiStatus.Status().Code
}

func TestDTOConnectorBatchCheckErrors(t *testing.T) {
	t.Run("when BatchCheck returns context.Canceled, the status code is set to 499", func(t *testing.T) {
		code := dtoErrorCode(t, func(context.Context, authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
			return authlib.BatchCheckResponse{}, context.Canceled
		})
		require.EqualValues(t, errutil.HTTPStatusClientClosedRequest, code)
	})

	t.Run("when BatchCheck returns a gRPC Canceled status, the status code is set to 499", func(t *testing.T) {
		code := dtoErrorCode(t, func(context.Context, authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
			return authlib.BatchCheckResponse{}, status.Error(codes.Canceled, "context canceled")
		})
		require.EqualValues(t, errutil.HTTPStatusClientClosedRequest, code)
	})

	t.Run("when BatchCheck returns codes.Unavailable for the dashboard checks and context.Canceled for the annotation checks, the status code is set to 500", func(t *testing.T) {
		code := dtoErrorCode(t, func(ctx context.Context, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
			if req.Checks[0].Subresource == "annotations" {
				<-ctx.Done()
				return authlib.BatchCheckResponse{}, ctx.Err()
			}
			return authlib.BatchCheckResponse{}, status.Error(codes.Unavailable, "authz unavailable")
		})
		require.EqualValues(t, http.StatusInternalServerError, code)
	})
}
