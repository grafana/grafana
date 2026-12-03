package sso

import (
	"context"
	"errors"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana/pkg/infra/log"
)

var backendLogger = log.New("ssosettings.backend")

// backendError logs an unexpected operation failure and returns a generic
// internal error
func backendError(ctx context.Context, err error) error {
	if _, ok := err.(apierrors.APIStatus); ok { //nolint:errorlint // must match responsewriters.ErrorToAPIStatus
		return err
	}
	backendLogger.FromContext(ctx).Error("SSO settings backend operation failed", "error", err)
	return apierrors.NewInternalError(errors.New("SSO settings operation failed"))
}
