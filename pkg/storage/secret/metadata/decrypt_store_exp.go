package metadata

import (
	"cmp"
	"context"
	"errors"

	"github.com/puzpuzpuz/xsync/v4"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	claims "github.com/grafana/authlib/types"

	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	decryptcontracts "github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
)

type experimentalDecryptStorage struct {
	*decryptStorage
}

var _ contracts.DecryptStorage = (*experimentalDecryptStorage)(nil)

func (s *experimentalDecryptStorage) DecryptMany(ctx context.Context, namespace xkube.Namespace, names []string) (response contracts.DecryptManyResult, requestErr error) {
	ctx, span := s.tracer.Start(ctx, "DecryptStorage.DecryptManyExperimental", trace.WithAttributes(
		attribute.String("namespace", namespace.String()),
		attribute.Int("name_count", len(names)),
	))
	defer span.End()

	requested := make(map[string]string, len(names))
	defaultIdentity := decryptAuditIdentity(ctx, "")
	for _, name := range names {
		requested[name] = defaultIdentity
	}
	defer func() {
		for name, decrypter := range requested {
			auditErr := cmp.Or(requestErr, contracts.ErrDecryptFailed)
			if response != nil {
				if result, ok := response.Load(name); ok {
					auditErr = result.Error()
				}
			}
			logDecryptAudit(ctx, namespace, name, decrypter, auditErr)
		}
	}()

	if _, ok := claims.AuthInfoFrom(ctx); !ok {
		return nil, contracts.ErrDecryptNotAuthorized
	}

	response = xsync.NewMap[string, decryptcontracts.DecryptResult](xsync.WithPresize(len(requested)))
	if len(requested) == 0 {
		return response, nil
	}

	values, err := s.secureValueMetadataStorage.ReadMany(ctx, namespace, names)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, context.Canceled
		}
		return nil, contracts.ErrDecryptNotFound
	}

	keepers := make(map[string][]*secretv1beta1.SecureValue)
	for name := range requested {
		value := values[name]
		if value == nil {
			response.Store(name, decryptcontracts.NewDecryptResultErr(contracts.ErrDecryptNotFound))
			continue
		}
		if value.Name != name || value.Namespace != namespace.String() {
			response.Store(name, decryptcontracts.NewDecryptResultErr(contracts.ErrDecryptFailed))
			continue
		}
		decrypter, allowed, _ := s.decryptAuthorizer.Authorize(ctx, namespace, name, value.Spec.Decrypters, value.OwnerReferences)
		requested[name] = cmp.Or(decrypter, defaultIdentity)
		if !allowed {
			response.Store(name, decryptcontracts.NewDecryptResultErr(contracts.ErrDecryptNotAuthorized))
			continue
		}
		keepers[value.Status.Keeper] = append(keepers[value.Status.Keeper], value)
	}

	for keeperName, group := range keepers {
		s.decryptKeeperGroup(ctx, namespace, keeperName, group, response)
	}
	return response, nil
}

func (s *experimentalDecryptStorage) decryptKeeperGroup(ctx context.Context, namespace xkube.Namespace, name string, values []*secretv1beta1.SecureValue, response contracts.DecryptManyResult) {
	config, err := s.keeperMetadataStorage.GetKeeperConfig(ctx, namespace.String(), name, contracts.ReadOpts{})
	var keeper contracts.Keeper
	if err == nil {
		keeper, err = s.keeperService.KeeperForConfig(config)
	}
	if err != nil {
		result := decryptcontracts.NewDecryptResultErr(experimentalDecryptError(err))
		for _, value := range values {
			response.Store(value.Name, result)
		}
		return
	}

	var batch []*secretv1beta1.SecureValue
	for _, value := range values {
		if value.Spec.Ref == nil {
			batch = append(batch, value)
			continue
		}
		exposed, err := keeper.RetrieveReference(ctx, config, namespace, *value.Spec.Ref)
		if err != nil {
			response.Store(value.Name, decryptcontracts.NewDecryptResultErr(experimentalDecryptError(err)))
			continue
		}
		response.Store(value.Name, decryptcontracts.NewDecryptResultValue(&exposed))
	}
	if len(batch) == 0 {
		return
	}

	var results contracts.DecryptManyResult
	if batcher, ok := keeper.(contracts.KeeperManyExposer); ok {
		results, err = batcher.ExposeMany(ctx, config, namespace, batch)
	}
	for _, value := range batch {
		outcomeErr := err
		if err == nil && results != nil {
			result, _ := results.Load(value.Name)
			if result.Value() != nil {
				response.Store(value.Name, result)
				continue
			}
			outcomeErr = result.Error()
		}
		response.Store(value.Name, decryptcontracts.NewDecryptResultErr(experimentalDecryptError(outcomeErr)))
	}
}

func experimentalDecryptError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, contracts.ErrDecryptNotAuthorized):
		return contracts.ErrDecryptNotAuthorized
	case errors.Is(err, contracts.ErrDecryptNotFound):
		return contracts.ErrDecryptNotFound
	default:
		return contracts.ErrDecryptFailed
	}
}
