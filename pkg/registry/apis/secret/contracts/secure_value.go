package contracts

import (
	"context"
	"errors"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"

	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
)

// The maximum size of a secure value in bytes when written as raw input.
const SecureValueRawInputMaxSizeBytes = 24 << 10 // 24 KiB

// The legacy permission table stores resource identifiers in 40 characters.
const SecureValueNameMaxLength = 40

const (
	// AnnoKeyLifecycle set to LifecycleStandalone keeps a secure value when its owner is
	// deleted. The owner reference then only records which resource may reference it.
	AnnoKeyLifecycle    = "secret.grafana.app/lifecycle"
	LifecycleStandalone = "standalone"

	// AnnoKeyOwnerUID pins a standalone secure value to one instance of its owner, so a
	// recreated owner with the same name does not inherit it. Without it the secure value
	// is only reserved for the owner's name, which lets it be chosen before the owner
	// exists; the pin is set once the owner is stored. Metadata storage does not persist
	// owner reference UIDs, which is why it is kept as an annotation.
	AnnoKeyOwnerUID = "secret.grafana.app/owner-uid"
)

func IsStandalone(sv *secretv1beta1.SecureValue) bool {
	return sv != nil && sv.GetAnnotations()[AnnoKeyLifecycle] == LifecycleStandalone
}

type DecryptSecureValue struct {
	Keeper     *string
	Ref        string
	ExternalID string
	Decrypters []string
}

var (
	ErrSecureValueNotFound            = errors.New("secure value not found")
	ErrSecureValueAlreadyExists       = errors.New("secure value already exists")
	ErrSecureValueConflict            = errors.New("secure value was modified concurrently")
	ErrReferenceWithSystemKeeper      = errors.New("tried to create secure value using reference with system keeper, references can only be used with 3rd party keepers")
	ErrSecureValueMissingSecretAndRef = errors.New("secure value spec doesn't have neither a secret or reference")
	ErrTooManyOwnerReferences         = errors.New("secure values can have at most one owner reference")
	ErrSecureValueNamespaceEmpty      = errors.New("namespace cannot be empty")
	ErrSecureValueNameEmpty           = errors.New("name cannot be empty")
	ErrStandaloneOwnerMismatch        = errors.New("standalone secure value is reserved for or pinned to another owner")
)

type ReadOpts struct {
	ForUpdate bool
}

// Minimal set of values that uniquely identifies a secure value
type SecureValueIdentifier struct {
	Namespace xkube.Namespace
	Name      string
	Version   int64
}

// SecureValueMetadataStorage is the interface for wiring and dependency injection.
type SecureValueMetadataStorage interface {
	Create(ctx context.Context, keeper string, sv *secretv1beta1.SecureValue, actorUID string) (*secretv1beta1.SecureValue, error)
	Read(ctx context.Context, namespace xkube.Namespace, name string, opts ReadOpts) (*secretv1beta1.SecureValue, error)
	List(ctx context.Context, namespace xkube.Namespace) ([]secretv1beta1.SecureValue, error)
	SetVersionToActive(ctx context.Context, namespace xkube.Namespace, name string, version int64, observedVersion int64) error
	SetVersionToInactive(ctx context.Context, namespace xkube.Namespace, name string, version int64) error
	SetExternalID(ctx context.Context, namespace xkube.Namespace, name string, version int64, externalID ExternalID) error
	Delete(ctx context.Context, input []SecureValueIdentifier) error
	SetInactiveAllFromGroup(ctx context.Context, namespace xkube.Namespace, apiGroup string) error
	LeaseInactiveSecureValues(ctx context.Context, maxBatchSize uint16) ([]secretv1beta1.SecureValue, error)
	IncGCAttemptCount(context.Context, []SecureValueIdentifier) (map[string]int, error)
}

type SecureValueService interface {
	Create(ctx context.Context, sv *secretv1beta1.SecureValue, actorUID string) (*secretv1beta1.SecureValue, error)
	Read(ctx context.Context, namespace xkube.Namespace, name string) (*secretv1beta1.SecureValue, error)
	List(ctx context.Context, namespace xkube.Namespace) (*secretv1beta1.SecureValueList, error)
	Update(ctx context.Context, newSecureValue *secretv1beta1.SecureValue, actorUID string) (*secretv1beta1.SecureValue, bool, error)
	Delete(ctx context.Context, namespace xkube.Namespace, name string) (*secretv1beta1.SecureValue, error)
	DeleteAllFromGroup(ctx context.Context, namespace xkube.Namespace, apiGroup string) error
	BindOwner(ctx context.Context, namespace xkube.Namespace, name string, owner metav1.OwnerReference, actorUID string) error
}

type SecureValueClient interface {
	Client(ctx context.Context, namespace string) (dynamic.ResourceInterface, error)
}
