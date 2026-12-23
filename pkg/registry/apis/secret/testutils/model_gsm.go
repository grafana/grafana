package testutils

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"

	claims "github.com/grafana/authlib/types"
	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
)

type ModelSecureValue struct {
	*secretv1beta1.SecureValue
	active       bool
	created      time.Time
	updated      time.Time
	leaseCreated time.Time
	// Database column: secret_secure_value.lease_duration
	leaseDuration time.Duration
	// Database column: secret_secure_value.gc_attempts
	gcAttempts int
}

type ModelKeeper struct {
	namespace  string
	name       string
	active     bool
	keeperType secretv1beta1.KeeperType
}

// A simplified in memoruy model of the grafana secrets manager
type ModelGsm struct {
	SecureValues        []*ModelSecureValue
	Keepers             []*ModelKeeper
	modelSecretsManager *ModelAWSSecretsManager
	// The kv backend rejects creating a secure value that has an active version, the sql backend replaces the active version
	RejectCreateOverActive bool
}

func NewModelGsm(modelSecretsManager *ModelAWSSecretsManager) *ModelGsm {
	return &ModelGsm{modelSecretsManager: modelSecretsManager}
}

func (m *ModelGsm) getNewVersionNumber(namespace, name string) int64 {
	latestVersion := int64(0)
	for _, sv := range m.SecureValues {
		if sv.Namespace == namespace && sv.Name == name {
			latestVersion = max(latestVersion, sv.Status.Version)
		}
	}
	return latestVersion + 1
}

func (m *ModelGsm) SetVersionToActive(namespace, name string, version int64) {
	for _, sv := range m.SecureValues {
		if sv.Namespace == namespace && sv.Name == name {
			sv.active = sv.Status.Version == version
		}
	}
}

func (m *ModelGsm) SetVersionToInactive(namespace, name string, version int64) {
	for _, sv := range m.SecureValues {
		if sv.Namespace == namespace && sv.Name == name && sv.Status.Version == version {
			sv.active = false
			return
		}
	}
}

func (m *ModelGsm) ReadActiveVersion(namespace, name string) *ModelSecureValue {
	for _, sv := range m.SecureValues {
		if sv.Namespace == namespace && sv.Name == name && sv.active {
			return sv
		}
	}

	return nil
}

func (m *ModelGsm) Create(now time.Time, sv *secretv1beta1.SecureValue) (*secretv1beta1.SecureValue, error) {
	return m.createNewVersion(now, sv, m.RejectCreateOverActive)
}

func (m *ModelGsm) createNewVersion(now time.Time, sv *secretv1beta1.SecureValue, rejectIfActive bool) (*secretv1beta1.SecureValue, error) {
	if len(sv.OwnerReferences) > 1 {
		return nil, contracts.ErrTooManyOwnerReferences
	}

	keeper := m.getActiveKeeper(sv.Namespace)

	if sv.Spec.Ref != nil && keeper.keeperType == secretv1beta1.SystemKeeperType {
		return nil, contracts.ErrReferenceWithSystemKeeper
	}

	sv = sv.DeepCopy()

	// Preserve the original creation time if this secure value already exists
	created := now
	activeSv := m.ReadActiveVersion(sv.Namespace, sv.Name)
	if activeSv != nil {
		created = activeSv.created
	}

	modelSv := &ModelSecureValue{SecureValue: sv, active: false, created: created, updated: now}
	modelSv.Status.Version = m.getNewVersionNumber(modelSv.Namespace, modelSv.Name)
	modelSv.Status.ExternalID = fmt.Sprintf("%d", modelSv.Status.Version)
	modelSv.Status.Keeper = keeper.name
	m.SecureValues = append(m.SecureValues, modelSv)

	// The new version is stored before the activation fails, so it's left inactive for the gc worker to clean up
	if rejectIfActive && activeSv != nil {
		return nil, contracts.ErrSecureValueAlreadyExists
	}

	m.SetVersionToActive(modelSv.Namespace, modelSv.Name, modelSv.Status.Version)
	return modelSv.SecureValue, nil
}

func (m *ModelGsm) getActiveKeeper(namespace string) *ModelKeeper {
	for _, k := range m.Keepers {
		if k.namespace == namespace && k.active {
			return k
		}
	}

	// Default to the system keeper when there are no active keepers in the namespace
	return &ModelKeeper{
		namespace:  namespace,
		name:       contracts.SystemKeeperName,
		active:     true,
		keeperType: secretv1beta1.SystemKeeperType,
	}
}

func (m *ModelGsm) keeperExists(namespace, name string) bool {
	return m.findKeeper(namespace, name) != nil
}

func (m *ModelGsm) findKeeper(namespace, name string) *ModelKeeper {
	// The system keeper is not in the list of keepers
	if name == contracts.SystemKeeperName {
		return &ModelKeeper{namespace: namespace, name: contracts.SystemKeeperName, active: true, keeperType: secretv1beta1.SystemKeeperType}
	}
	for _, k := range m.Keepers {
		if k.namespace == namespace && k.name == name {
			return k
		}
	}
	return nil
}

func (m *ModelGsm) CreateKeeper(keeper *secretv1beta1.Keeper) (*secretv1beta1.Keeper, error) {
	if m.keeperExists(keeper.Namespace, keeper.Name) {
		return nil, contracts.ErrKeeperAlreadyExists
	}

	var keeperType secretv1beta1.KeeperType
	switch {
	case keeper.Spec.Aws != nil:
		keeperType = secretv1beta1.AWSKeeperType
	default:
		keeperType = secretv1beta1.SystemKeeperType
	}

	m.Keepers = append(m.Keepers, &ModelKeeper{namespace: keeper.Namespace, name: keeper.Name, keeperType: keeperType})

	return keeper.DeepCopy(), nil
}

func (m *ModelGsm) SetKeeperAsActive(namespace, keeperName string) error {
	// Set every other keeper in the namespace as inactive
	for _, k := range m.Keepers {
		if k.namespace == namespace {
			k.active = k.name == keeperName
		}
	}

	return nil
}

func (m *ModelGsm) Update(ctx context.Context, now time.Time, newSecureValue *secretv1beta1.SecureValue) (*secretv1beta1.SecureValue, bool, error) {
	sv := m.ReadActiveVersion(newSecureValue.Namespace, newSecureValue.Name)
	if sv == nil {
		return nil, false, contracts.ErrSecureValueNotFound
	}

	authInfo, ok := claims.AuthInfoFrom(ctx)
	if !ok || authInfo.GetIdentityType() != claims.TypeAccessPolicy {
		newSecureValue.OwnerReferences = sv.OwnerReferences
	}

	// If the keeper doesn't exist, return an error
	if !m.keeperExists(sv.Namespace, sv.Status.Keeper) {
		return nil, false, contracts.ErrKeeperNotFound
	}

	// If the payload doesn't contain a value and it's not using a reference, get the value from current version
	if newSecureValue.Spec.Value == nil && newSecureValue.Spec.Ref == nil {
		// Tried to update a secure value without providing a new value or a ref
		if sv.Spec.Value == nil {
			return nil, false, contracts.ErrSecureValueMissingSecretAndRef
		}
		newSecureValue.Spec.Value = sv.Spec.Value
	}

	// Updates always replace the active version
	createdSv, err := m.createNewVersion(now, newSecureValue, false)

	return createdSv, true, err
}

func (m *ModelGsm) Delete(namespace, name string) (*secretv1beta1.SecureValue, error) {
	modelSv := m.ReadActiveVersion(namespace, name)
	if modelSv == nil {
		return nil, contracts.ErrSecureValueNotFound
	}
	m.SetVersionToInactive(namespace, name, modelSv.Status.Version)
	return modelSv.SecureValue, nil
}

func (m *ModelGsm) List(namespace string) (*secretv1beta1.SecureValueList, error) {
	out := make([]secretv1beta1.SecureValue, 0)

	for _, v := range m.SecureValues {
		if v.Namespace == namespace && v.active {
			out = append(out, *v.SecureValue)
		}
	}

	return &secretv1beta1.SecureValueList{Items: out}, nil
}

func (m *ModelGsm) Decrypt(ctx context.Context, decrypter, namespace, name string) (map[string]decrypt.DecryptResult, error) {
	for _, v := range m.SecureValues {
		if v.Namespace == namespace &&
			v.Name == name &&
			v.active {
			if slices.ContainsFunc(v.Spec.Decrypters, func(d string) bool { return d == decrypter }) {
				switch {
				// It's a secure value that specifies the secret
				case v.Spec.Value != nil:
					return map[string]decrypt.DecryptResult{
						name: decrypt.NewDecryptResultValue(v.DeepCopy().Spec.Value),
					}, nil

				// It's a secure value that references a secret on a 3rd party store
				case v.Spec.Ref != nil:
					keeper := m.findKeeper(v.Namespace, v.Status.Keeper)
					switch keeper.keeperType {
					case secretv1beta1.AWSKeeperType:
						exposedValue, err := m.modelSecretsManager.RetrieveReference(ctx, nil, xkube.Namespace(namespace), *v.Spec.Ref)
						if err != nil {
							return map[string]decrypt.DecryptResult{
								name: decrypt.NewDecryptResultErr(fmt.Errorf("%w: %w", contracts.ErrDecryptFailed, err)),
							}, nil
						}
						return map[string]decrypt.DecryptResult{
							name: decrypt.NewDecryptResultValue(&exposedValue),
						}, nil

					// Other keepers are not implemented so we default to the system keeper
					default:
						// The system keeper doesn't implement Reference so decryption always fails
						return map[string]decrypt.DecryptResult{
							name: decrypt.NewDecryptResultErr(contracts.ErrDecryptFailed),
						}, nil
					}

				default:
					panic("bug: secure value where Spec.Value and Spec.Ref are nil")
				}
			}

			return map[string]decrypt.DecryptResult{
				name: decrypt.NewDecryptResultErr(contracts.ErrDecryptNotAuthorized),
			}, nil
		}
	}
	return map[string]decrypt.DecryptResult{
		name: decrypt.NewDecryptResultErr(contracts.ErrDecryptNotFound),
	}, nil
}

func (m *ModelGsm) Read(namespace, name string) (*secretv1beta1.SecureValue, error) {
	modelSv := m.ReadActiveVersion(namespace, name)
	if modelSv == nil {
		return nil, contracts.ErrSecureValueNotFound
	}
	return modelSv.SecureValue, nil
}

func (m *ModelGsm) LeaseInactiveSecureValues(now time.Time, minAge, leaseTTL time.Duration, maxBatchSize uint16) ([]*ModelSecureValue, error) {
	// Match the candidate query's order, including equal creation timestamps.
	slices.SortStableFunc(m.SecureValues, func(a, b *ModelSecureValue) int {
		if order := a.created.Compare(b.created); order != 0 {
			return order
		}
		return cmp.Compare(a.UID, b.UID)
	})

	out := make([]*ModelSecureValue, 0)

	for _, sv := range m.SecureValues {
		if len(out) >= int(maxBatchSize) {
			break
		}

		if !sv.active &&
			now.Sub(sv.updated) > minAge &&
			now.Sub(sv.leaseCreated) > sv.leaseDuration {
			sv.leaseCreated = now
			sv.leaseDuration = time.Duration(leaseTTL.Seconds()*math.Pow(2, float64(sv.gcAttempts))) * time.Second
			out = append(out, sv)
		}
	}

	return out, nil
}

func (m *ModelGsm) Lease(now time.Time, leaseTTL time.Duration, svs []*ModelSecureValue) {
	for _, sv := range svs {
		sv.leaseCreated = now
		sv.leaseDuration = time.Duration(leaseTTL.Seconds()*math.Pow(2, float64(sv.gcAttempts))) * time.Second
	}
}

func (m *ModelGsm) IncGCAttemptCount(svs []*ModelSecureValue) map[*ModelSecureValue]int {
	out := make(map[*ModelSecureValue]int, len(svs))
	for _, sv := range svs {
		if _, ok := out[sv]; ok {
			continue
		}
		if !sv.active {
			sv.gcAttempts++
		}
		out[sv] = sv.gcAttempts
	}
	return out
}

func (m *ModelGsm) SetInactiveAllFromGroup(namespace, apiGroup string) error {
	for _, sv := range m.SecureValues {
		if sv.Namespace != namespace || !sv.active || len(sv.OwnerReferences) == 0 {
			continue
		}
		gv, err := schema.ParseGroupVersion(sv.OwnerReferences[0].APIVersion)
		if err != nil {
			return err
		}
		if gv.Group == apiGroup {
			sv.active = false
		}
	}
	return nil
}

// EligibleInactiveSecureValues returns every inactive secure value that can be leased, in no particular order.
func (m *ModelGsm) EligibleInactiveSecureValues(now time.Time, minAge time.Duration) []*ModelSecureValue {
	out := make([]*ModelSecureValue, 0)
	for _, sv := range m.SecureValues {
		if !sv.active &&
			now.Sub(sv.updated) > minAge &&
			now.Sub(sv.leaseCreated) > sv.leaseDuration {
			out = append(out, sv)
		}
	}
	return out
}

func (m *ModelGsm) DeleteSecureValues(svs []*ModelSecureValue) {
	// PERF: The slices are always small
	m.SecureValues = slices.DeleteFunc(m.SecureValues, func(v *ModelSecureValue) bool {
		return slices.Contains(svs, v)
	})
}
