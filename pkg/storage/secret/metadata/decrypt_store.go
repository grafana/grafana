package metadata

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/puzpuzpuz/xsync/v4"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/metadata"

	"github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"

	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	decryptcontracts "github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
	"github.com/grafana/grafana/pkg/storage/secret/metadata/metrics"
)

func ProvideDecryptStorage(
	tracer trace.Tracer,
	keeperService contracts.KeeperService,
	keeperMetadataStorage contracts.KeeperMetadataStorage,
	secureValueMetadataStorage contracts.SecureValueMetadataStorage,
	decryptAuthorizer contracts.DecryptAuthorizer,
	reg prometheus.Registerer,
) (contracts.DecryptStorage, error) {
	if decryptAuthorizer == nil {
		return nil, fmt.Errorf("a decrypt authorizer is required")
	}

	return &decryptStorage{
		tracer:                     tracer,
		keeperMetadataStorage:      keeperMetadataStorage,
		keeperService:              keeperService,
		secureValueMetadataStorage: secureValueMetadataStorage,
		decryptAuthorizer:          decryptAuthorizer,
		metrics:                    metrics.NewStorageMetrics(reg),
	}, nil
}

// decryptStorage is the actual implementation of the decrypt storage.
type decryptStorage struct {
	tracer                     trace.Tracer
	keeperMetadataStorage      contracts.KeeperMetadataStorage
	keeperService              contracts.KeeperService
	secureValueMetadataStorage contracts.SecureValueMetadataStorage
	decryptAuthorizer          contracts.DecryptAuthorizer
	metrics                    *metrics.StorageMetrics
}

// Decrypt decrypts a secure value from the keeper.
func (s *decryptStorage) Decrypt(ctx context.Context, namespace xkube.Namespace, name string) (secretv1beta1.ExposedSecureValue, error) {
	return s.decryptOne(ctx, namespace, name, nil)
}

func (s *decryptStorage) decryptOne(ctx context.Context, namespace xkube.Namespace, name string, sv *secretv1beta1.SecureValue) (_ secretv1beta1.ExposedSecureValue, decryptErr error) {
	ctx, span := s.tracer.Start(ctx, "DecryptStorage.Decrypt", trace.WithAttributes(
		attribute.String("namespace", namespace.String()),
		attribute.String("name", name),
	))
	defer span.End()

	var decrypterIdentity string
	start := time.Now()
	// TEMPORARY: While we evaluate all of our auditing needs, provide one for decrypt operations.
	defer func() {
		decrypterIdentity = decryptAuditIdentity(ctx, decrypterIdentity)
		span.SetAttributes(attribute.String("decrypter.identity", decrypterIdentity))
		if identity, ok := grafanaDecryptIdentity(ctx); ok {
			span.SetAttributes(attribute.String("grafana_decrypter.identity", identity))
		}

		if decryptErr == nil {
			span.SetStatus(codes.Ok, "Decrypt succeeded")
		} else {
			span.SetStatus(codes.Error, "Decrypt failed")
			span.RecordError(decryptErr)
		}

		logDecryptAudit(ctx, namespace, name, decrypterIdentity, decryptErr)
		s.metrics.DecryptDuration.WithLabelValues(metrics.DecryptResultLabel(decryptErr), cmp.Or(decrypterIdentity, "unknown")).Observe(time.Since(start).Seconds())

		// Do not leak error details to caller, return only the wrapped domain errors.
		if decryptErr != nil {
			decryptErr = cmp.Or(errors.Unwrap(decryptErr), contracts.ErrDecryptFailed)
		}
	}()

	// Basic authn check before reading a secure value metadata, it is here on purpose.
	if _, ok := claims.AuthInfoFrom(ctx); !ok {
		return "", fmt.Errorf("no auth info in context (%w)", contracts.ErrDecryptNotAuthorized)
	}

	// The auth token will not necessarily have the permission to read the secure value metadata,
	// but we still need to do it to inspect the `decrypters` field, hence the actual `authorize`
	// function call happens after this.
	if sv == nil {
		var err error
		sv, err = s.secureValueMetadataStorage.Read(ctx, namespace, name, contracts.ReadOpts{})
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return "", fmt.Errorf("operation canceled while reading secure value metadata storage: %v (%w)", err, context.Canceled)
			}

			return "", fmt.Errorf("failed to read secure value metadata storage: %v (%w)", err, contracts.ErrDecryptNotFound)
		}
		if sv == nil {
			return "", fmt.Errorf("bug: sv should not be nil: %v %v", name, namespace)
		}
	}

	decrypterIdentity, authorized, reason := s.decryptAuthorizer.Authorize(ctx, namespace, name, sv.Spec.Decrypters, sv.OwnerReferences)
	if !authorized {
		return "", fmt.Errorf("failed to authorize decryption with reason %v (%w)", reason, contracts.ErrDecryptNotAuthorized)
	}

	keeperConfig, err := s.keeperMetadataStorage.GetKeeperConfig(ctx, namespace.String(), sv.Status.Keeper, contracts.ReadOpts{})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "", fmt.Errorf("operation canceled while reading keeper config metadata storage: %v (%w)", err, context.Canceled)
		}

		return "", fmt.Errorf("failed to read keeper config metadata storage: %v (%w)", err, contracts.ErrDecryptFailed)
	}

	keeper, err := s.keeperService.KeeperForConfig(keeperConfig)
	if err != nil {
		return "", fmt.Errorf("failed to get keeper for config: %v (%w)", err, contracts.ErrDecryptFailed)
	}

	return exposeSecureValue(ctx, keeper, keeperConfig, namespace, name, sv)
}

func exposeSecureValue(ctx context.Context, keeper contracts.Keeper, keeperConfig secretv1beta1.KeeperConfig, namespace xkube.Namespace, name string, sv *secretv1beta1.SecureValue) (secretv1beta1.ExposedSecureValue, error) {
	if sv.Spec.Ref != nil {
		exposedValue, err := keeper.RetrieveReference(ctx, keeperConfig, namespace, *sv.Spec.Ref)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return "", fmt.Errorf("operation canceled while exposing secret using reference: %v (%w)", err, context.Canceled)
			}

			return "", fmt.Errorf("failed to expose secret using reference: %v (%w)", err, contracts.ErrDecryptFailed)
		}

		return exposedValue, nil
	}

	exposedValue, err := keeper.Expose(ctx, keeperConfig, namespace, name, sv.Status.Version)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "", fmt.Errorf("operation canceled while exposing secret: %v (%w)", err, context.Canceled)
		}

		return "", fmt.Errorf("failed to expose secret: %v (%w)", err, contracts.ErrDecryptFailed)
	}

	return exposedValue, nil
}

func decryptAuditIdentity(ctx context.Context, identity string) string {
	if identity != "" {
		return identity
	}
	if authInfo, ok := claims.AuthInfoFrom(ctx); ok && authInfo != nil {
		if identities := authInfo.GetExtra()[authn.ServiceIdentityKey]; len(identities) > 0 {
			return strings.TrimSpace(identities[0])
		}
	}
	return ""
}

func grafanaDecryptIdentity(ctx context.Context) (string, bool) {
	// Grafana can forward its caller's service identity separately from the signed token.
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if identities := md.Get(contracts.HeaderGrafanaServiceIdentityName); len(identities) > 0 {
			return identities[0], true
		}
	}
	return "", false
}

func logDecryptAudit(ctx context.Context, namespace xkube.Namespace, name, identity string, err error) {
	args := []any{
		"namespace", namespace.String(),
		"secret_name", name,
		"decrypter_identity", identity,
	}
	if forwardedIdentity, ok := grafanaDecryptIdentity(ctx); ok {
		args = append(args, "grafana_decrypter_identity", forwardedIdentity)
	}
	if err == nil {
		args = append(args, "operation", "decrypt_secret_success")
	} else {
		args = append(args, "operation", "decrypt_secret_error", "error", err.Error(), "result", metrics.DecryptResultLabel(err))
	}
	logging.FromContext(ctx).Info("Secrets Audit Log", args...)
}

func (s *decryptStorage) DecryptMany(ctx context.Context, namespace xkube.Namespace, names []string) (response contracts.DecryptManyResult, responseErr error) {
	ctx, span := s.tracer.Start(ctx, "DecryptStorage.DecryptMany", trace.WithAttributes(
		attribute.String("namespace", namespace.String()),
		attribute.StringSlice("names", names),
	))
	defer span.End()

	defaultIdentity := decryptAuditIdentity(ctx, "")
	auditIdentities := make(map[string]string, len(names))
	for _, name := range names {
		auditIdentities[name] = defaultIdentity
	}
	defer func() {
		requestErr := responseErr
		if requestErr != nil {
			requestErr = fmt.Errorf("batch decrypt failed: %w", requestErr)
		}
		for name, identity := range auditIdentities {
			if response != nil {
				if result, ok := response.Load(name); ok {
					logDecryptAudit(ctx, namespace, name, identity, result.Error())
					continue
				}
			}
			logDecryptAudit(ctx, namespace, name, identity, cmp.Or(requestErr, contracts.ErrDecryptFailed))
		}
	}()

	// Basic authn check before reading a secure value metadata, it is here on purpose.
	if _, ok := claims.AuthInfoFrom(ctx); !ok {
		return nil, fmt.Errorf("no auth info in context (%w)", contracts.ErrDecryptNotAuthorized)
	}

	// The auth token will not necessarily have the permission to read the secure value metadata,
	// but we still need to do it to inspect the `decrypters` field, hence the actual `authorize`
	// function call happens after this.
	values, readErr := s.secureValueMetadataStorage.ReadMany(ctx, namespace, names)
	if readErr != nil {
		if errors.Is(readErr, context.Canceled) {
			return nil, context.Canceled
		}

		return nil, contracts.ErrDecryptNotFound
	}

	// ---- SERVER FLAG THIS ----
	groupedResults := xsync.NewMap[string, decryptcontracts.DecryptResult](xsync.WithPresize(len(names)))
	byKeeper := make(map[string][]*secretv1beta1.SecureValue)
	for _, sv := range values {
		decrypterIdentity, authorized, _ := s.decryptAuthorizer.Authorize(ctx, namespace, sv.Name, sv.Spec.Decrypters, sv.OwnerReferences)
		if _, requested := auditIdentities[sv.Name]; requested && decrypterIdentity != "" {
			auditIdentities[sv.Name] = decrypterIdentity
		}
		if !authorized {
			groupedResults.Store(sv.Name, decryptcontracts.NewDecryptResultErr(contracts.ErrDecryptNotAuthorized))
			continue
		}
		byKeeper[sv.Status.Keeper] = append(byKeeper[sv.Status.Keeper], sv)
	}

	var fallback sync.WaitGroup
	for keeperName, secureValues := range byKeeper {
		keeperConfig, err := s.keeperMetadataStorage.GetKeeperConfig(ctx, namespace.String(), keeperName, contracts.ReadOpts{})
		var keeper contracts.Keeper
		if err == nil {
			keeper, err = s.keeperService.KeeperForConfig(keeperConfig)
		}
		if err != nil {
			resultErr := contracts.ErrDecryptFailed
			if errors.Is(err, context.Canceled) {
				resultErr = context.Canceled
			}
			for _, sv := range secureValues {
				groupedResults.Store(sv.Name, decryptcontracts.NewDecryptResultErr(resultErr))
			}
			continue
		}

		keeperMany, canBatch := keeper.(contracts.KeeperManyExposer)
		var batch []*secretv1beta1.SecureValue
		for _, sv := range secureValues {
			if canBatch && sv.Spec.Ref == nil {
				batch = append(batch, sv)
				continue
			}
			fallback.Go(func() {
				value, err := exposeSecureValue(ctx, keeper, keeperConfig, namespace, sv.Name, sv)
				if err != nil {
					domainErr := cmp.Or(errors.Unwrap(err), contracts.ErrDecryptFailed)
					groupedResults.Store(sv.Name, decryptcontracts.NewDecryptResultErr(domainErr))
					return
				}
				groupedResults.Store(sv.Name, decryptcontracts.NewDecryptResultValue(&value))
			})
		}
		if len(batch) == 0 {
			continue
		}

		results, err := keeperMany.ExposeMany(ctx, keeperConfig, namespace, batch)
		for _, sv := range batch {
			var result decryptcontracts.DecryptResult
			var found bool
			if err == nil && results != nil {
				result, found = results.Load(sv.Name)
			}
			switch {
			case errors.Is(err, context.Canceled), errors.Is(result.Error(), context.Canceled):
				result = decryptcontracts.NewDecryptResultErr(context.Canceled)
			case !found || result.Error() != nil:
				result = decryptcontracts.NewDecryptResultErr(contracts.ErrDecryptFailed)
			}
			groupedResults.Store(sv.Name, result)
		}
	}
	fallback.Wait()

	if len(values) > 0 {
		for _, name := range names {
			if _, found := values[name]; !found {
				groupedResults.Store(name, decryptcontracts.NewDecryptResultErr(contracts.ErrDecryptNotFound))
			}
		}
		return groupedResults, nil
	}
	// ---- SERVER FLAG THIS ----

	exposed := xsync.NewMap[string, decryptcontracts.DecryptResult](xsync.WithPresize(len(names)))
	seen := make(map[string]struct{}, len(names))

	var group sync.WaitGroup
	for _, name := range names {
		if _, found := seen[name]; found {
			continue
		}
		seen[name] = struct{}{}

		sv, found := values[name]
		if !found {
			// not in storage, immediately return not found.
			exposed.Store(name, decryptcontracts.NewDecryptResultErr(contracts.ErrDecryptNotFound))
			continue
		}

		// The legacy path emits this event in decryptOne.
		delete(auditIdentities, name)
		group.Go(func() {
			value, err := s.decryptOne(ctx, namespace, name, sv)
			if err != nil {
				exposed.Store(name, decryptcontracts.NewDecryptResultErr(err))
				return
			}

			exposed.Store(name, decryptcontracts.NewDecryptResultValue(&value))
		})
	}

	group.Wait()

	return exposed, nil
}
