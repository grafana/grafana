package api

import (
	"errors"
	"fmt"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana/pkg/api/response"
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/services/datasources"
	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

var (
	errUnexpectedDatasourceType = errors.New("unexpected datasource type")

	// errRulerNotSupported must contain "ruler not supported": the frontend matches on it
	// to show a rules source as read-only instead of failing feature discovery.
	errRulerNotSupported = errors.New("ruler not supported")

	// errFolderAccess is used as a wrapper to propagate folder related errors and correctly map to the response status
	errFolderAccess = errors.New("cannot get folder")
)

func unexpectedDatasourceTypeError(actual string, expected string) error {
	return fmt.Errorf("%w '%s', expected %s", errUnexpectedDatasourceType, actual, expected)
}

func backendTypeDoesNotMatchPayloadTypeError(backendType apimodels.Backend, payloadType string) error {
	return fmt.Errorf("unexpected backend type (%s) for payload type (%s)",
		backendType.String(),
		payloadType,
	)
}

func errorToResponse(err error) response.Response {
	var maxBytesError *http.MaxBytesError
	if errors.As(err, &maxBytesError) {
		return ErrResp(http.StatusRequestEntityTooLarge, err, "")
	}
	if errors.As(err, &errutil.Error{}) {
		return response.Err(err)
	}
	if errors.Is(err, datasources.ErrDataSourceNotFound) {
		return ErrResp(http.StatusNotFound, err, "")
	}
	if errors.Is(err, errUnexpectedDatasourceType) {
		return ErrResp(400, err, "")
	}
	if errors.Is(err, errFolderAccess) {
		return toNamespaceErrorResponse(err)
	}
	if errors.Is(err, datasources.ErrDataSourceAccessDenied) {
		return ErrResp(http.StatusForbidden, err, "")
	}
	if errors.Is(err, models.ErrQuotaReached) {
		return ErrResp(http.StatusForbidden, err, "")
	}
	var rejection *models.RuleRejection
	if errors.As(err, &rejection) {
		return validationErrResp(err)
	}
	// Errors from writes through the rules API carry their status.
	var status apierrors.APIStatus
	if errors.As(err, &status) && status.Status().Code >= http.StatusBadRequest {
		return ErrResp(int(status.Status().Code), err, "")
	}
	return ErrResp(http.StatusInternalServerError, err, "")
}
