package remote

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/grafana/alerting/definition"
	alertingNotify "github.com/grafana/alerting/notify"

	apimodels "github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier"
	remoteClient "github.com/grafana/grafana/pkg/services/ngalert/remote/client"
)

// payloadFields are the parts of the remote Alertmanager payload that do not come from the configuration.
type payloadFields struct {
	externalURL   string
	promoteConfig bool
	smtp          SmtpConfigFunc
	runtimeConfig remoteClient.RuntimeConfig
}

func (f payloadFields) build(ctx context.Context, amConfig apimodels.PostableApiAlertingConfig, c alertingNotify.NotificationsConfiguration) (remoteClient.UserGrafanaConfig, error) {
	var smtp remoteClient.SmtpConfig
	if f.smtp != nil {
		var err error
		smtp, err = f.smtp(ctx)
		if err != nil {
			return remoteClient.UserGrafanaConfig{}, fmt.Errorf("unable to read SMTP settings: %w", err)
		}
	}

	return remoteClient.UserGrafanaConfig{
		GrafanaAlertmanagerConfig: remoteClient.GrafanaAlertmanagerConfig{
			AlertmanagerConfig: amConfig,
			Templates:          notifier.TemplateDefinitionsToPostableAPITemplates(c.Templates),
		},
		CreatedAt:     time.Now().Unix(),
		Promoted:      f.promoteConfig,
		ExternalURL:   f.externalURL,
		SmtpConfig:    smtp,
		RuntimeConfig: f.runtimeConfig,
	}, nil
}

// placeholderHash has the maximum length of a hash from calculateUserGrafanaConfigHash (64-bit FNV in hex), so the
// estimate does not depend on the configuration's actual hash.
var placeholderHash = strings.Repeat("0", 16)

// PayloadSizer estimates the size of the configuration payload a remote Alertmanager receives for a stored
// configuration. It builds the payload the same way the sync loop does, but leaves receiver secrets encrypted:
// ciphertext is longer than the plaintext, so the estimate is an upper bound without decrypting every receiver.
type PayloadSizer struct {
	fields payloadFields
	deps   notifier.PrepareConfigDeps
}

// NewPayloadSizer returns a PayloadSizer. deps.Limits can be left unset: limits only affect the local
// Alertmanager and are not part of the payload.
func NewPayloadSizer(cfg AlertmanagerConfig, deps notifier.PrepareConfigDeps) *PayloadSizer {
	return &PayloadSizer{
		fields: payloadFields{
			externalURL: cfg.ExternalURL,
			// Matches the factory, which always promotes the configuration of a remote primary Alertmanager.
			promoteConfig: true,
			smtp:          cfg.SmtpConfig,
			runtimeConfig: cfg.RuntimeConfig,
		},
		deps: deps,
	}
}

func (s *PayloadSizer) PayloadSize(ctx context.Context, orgID int64, serialized []byte) (int, error) {
	// Invalid receivers are validated by the write path; sizing must not reject or log them.
	c, err := notifier.PrepareNotificationsConfig(ctx, s.deps, orgID, serialized, notifier.IgnoreInvalidReceivers)
	if err != nil {
		return 0, fmt.Errorf("unable to prepare configuration: %w", err)
	}

	payload, err := s.fields.build(ctx, notifier.NotificationsConfigurationToPostableAPIConfig(c), c)
	if err != nil {
		return 0, err
	}
	payload.Hash = placeholderHash

	// Same encoding as the client uses for the upload.
	b, err := definition.MarshalJSONWithSecrets(&payload)
	if err != nil {
		return 0, fmt.Errorf("unable to marshal configuration: %w", err)
	}
	return len(b), nil
}
