package service

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"

	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/service/metrics"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
)

var _ contracts.SecureValueService = (*SecureValueService)(nil)

type SecureValueService struct {
	tracer                     trace.Tracer
	accessClient               claims.AccessClient
	secureValueMetadataStorage contracts.SecureValueMetadataStorage
	secureValueValidator       contracts.SecureValueValidator
	secureValueMutator         contracts.SecureValueMutator
	keeperMetadataStorage      contracts.KeeperMetadataStorage
	keeperService              contracts.KeeperService
	metrics                    *metrics.SecureValueServiceMetrics
}

func ProvideSecureValueService(
	tracer trace.Tracer,
	accessClient claims.AccessClient,
	secureValueMetadataStorage contracts.SecureValueMetadataStorage,
	secureValueValidator contracts.SecureValueValidator,
	secureValueMutator contracts.SecureValueMutator,
	keeperMetadataStorage contracts.KeeperMetadataStorage,
	keeperService contracts.KeeperService,
	reg prometheus.Registerer,
) contracts.SecureValueService {
	return &SecureValueService{
		tracer:                     tracer,
		accessClient:               accessClient,
		secureValueMetadataStorage: secureValueMetadataStorage,
		secureValueValidator:       secureValueValidator,
		secureValueMutator:         secureValueMutator,
		keeperMetadataStorage:      keeperMetadataStorage,
		keeperService:              keeperService,
		metrics:                    metrics.NewSecureValueServiceMetrics(reg),
	}
}

func (s *SecureValueService) Create(ctx context.Context, sv *secretv1beta1.SecureValue, actorUID string) (createdSv *secretv1beta1.SecureValue, createErr error) {
	start := time.Now()

	ctx, span := s.tracer.Start(ctx, "SecureValueService.Create", trace.WithAttributes(
		attribute.String("namespace", sv.GetNamespace()),
		attribute.String("actor", actorUID),
	))
	defer span.End()

	defer func() {
		args := []any{
			"namespace", sv.GetNamespace(),
			"actorUID", actorUID,
		}

		if createdSv != nil {
			args = append(args, "name", createdSv.GetName())
			span.SetAttributes(attribute.String("name", createdSv.GetName()))
		}

		success := createErr == nil
		args = append(args, "success", success)
		if !success {
			span.SetStatus(codes.Error, "SecureValueService.Create failed")
			span.RecordError(createErr)
			args = append(args, "error", createErr)
		}

		logging.FromContext(ctx).Info("SecureValueService.Create finished", args...)

		s.metrics.SecureValueCreateDuration.WithLabelValues(strconv.FormatBool(success)).Observe(time.Since(start).Seconds())
	}()

	var (
		keeperName                            = contracts.SystemKeeperName
		keeperCfg  secretv1beta1.KeeperConfig = secretv1beta1.NewNamedKeeperConfig(contracts.SystemKeeperName, &secretv1beta1.SystemKeeperConfig{})
	)

	// Secure value creation for non-inline secure values uses the active keeper
	// Inline secure values always use the `system` keeper.
	if isInline := len(sv.OwnerReferences) > 0 && !contracts.IsStandalone(sv); !isInline {
		activeKeeperName, activeKeeperCfg, err := s.keeperMetadataStorage.GetActiveKeeperConfig(ctx, sv.Namespace)
		if err != nil {
			return nil, fmt.Errorf("fetching active keeper config: namespace=%+v %w", sv.Namespace, err)
		}

		keeperName = activeKeeperName
		keeperCfg = activeKeeperCfg
	}

	// Create doesn't read a secure value before creating a new version
	// so there's no observed version to pass.
	const observedVersion = 0
	return s.createNewVersion(ctx, keeperName, keeperCfg, sv, actorUID, observedVersion)
}

func (s *SecureValueService) Update(ctx context.Context, newSecureValue *secretv1beta1.SecureValue, actorUID string) (_ *secretv1beta1.SecureValue, sync bool, updateErr error) {
	start := time.Now()
	name, namespace := newSecureValue.GetName(), newSecureValue.GetNamespace()

	ctx, span := s.tracer.Start(ctx, "SecureValueService.Update", trace.WithAttributes(
		attribute.String("name", name),
		attribute.String("namespace", namespace),
		attribute.String("actor", actorUID),
	))
	defer span.End()

	defer func() {
		args := []any{
			"name", name,
			"namespace", namespace,
			"actorUID", actorUID,
			"sync", sync,
		}

		success := updateErr == nil
		args = append(args, "success", success)
		if !success {
			span.SetStatus(codes.Error, "SecureValueService.Update failed")
			span.RecordError(updateErr)
			args = append(args, "error", updateErr)
		}

		logging.FromContext(ctx).Info("SecureValueService.Update finished", args...)

		s.metrics.SecureValueUpdateDuration.WithLabelValues(strconv.FormatBool(success)).Observe(time.Since(start).Seconds())
	}()

	currentVersion, err := s.secureValueMetadataStorage.Read(ctx, xkube.Namespace(newSecureValue.Namespace), newSecureValue.Name, contracts.ReadOpts{})
	if err != nil {
		return nil, false, fmt.Errorf("reading secure value secret: %+w", err)
	}

	// only service identities are allowed to mutate owner references after a secure value is created.
	// for any other identity, preserve the existing ones to prevent unauthorized changes,
	// except that standalone secure values may be re-pointed to another owner.
	preserveOwnerReferencesForNonAccessPolicy(ctx, currentVersion, newSecureValue)

	const updateIsSync = true
	createdSv, err := s.writeNextVersion(ctx, currentVersion, newSecureValue, actorUID)
	return createdSv, updateIsSync, err
}

// BindOwner pins a standalone secure value that is reserved for the owner's name to the owner's
// uid. It does nothing when the secure value is not standalone or is already pinned to this
// owner. Concurrent binds conflict instead of overwriting each other's pin.
func (s *SecureValueService) BindOwner(ctx context.Context, namespace xkube.Namespace, name string, owner metav1.OwnerReference, actorUID string) error {
	ctx, span := s.tracer.Start(ctx, "SecureValueService.BindOwner", trace.WithAttributes(
		attribute.String("name", name),
		attribute.String("namespace", namespace.String()),
		attribute.String("owner.kind", owner.Kind),
		attribute.String("owner.name", owner.Name),
	))
	defer span.End()

	if owner.UID == "" {
		return fmt.Errorf("binding secure value %s: owner uid is required", name)
	}

	currentVersion, err := s.secureValueMetadataStorage.Read(ctx, namespace, name, contracts.ReadOpts{})
	if err != nil {
		return fmt.Errorf("reading secure value: %w", err)
	}
	if !contracts.IsStandalone(currentVersion) {
		return nil
	}
	if !sameOwnerName(owner, currentVersion.OwnerReferences) {
		return fmt.Errorf("secure value %s is reserved for another owner: %w", name, contracts.ErrStandaloneOwnerMismatch)
	}

	switch currentVersion.GetAnnotations()[contracts.AnnoKeyOwnerUID] {
	case string(owner.UID):
		return nil
	case "":
	default:
		return fmt.Errorf("secure value %s is pinned to another owner instance: %w", name, contracts.ErrStandaloneOwnerMismatch)
	}

	next := currentVersion.DeepCopy()
	next.OwnerReferences = []metav1.OwnerReference{owner}
	_, err = s.writeNextVersion(ctx, currentVersion, next, actorUID)
	return err
}

// writeNextVersion stores newSecureValue as the version after currentVersion, in the keeper
// currentVersion was created with. It fails if another version was written in between.
func (s *SecureValueService) writeNextVersion(ctx context.Context, currentVersion, newSecureValue *secretv1beta1.SecureValue, actorUID string) (*secretv1beta1.SecureValue, error) {
	keeperCfg, err := s.keeperMetadataStorage.GetKeeperConfig(ctx, currentVersion.Namespace, currentVersion.Status.Keeper, contracts.ReadOpts{})
	if err != nil {
		return nil, fmt.Errorf("fetching keeper config: namespace=%+v keeper: %q %w", newSecureValue.Namespace, currentVersion.Status.Keeper, err)
	}

	if newSecureValue.Spec.Value == nil && newSecureValue.Spec.Ref == nil {
		keeper, err := s.keeperService.KeeperForConfig(keeperCfg)
		if err != nil {
			return nil, fmt.Errorf("getting keeper for config: namespace=%+v keeperName=%+v %w", newSecureValue.Namespace, newSecureValue.Status.Keeper, err)
		}
		logging.FromContext(ctx).Debug("retrieved keeper", "namespace", newSecureValue.Namespace, "type", keeperCfg.Type())

		secret, err := keeper.Expose(ctx, keeperCfg, xkube.Namespace(newSecureValue.Namespace), newSecureValue.Name, currentVersion.Status.Version)
		if err != nil {
			return nil, fmt.Errorf("reading secret value from keeper: %w %w", contracts.ErrSecureValueMissingSecretAndRef, err)
		}

		newSecureValue.Spec.Value = &secret
	}

	// Secure value updates use the keeper used to create the secure value
	return s.createNewVersion(ctx, currentVersion.Status.Keeper, keeperCfg, newSecureValue, actorUID, currentVersion.Status.Version)
}

func (s *SecureValueService) createNewVersion(ctx context.Context, keeperName string, keeperCfg secretv1beta1.KeeperConfig, sv *secretv1beta1.SecureValue, actorUID string, observedVersion int64) (*secretv1beta1.SecureValue, error) {
	if keeperName == "" {
		return nil, fmt.Errorf("keeper name is required, got empty string")
	}
	if err := s.secureValueMutator.Mutate(sv, admission.Create); err != nil {
		return nil, err
	}

	if errorList := s.secureValueValidator.Validate(sv, nil, admission.Create); len(errorList) > 0 {
		return nil, contracts.NewErrValidateSecureValue(errorList)
	}

	if sv.Spec.Ref != nil && keeperCfg.Type() == secretv1beta1.SystemKeeperType {
		return nil, contracts.ErrReferenceWithSystemKeeper
	}

	createdSv, err := s.secureValueMetadataStorage.Create(ctx, keeperName, sv, actorUID)
	if err != nil {
		return nil, fmt.Errorf("creating secure value: %w", err)
	}

	createdSv.Status = secretv1beta1.SecureValueStatus{
		Version: createdSv.Status.Version,
		Keeper:  keeperName,
	}

	keeper, err := s.keeperService.KeeperForConfig(keeperCfg)
	if err != nil {
		return nil, fmt.Errorf("getting keeper for config: namespace=%+v keeperName=%+v %w", createdSv.Namespace, keeperName, err)
	}
	logging.FromContext(ctx).Debug("retrieved keeper", "namespace", createdSv.Namespace, "type", keeperCfg.Type())
	// TODO: can we stop using external id?
	// TODO: store uses only the namespace and returns and id. It could be a kv instead.
	// TODO: check that the encrypted store works with multiple versions
	switch {
	case sv.Spec.Value != nil:
		externalID, err := keeper.Store(ctx, keeperCfg, xkube.Namespace(createdSv.Namespace), createdSv.Name, createdSv.Status.Version, sv.Spec.Value.DangerouslyExposeAndConsumeValue())
		if err != nil {
			return nil, fmt.Errorf("storing secure value in keeper: %w", err)
		}
		createdSv.Status.ExternalID = string(externalID)

		if err := s.secureValueMetadataStorage.SetExternalID(ctx, xkube.Namespace(createdSv.Namespace), createdSv.Name, createdSv.Status.Version, externalID); err != nil {
			return nil, fmt.Errorf("setting secure value external id: %w", err)
		}

	case sv.Spec.Ref != nil:
		// No-op, there's nothing to store in the keeper since the
		// secret is already stored in the 3rd party secret store
		// and it's being referenced.

	default:
		return nil, fmt.Errorf("secure value doesn't specify either a secret value or a reference")
	}

	if err := s.secureValueMetadataStorage.SetVersionToActive(ctx, xkube.Namespace(createdSv.Namespace), createdSv.Name, createdSv.Status.Version, observedVersion); err != nil {
		return nil, fmt.Errorf("marking secure value version as active: %w", err)
	}

	// In a single query:
	// TODO: set external id
	// TODO: set to active

	return createdSv, nil
}

func (s *SecureValueService) Read(ctx context.Context, namespace xkube.Namespace, name string) (_ *secretv1beta1.SecureValue, readErr error) {
	if namespace == "" {
		return nil, contracts.ErrSecureValueNamespaceEmpty
	}
	if name == "" {
		return nil, contracts.ErrSecureValueNameEmpty
	}

	start := time.Now()

	ctx, span := s.tracer.Start(ctx, "SecureValueService.Read", trace.WithAttributes(
		attribute.String("name", name),
		attribute.String("namespace", namespace.String()),
	))

	defer func() {
		args := []any{
			"name", name,
			"namespace", namespace.String(),
		}

		success := readErr == nil
		args = append(args, "success", success)
		if !success {
			span.SetStatus(codes.Error, "SecureValueService.Read failed")
			span.RecordError(readErr)
			args = append(args, "error", readErr)
		}

		logging.FromContext(ctx).Info("SecureValueService.Read finished", args...)

		s.metrics.SecureValueReadDuration.WithLabelValues(strconv.FormatBool(success)).Observe(time.Since(start).Seconds())
	}()

	defer span.End()

	return s.secureValueMetadataStorage.Read(ctx, namespace, name, contracts.ReadOpts{ForUpdate: false})
}

func (s *SecureValueService) List(ctx context.Context, namespace xkube.Namespace) (_ *secretv1beta1.SecureValueList, listErr error) {
	if namespace == "" {
		return nil, contracts.ErrSecureValueNamespaceEmpty
	}

	start := time.Now()

	ctx, span := s.tracer.Start(ctx, "SecureValueService.List", trace.WithAttributes(
		attribute.String("namespace", namespace.String()),
	))
	defer span.End()

	defer func() {
		args := []any{
			"namespace", namespace,
		}

		success := listErr == nil
		args = append(args, "success", success)
		if !success {
			span.SetStatus(codes.Error, "SecureValueService.List failed")
			span.RecordError(listErr)
			args = append(args, "error", listErr)
		}

		logging.FromContext(ctx).Info("SecureValueService.List finished", args...)

		s.metrics.SecureValueListDuration.WithLabelValues(strconv.FormatBool(success)).Observe(time.Since(start).Seconds())
	}()

	user, ok := claims.AuthInfoFrom(ctx)
	if !ok {
		return nil, fmt.Errorf("missing auth info in context")
	}

	//nolint:staticcheck // SA1019: Compile is deprecated but BatchCheck is not yet fully implemented
	hasPermissionFor, _, err := s.accessClient.Compile(ctx, user, claims.ListRequest{
		Group:     secretv1beta1.APIGroup,
		Resource:  secretv1beta1.SecureValuesResourceInfo.GetName(),
		Namespace: namespace.String(),
		Verb:      utils.VerbGet, // Why not VerbList?
	})
	if err != nil {
		return nil, fmt.Errorf("failed to compile checker: %w", err)
	}

	secureValuesMetadata, err := s.secureValueMetadataStorage.List(ctx, namespace)
	if err != nil {
		return nil, fmt.Errorf("fetching secure values from storage: %+w", err)
	}

	out := make([]secretv1beta1.SecureValue, 0)

	for _, metadata := range secureValuesMetadata {
		// Check whether the user has permission to access this specific SecureValue in the namespace.
		if !hasPermissionFor(metadata.Name, "") {
			continue
		}

		out = append(out, metadata)
	}

	return &secretv1beta1.SecureValueList{
		Items: out,
	}, nil
}

func (s *SecureValueService) Delete(ctx context.Context, namespace xkube.Namespace, name string) (_ *secretv1beta1.SecureValue, deleteErr error) {
	if namespace == "" {
		return nil, contracts.ErrSecureValueNamespaceEmpty
	}
	if name == "" {
		return nil, contracts.ErrSecureValueNameEmpty
	}

	start := time.Now()

	ctx, span := s.tracer.Start(ctx, "SecureValueService.Delete", trace.WithAttributes(
		attribute.String("name", name),
		attribute.String("namespace", namespace.String()),
	))
	defer span.End()

	defer func() {
		args := []any{
			"name", name,
			"namespace", namespace,
		}

		success := deleteErr == nil
		args = append(args, "success", success)
		if !success {
			span.SetStatus(codes.Error, "SecureValueService.Delete failed")
			span.RecordError(deleteErr)
			args = append(args, "error", deleteErr)
		}

		logging.FromContext(ctx).Info("SecureValueService.Delete finished", args...)

		s.metrics.SecureValueDeleteDuration.WithLabelValues(strconv.FormatBool(success)).Observe(time.Since(start).Seconds())
	}()

	// TODO: does this need to be for update?
	sv, err := s.secureValueMetadataStorage.Read(ctx, namespace, name, contracts.ReadOpts{ForUpdate: true})
	if err != nil {
		return nil, fmt.Errorf("fetching secure value: %+w", err)
	}

	if err := s.secureValueMetadataStorage.SetVersionToInactive(ctx, namespace, name, sv.Status.Version); err != nil {
		return nil, fmt.Errorf("setting secure value version to inactive: %+w", err)
	}

	return sv, nil
}

func (s *SecureValueService) DeleteAllFromGroup(ctx context.Context, namespace xkube.Namespace, apiGroup string) (deleteAllErr error) {
	start := time.Now()

	ctx, span := s.tracer.Start(ctx, "SecureValueService.DeleteAllFromGroup", trace.WithAttributes(
		attribute.String("namespace", namespace.String()),
		attribute.String("apiGroup", apiGroup),
	))
	defer span.End()

	defer func() {
		args := []any{
			"namespace", namespace.String(),
			"apiGroup", apiGroup,
		}

		success := deleteAllErr == nil
		args = append(args, "success", success)
		if !success {
			span.SetStatus(codes.Error, "SecureValueService.DeleteAllFromGroup failed")
			span.RecordError(deleteAllErr)
			args = append(args, "error", deleteAllErr)
		}

		logging.FromContext(ctx).Debug("SecureValueService.DeleteAllFromGroup finished", args...)

		s.metrics.SecureValueDeleteAllFromGroupDuration.WithLabelValues(strconv.FormatBool(success)).Observe(time.Since(start).Seconds())
	}()

	if err := s.secureValueMetadataStorage.SetInactiveAllFromGroup(ctx, namespace, apiGroup); err != nil {
		return fmt.Errorf("deleting all secure values from group %q in namespace %q: %w", apiGroup, namespace, err)
	}

	return nil
}

func (s *SecureValueService) SetKeeperAsActive(ctx context.Context, namespace xkube.Namespace, name string) error {
	// The system keeper is not in the database, so skip checking it exists.
	// TODO: should the system keeper be in the database?
	if name != contracts.SystemKeeperName {
		// Check keeper exists. No need to worry about time of check to time of use
		// since trying to activate a just deleted keeper will result in all
		// keepers being inactive and defaulting to the system keeper.
		if _, err := s.keeperMetadataStorage.Read(ctx, namespace, name, contracts.ReadOpts{}); err != nil {
			return fmt.Errorf("reading keeper before setting as active: %w", err)
		}
	}
	if err := s.keeperMetadataStorage.SetAsActive(ctx, namespace, name); err != nil {
		return fmt.Errorf("calling keeper metadata storage to set keeper as active: %w", err)
	}
	return nil
}

func preserveOwnerReferencesForNonAccessPolicy(ctx context.Context, currentSecureValue, newSecureValue *secretv1beta1.SecureValue) {
	authInfo, ok := claims.AuthInfoFrom(ctx)
	if ok && authInfo.GetIdentityType() == claims.TypeAccessPolicy {
		return
	}

	if !contracts.IsStandalone(currentSecureValue) {
		newSecureValue.OwnerReferences = currentSecureValue.OwnerReferences
		return
	}

	// A standalone secure value may be re-pointed by anyone allowed to update it: to a specific
	// owner instance, or by name only to reserve it for an owner that may not exist yet.
	// Reads do not return the owner uid, so echoing the stored owner back keeps its pin.
	pin := currentSecureValue.GetAnnotations()[contracts.AnnoKeyOwnerUID]
	owners := newSecureValue.OwnerReferences
	switch {
	case len(owners) == 1 && owners[0].UID != "":
		return // the mutator pins the new owner
	case len(owners) == 1 && !sameOwnerName(owners[0], currentSecureValue.OwnerReferences):
		pin = ""
	default:
		newSecureValue.OwnerReferences = currentSecureValue.OwnerReferences
	}

	annotations := newSecureValue.GetAnnotations()
	if annotations == nil {
		annotations = make(map[string]string)
	}
	if pin == "" {
		delete(annotations, contracts.AnnoKeyOwnerUID)
	} else {
		annotations[contracts.AnnoKeyOwnerUID] = pin
	}
	newSecureValue.SetAnnotations(annotations)
}

func sameOwnerName(owner metav1.OwnerReference, current []metav1.OwnerReference) bool {
	if len(current) != 1 {
		return false
	}

	gv, err := schema.ParseGroupVersion(owner.APIVersion)
	if err != nil {
		return false
	}
	currentGV, err := schema.ParseGroupVersion(current[0].APIVersion)
	if err != nil {
		return false
	}

	return gv.Group == currentGV.Group && owner.Kind == current[0].Kind && owner.Name == current[0].Name
}
