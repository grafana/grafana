package apierrors_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/grafana/grafana/pkg/api/apierrors"
	"github.com/grafana/grafana/pkg/api/response"
	"github.com/grafana/grafana/pkg/registry/apis/folders"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardaccess"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/util"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestToFolderErrorResponse(t *testing.T) {
	tests := []struct {
		name  string
		input error
		want  response.Response
	}{
		// --- 400 Bad Request ---
		{
			name:  "dashboard error",
			input: dashboardaccess.DashboardErr{StatusCode: http.StatusBadRequest, Reason: "Dashboard Error", Status: "error"},
			want:  response.Error(http.StatusBadRequest, "Dashboard Error", dashboardaccess.DashboardErr{StatusCode: http.StatusBadRequest, Reason: "Dashboard Error", Status: "error"}),
		},
		{
			name:  "maximum depth reached",
			input: folder.ErrMaximumDepthReached.Errorf("Maximum nested folder depth reached"),
			want:  response.Error(http.StatusBadRequest, "[folder.maximum-depth-reached] Maximum nested folder depth reached", nil),
		},
		{
			name:  "maximum depth reached (validate.go call site)",
			input: folder.ErrMaximumDepthReached.Errorf("folder max depth exceeded, max depth is %d", 4),
			want:  response.Error(http.StatusBadRequest, "[folder.maximum-depth-reached] folder max depth exceeded, max depth is 4", nil),
		},
		{
			name:  "bad request errors",
			input: folder.ErrBadRequest.Errorf("Bad request error"),
			want:  response.Err(folder.ErrBadRequest.Errorf("Bad request error")),
		},
		{
			name:  "conflict error",
			input: folder.ErrConflict.Errorf("Conflict error"),
			want:  response.Err(folder.ErrConflict.Errorf("Conflict error")),
		},
		{
			name:  "circular reference error",
			input: folder.ErrCircularReference.Errorf("Circular reference detected"),
			want:  response.Err(folder.ErrCircularReference.Errorf("Circular reference detected")),
		},

		{
			name:  "folder not empty error",
			input: folder.ErrFolderNotEmpty.Errorf("Folder cannot be deleted: folder is not empty"),
			want:  response.Err(folder.ErrFolderNotEmpty.Errorf("Folder cannot be deleted: folder is not empty")),
		},
		{
			name:  "folder title empty",
			input: folder.ErrTitleEmpty,
			want:  response.Error(http.StatusBadRequest, "folder title cannot be empty", nil),
		},
		{
			name:  "folder title empty (apiserver wrapped)",
			input: folder.ErrAPITitleEmpty,
			want:  response.Error(http.StatusBadRequest, "folder title cannot be empty", nil),
		},
		{
			name:  "dashboard type mismatch",
			input: dashboards.ErrDashboardTypeMismatch,
			want:  response.Error(http.StatusBadRequest, "Dashboard cannot be changed to a folder", dashboards.ErrDashboardTypeMismatch),
		},
		{
			name:  "dashboard invalid uid",
			input: dashboards.ErrDashboardInvalidUid,
			want:  response.Error(http.StatusBadRequest, "uid contains illegal characters", dashboards.ErrDashboardInvalidUid),
		},
		{
			name:  "dashboard invalid uid (apiserver wrapped)",
			input: folders.ErrAPIInvalidUID,
			want:  response.Error(http.StatusBadRequest, "uid contains illegal characters", folders.ErrAPIInvalidUID),
		},
		{
			name:  "dashboard uid too long",
			input: dashboards.ErrDashboardUidTooLong,
			want:  response.Error(http.StatusBadRequest, "uid too long, max 40 characters", dashboards.ErrDashboardUidTooLong),
		},
		{
			name:  "dashboard uid too long (apiserver wrapped)",
			input: folders.ErrAPIUIDTooLong,
			want:  response.Error(http.StatusBadRequest, "uid too long, max 40 characters", folders.ErrAPIUIDTooLong),
		},
		{
			name:  "folder cannot be parent of itself",
			input: folder.ErrFolderCannotBeParentOfItself,
			want:  response.Error(http.StatusBadRequest, "folder cannot be parent of itself", nil),
		},
		{
			name:  "folder cannot be parent of itself (apiserver wrapped)",
			input: folder.ErrAPIFolderCannotBeParentOfItself,
			want:  response.Error(http.StatusBadRequest, "folder cannot be parent of itself", nil),
		},
		{
			name:  "invalid uid",
			input: folder.ErrInvalidUID,
			want:  response.Error(http.StatusBadRequest, "invalid uid for folder provided", nil),
		},
		{
			name:  "invalid uid (apiserver wrapped)",
			input: folder.ErrAPIInvalidUID,
			want:  response.Error(http.StatusBadRequest, "invalid uid for folder provided", nil),
		},
		{
			// Custom-context wrappers (non-errutil) keep their added context.
			name:  "folder title empty wrapped with custom context",
			input: fmt.Errorf("save folder: %w", folder.ErrTitleEmpty),
			want:  response.Error(http.StatusBadRequest, "save folder: folder title cannot be empty", nil),
		},
		// --- 403 Forbidden ---
		{
			name:  "folder access denied",
			input: folder.ErrAccessDenied,
			want:  response.Error(http.StatusForbidden, "Access denied", folder.ErrAccessDenied),
		},
		// --- 404 Not Found ---
		{
			name:  "folder not found",
			input: dashboards.ErrFolderNotFound,
			want:  response.JSON(http.StatusNotFound, util.DynMap{"status": "not-found", "message": dashboards.ErrFolderNotFound.Error()}),
		},
		// --- 409 Conflict ---
		{
			name:  "folder with same uid exists",
			input: folder.ErrSameUIDExists,
			want:  response.Error(http.StatusConflict, "a folder with the same UID already exists", folder.ErrSameUIDExists),
		},
		// --- 412 Precondition Failed ---
		{
			name:  "folder version mismatch",
			input: folder.ErrVersionMismatch,
			want:  response.JSON(http.StatusPreconditionFailed, util.DynMap{"status": "version-mismatch", "message": folder.ErrVersionMismatch.Error()}),
		},
		// --- 500 Internal Server Error ---
		{
			name:  "target registry srv conflict error",
			input: folder.ErrTargetRegistrySrvConflict.Errorf("Target registry service conflict"),
			want:  response.Err(folder.ErrTargetRegistrySrvConflict.Errorf("Target registry service conflict")),
		},
		{
			name:  "internal error",
			input: folder.ErrInternal.Errorf("Internal error"),
			want:  response.Err(folder.ErrInternal.Errorf("Internal error")),
		},
		{
			name:  "database error",
			input: folder.ErrDatabaseError.Errorf("Database error"),
			want:  response.Err(folder.ErrDatabaseError.Errorf("Database error")),
		},
		{
			name:  "fallback error for an unknown error",
			input: errors.New("an unexpected error"),
			want:  response.Error(http.StatusInternalServerError, "Folder API error: an unexpected error", errors.New("an unexpected error")),
		},
		// --- Kubernetes status errors ---
		{
			name: "kubernetes status error with message",
			input: &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    412,
					Message: "the folder has been changed by someone else",
				},
			},
			want: response.Error(412, "the folder has been changed by someone else", &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    412,
					Message: "the folder has been changed by someone else",
				},
			}),
		},
		{
			name: "pending external resources keep their message across the folder API",
			input: &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusConflict,
					Reason:  metav1.StatusReasonConflict,
					Message: "folder has pending external resources",
					Details: &metav1.StatusDetails{UID: folder.PendingExternalResourcesMessageID},
				},
			},
			want: response.Error(http.StatusConflict, "folder has pending external resources", &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusConflict,
					Reason:  metav1.StatusReasonConflict,
					Message: "folder has pending external resources",
					Details: &metav1.StatusDetails{UID: folder.PendingExternalResourcesMessageID},
				},
			}),
		},
		{
			name: "kubernetes status error with empty message - 403 forbidden",
			input: &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusForbidden,
					Message: "",
				},
			},
			want: response.Error(http.StatusForbidden, "Access denied", &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusForbidden,
					Message: "",
				},
			}),
		},
		{
			name: "kubernetes status error with empty message - 404 not found",
			input: &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusNotFound,
					Message: "",
				},
			},
			want: response.Error(http.StatusNotFound, "Folder not found", &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusNotFound,
					Message: "",
				},
			}),
		},
		{
			name: "kubernetes status error with empty message - 400 bad request",
			input: &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusBadRequest,
					Message: "",
				},
			},
			want: response.Error(http.StatusBadRequest, "Invalid request", &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusBadRequest,
					Message: "",
				},
			}),
		},
		{
			name: "kubernetes status error with empty message - default fallback",
			input: &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusInternalServerError,
					Message: "",
				},
			},
			want: response.Error(http.StatusInternalServerError, "Folder API error", &k8sErrors.StatusError{
				ErrStatus: metav1.Status{
					Code:    http.StatusInternalServerError,
					Message: "",
				},
			}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := apierrors.ToFolderErrorResponse(tt.input)
			require.Equal(t, tt.want, resp)
		})
	}
}

// TestErrorsIs_UnwrapsAPIWrappers tests that errors.Is matches the legacy sentinel via
// the Unwrap chain.
func TestToFolderStatusErrorPreservesValidationMessages(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		message string
	}{
		{"empty title", folder.ErrAPITitleEmpty, "folder title cannot be empty"},
		{"invalid uid", folder.ErrAPIInvalidUID, "invalid uid for folder provided"},
		{"self parent", folder.ErrAPIFolderCannotBeParentOfItself, "folder cannot be parent of itself"},
		{"maximum depth", folder.ErrMaximumDepthReached.Errorf("folder max depth exceeded, max depth is %d", 4), "[folder.maximum-depth-reached] folder max depth exceeded, max depth is 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapped := apierrors.ToFolderStatusError(tc.err)
			require.Equal(t, int32(http.StatusBadRequest), mapped.ErrStatus.Code)
			require.Equal(t, tc.message, mapped.ErrStatus.Message)
		})
	}
}

func TestToFolderStatusErrorPreservesKubernetesStatus(t *testing.T) {
	original := &k8sErrors.StatusError{ErrStatus: metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure,
		Code:     http.StatusTooManyRequests,
		Reason:   metav1.StatusReasonTooManyRequests,
		Message:  "storage is throttling requests",
		Details: &metav1.StatusDetails{
			Group: "folder.grafana.app", Kind: "Folder", Name: "parent",
			RetryAfterSeconds: 11,
			Causes:            []metav1.StatusCause{{Type: metav1.CauseTypeFieldValueInvalid, Field: "metadata.name", Message: "invalid"}},
		},
	}}
	before := *original.ErrStatus.DeepCopy()
	for name, input := range map[string]error{
		"direct":  original,
		"wrapped": fmt.Errorf("create failed: %w", original),
	} {
		t.Run(name, func(t *testing.T) {
			mapped := apierrors.ToFolderStatusError(input)
			require.Equal(t, before, mapped.ErrStatus)
		})
	}
	require.Equal(t, before, original.ErrStatus)
}

func TestToFolderStatusErrorNormalizesReasonOnlyConflicts(t *testing.T) {
	original := &k8sErrors.StatusError{ErrStatus: metav1.Status{
		Status:  metav1.StatusFailure,
		Code:    http.StatusInternalServerError,
		Reason:  metav1.StatusReasonConflict,
		Message: "private storage details",
		Details: &metav1.StatusDetails{RetryAfterSeconds: 6, Name: "folder"},
	}}
	mapped := apierrors.ToFolderStatusError(original)
	require.Equal(t, int32(http.StatusConflict), mapped.ErrStatus.Code)
	require.Equal(t, metav1.StatusReasonConflict, mapped.ErrStatus.Reason)
	require.Equal(t, "the folder operation conflicted with another request; please retry", mapped.ErrStatus.Message)
	require.Equal(t, int32(6), mapped.ErrStatus.Details.RetryAfterSeconds)
	require.Equal(t, "folder", mapped.ErrStatus.Details.Name)
	require.Equal(t, "private storage details", original.ErrStatus.Message)
}

func TestToFolderStatusErrorDefaultsIncompleteStatuses(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     metav1.Status
		code       int32
		reason     metav1.StatusReason
		message    string
		retryAfter int32
	}{
		{
			name:   "reason-only conflict",
			status: metav1.Status{Reason: metav1.StatusReasonConflict, Details: &metav1.StatusDetails{RetryAfterSeconds: 4}},
			code:   http.StatusConflict, reason: metav1.StatusReasonConflict,
			message: "the folder operation conflicted with another request; please retry", retryAfter: 4,
		},
		{
			name:   "missing message",
			status: metav1.Status{Code: http.StatusForbidden, Reason: metav1.StatusReasonForbidden},
			code:   http.StatusForbidden, reason: metav1.StatusReasonForbidden, message: "Access denied",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapped := apierrors.ToFolderStatusError(&k8sErrors.StatusError{ErrStatus: tc.status})
			require.Equal(t, tc.code, mapped.ErrStatus.Code)
			require.Equal(t, tc.reason, mapped.ErrStatus.Reason)
			require.Equal(t, tc.message, mapped.ErrStatus.Message)
			if tc.retryAfter != 0 {
				require.Equal(t, tc.retryAfter, mapped.ErrStatus.Details.RetryAfterSeconds)
			}
		})
	}
}

func TestToFolderStatusErrorSanitizesUnexpectedErrors(t *testing.T) {
	for name, input := range map[string]error{
		"plain":   errors.New("private database details"),
		"wrapped": fmt.Errorf("create failed: %w", errors.New("private database details")),
	} {
		t.Run(name, func(t *testing.T) {
			mapped := apierrors.ToFolderStatusError(input)
			require.Equal(t, int32(http.StatusInternalServerError), mapped.ErrStatus.Code)
			require.Equal(t, metav1.StatusReasonInternalError, mapped.ErrStatus.Reason)
			require.Equal(t, metav1.StatusFailure, mapped.ErrStatus.Status)
			require.Equal(t, "Folder API error", mapped.ErrStatus.Message)
			require.Nil(t, mapped.ErrStatus.Details)
		})
	}
}

func TestToFolderStatusErrorMapsContextErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		code    int32
		reason  metav1.StatusReason
		message string
	}{
		{name: "canceled", err: context.Canceled, code: 499, reason: "ClientClosedRequest", message: "Request canceled"},
		{name: "grpc canceled", err: status.Error(codes.Canceled, "private transport details"), code: 499, reason: "ClientClosedRequest", message: "Request canceled"},
		{name: "deadline", err: context.DeadlineExceeded, code: http.StatusGatewayTimeout, reason: metav1.StatusReasonTimeout, message: "Gateway Timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapped := apierrors.ToFolderStatusError(tc.err)
			require.Equal(t, tc.code, mapped.ErrStatus.Code)
			require.Equal(t, tc.reason, mapped.ErrStatus.Reason)
			require.Equal(t, tc.message, mapped.ErrStatus.Message)
		})
	}
}

func TestToFolderStatusErrorMergesGrafanaAndStorageDetails(t *testing.T) {
	storageErr := k8sErrors.NewInvalid(schema.GroupKind{Group: "folder.grafana.app", Kind: "Folder"}, "child", nil)
	storageErr.ErrStatus.Details = &metav1.StatusDetails{
		Group: "folder.grafana.app", Kind: "Folder", Name: "child",
		Causes: []metav1.StatusCause{{Type: metav1.CauseTypeFieldValueInvalid, Field: "metadata.name", Message: "invalid"}},
	}
	wrapped := folder.ErrInternal.Errorf("operation failed: %w", storageErr)
	mapped := apierrors.ToFolderStatusError(wrapped)
	require.Equal(t, int32(http.StatusUnprocessableEntity), mapped.ErrStatus.Code)
	require.NotNil(t, mapped.ErrStatus.Details)
	require.Equal(t, "folder.grafana.app", mapped.ErrStatus.Details.Group)
	require.Equal(t, "Folder", mapped.ErrStatus.Details.Kind)
	require.Equal(t, "child", mapped.ErrStatus.Details.Name)
	require.Equal(t, []metav1.StatusCause{{Type: metav1.CauseTypeFieldValueInvalid, Field: "metadata.name", Message: "invalid"}}, mapped.ErrStatus.Details.Causes)
	require.Equal(t, "folder.internal", string(mapped.ErrStatus.Details.UID))
}

func TestErrorsIs_UnwrapsAPIWrappers(t *testing.T) {
	cases := []struct {
		name    string
		wrapped error
		legacy  error
	}{
		{"title empty", folder.ErrAPITitleEmpty, folder.ErrTitleEmpty},
		{"invalid uid", folder.ErrAPIInvalidUID, folder.ErrInvalidUID},
		{"folder cannot be parent of itself", folder.ErrAPIFolderCannotBeParentOfItself, folder.ErrFolderCannotBeParentOfItself},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.True(t, errors.Is(c.wrapped, c.legacy),
				"errors.Is must walk Unwrap to match the legacy sentinel; got %v", c.wrapped)
		})
	}
}
