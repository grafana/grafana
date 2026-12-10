package ssosettings

import (
	"github.com/grafana/grafana/pkg/apimachinery/errutil"
)

var (
	errNotFoundBase = errutil.NotFound("sso.notFound", errutil.WithPublicMessage("The provider was not found."))
	ErrNotFound     = errNotFoundBase.Errorf("not found")

	ErrNotConfigurable = errNotFoundBase.Errorf("not configurable")

	ErrBaseInvalidOAuthConfig = errutil.ValidationFailed("sso.invalidOauthConfig")

	ErrInvalidOAuthConfig = func(msg string) error {
		base := ErrBaseInvalidOAuthConfig.Errorf("OAuth settings are invalid")
		base.PublicMessage = msg
		return base
	}

	ErrBaseInvalidAuthJWTSettings = errutil.ValidationFailed("sso.invalidOauthConfig")

	ErrInvalidAuthJWTSettings = func(msg string) error {
		base := ErrBaseInvalidAuthJWTSettings.Errorf("JWT settings are invalid")
		base.PublicMessage = msg
		return base
	}

	ErrInvalidProvider = errutil.ValidationFailed("sso.invalidProvider", errutil.WithPublicMessage("Provider is invalid"))
	ErrInvalidSettings = errutil.ValidationFailed("sso.settings", errutil.WithPublicMessage("Settings field is invalid"))
	ErrEmptyClientId   = errutil.ValidationFailed("sso.emptyClientId", errutil.WithPublicMessage("ClientId cannot be empty"))

	ErrMTSettingsNotImplemented = errutil.NotImplemented("sso.mtSettingsNotImplemented",
		errutil.WithPublicMessage("Resolving SSO settings from the MT-Settings service is not implemented yet")).
		Errorf("MT-Settings SSO settings resolution not implemented")

	ErrMTSettingsClientNotConfigured = errutil.Internal("sso.mtSettingsClientNotConfigured",
		errutil.WithPublicMessage("The MT-Settings service client is not configured")).
		Errorf("MT-Settings client not configured or failed to initialize; see server startup logs")
)
