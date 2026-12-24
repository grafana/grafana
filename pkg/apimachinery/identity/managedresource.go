package identity

// Manager-annotation authorization: whether a caller may write a resource that
// carries grafana.app/managedBy and friends.
//
// This lives here rather than in a package of its own because pkg/apimachinery is a
// separately versioned module that other workspace modules consume by published
// version, so a new package under it is not importable until that module is
// released. It is not in apimachinery/utils, which owns the annotations and the
// storage-independent rules about them, because answering this needs the caller's
// identity and so reaches github.com/grafana/authlib -- and utils is imported by
// nearly every resource conversion in the tree.

import (
	"errors"
	"fmt"
	"net/http"

	authtypes "github.com/grafana/authlib/types"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/apimachinery/internal/managerkinds"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

// ErrResourceIsManagedInRepository reports that a write targets a repo-managed
// resource. Unified storage re-routes such a write to the provisioning files
// endpoint; storage that cannot route it should turn this into a 403.
var ErrResourceIsManagedInRepository = errors.New("this resource is managed by a repository")

// CheckClassicFPAssignment blocks assigning classic-file-provisioning provenance. The
// manager annotations are server-derived and only the file provisioner may set them.
func CheckClassicFPAssignment(auth authtypes.AuthInfo, obj utils.GrafanaMetaAccessor) error {
	kind := utils.ParseManagerKindString(obj.GetAnnotation(utils.AnnoKeyManagerKind))
	if kind != utils.ManagerKindClassicFP { // nolint:staticcheck
		return nil
	}
	if IsServiceIdentityAuth(auth) {
		return nil // the file provisioner
	}
	if classicFPAssigner != nil && classicFPAssigner(auth) {
		return nil
	}
	return &apierrors.StatusError{ErrStatus: metav1.Status{
		Status:  metav1.StatusFailure,
		Code:    http.StatusForbidden,
		Reason:  metav1.StatusReasonForbidden,
		Message: "Can not set the classic-file-provisioning resource manager",
	}}
}

var classicFPAssigner func(authtypes.AuthInfo) bool

// RegisterClassicFPAssigner sets the caller that may assign classic-file-provisioning, for
// deployments where the token exchange replaces the service identity. It panics if nil or already
// set, and is not safe for concurrent use.
func RegisterClassicFPAssigner(mayAssign func(authtypes.AuthInfo) bool) {
	if mayAssign == nil {
		panic("RegisterClassicFPAssigner: the assigner is nil")
	}
	if classicFPAssigner != nil {
		panic("RegisterClassicFPAssigner: an assigner is already registered")
	}
	classicFPAssigner = mayAssign
}

// ManagerKindRegistration represents a manager kind that a build adds on top of the built-in ones.
type ManagerKindRegistration interface {
	Kind() utils.ManagerKind

	// CheckAssignment decides who may assign the kind.
	CheckAssignment(auth authtypes.AuthInfo, obj utils.GrafanaMetaAccessor) error

	// CheckTransition decides whether one update may move a resource from oldObj's manager kind
	// to newObj's. changed reports that it allows the move. An error refuses it and says why.
	// It is asked only when the kinds differ and exactly one of them is registered.
	CheckTransition(oldObj, newObj utils.GrafanaMetaAccessor) (changed bool, err error)
}

var managerKindRegistry = map[utils.ManagerKind]ManagerKindRegistration{}

// RegisterManagerKind registers a manager kind with the check that decides who may assign it.
// Call it from init: the registry is not safe for concurrent use. It panics if the kind is
// empty, built-in or already registered.
func RegisterManagerKind(registration ManagerKindRegistration) {
	kind := registration.Kind()

	if kind == utils.ManagerKindUnknown {
		panic("RegisterManagerKind: the kind is empty")
	}

	if utils.ParseManagerKindString(string(kind)) != utils.ManagerKindUnknown {
		panic(fmt.Sprintf("RegisterManagerKind: %q is already a known kind", kind))
	}

	managerkinds.Add(string(kind))
	managerKindRegistry[kind] = registration
}

// IsRegisteredManagerKind reports whether kind was added with RegisterManagerKind.
func IsRegisteredManagerKind(kind utils.ManagerKind) bool {
	_, ok := managerKindRegistry[kind]
	return ok
}

// CheckRegisteredKindAssignment runs the assignment check of the registered kind obj carries,
// which decides whether the caller is that kind's manager. It returns nil for any other kind.
func CheckRegisteredKindAssignment(auth authtypes.AuthInfo, obj utils.GrafanaMetaAccessor) error {
	kind := utils.ParseManagerKindString(obj.GetAnnotation(utils.AnnoKeyManagerKind))

	if registration, ok := managerKindRegistry[kind]; ok {
		return registration.CheckAssignment(auth, obj)
	}

	return nil
}

// checkTransition asks the registration when exactly one of the kinds is registered.
// A move between two registered or two non-registered kinds is refused.
func checkTransition(oldObj, newObj utils.GrafanaMetaAccessor, from, to utils.ManagerKind) (bool, error) {
	fromRegistration, fromRegistered := managerKindRegistry[from]
	toRegistration, toRegistered := managerKindRegistry[to]

	switch {
	case fromRegistered && !toRegistered:
		return fromRegistration.CheckTransition(oldObj, newObj)
	case toRegistered && !fromRegistered:
		return toRegistration.CheckTransition(oldObj, newObj)
	}

	return false, nil
}

func CheckManagerWriteAuthz(auth authtypes.AuthInfo, obj utils.GrafanaMetaAccessor) error {
	kind := obj.GetAnnotation(utils.AnnoKeyManagerKind)
	if kind == "" {
		return nil
	}

	switch utils.ParseManagerKindString(kind) {
	case utils.ManagerKindUnknown:
		return nil // not managed

	case utils.ManagerKindRepo:
		if IsProvisioningServiceIdentity(auth) {
			return nil // OK!
		}
		// This can fallback to writing the value with a provisioning client
		return ErrResourceIsManagedInRepository

	case utils.ManagerKindFileProvisioning,
		utils.ManagerKindPlugin,
		utils.ManagerKindClassicFP,                  // nolint:staticcheck
		utils.ManagerKindClassicAPI,                 // nolint:staticcheck
		utils.ManagerKindClassicConvertedPrometheus: // nolint:staticcheck
		// ?? what identity do we use for legacy internal requests?
		return nil // no error

	case utils.ManagerKindTerraform, utils.ManagerKindKubectl:
		manager, _ := obj.GetManagerProperties()
		if manager.AllowsEdits {
			return nil // no error anyone can do it
		}
		// TODO: check the kubectl+terraform resource
		return nil

	case utils.ManagerKindGrafana:
		// Used for global role management.
		return nil // Let the api admission hooks handle it
	}
	return nil
}

// CheckManagerOnDelete refuses deleting a managed resource the caller is not
// entitled to delete.
func CheckManagerOnDelete(auth authtypes.AuthInfo, obj utils.GrafanaMetaAccessor) error {
	return CheckManagerWriteAuthz(auth, obj)
}

// ApplyTakeoverByOnWrite sets the takeover annotation on obj. Pass nil for old on create.
// The server owns this annotation, so it never rejects a write. It ignores what a caller may not send.
// A client that rebuilds an object does not know the annotation. A missing key must not clear it.
func ApplyTakeoverByOnWrite(auth authtypes.AuthInfo, obj, old utils.GrafanaMetaAccessor) {
	value := ""
	if old != nil {
		value = old.GetAnnotation(utils.AnnoKeyTakeoverBy)
	}

	sent, present := obj.GetAnnotations()[utils.AnnoKeyTakeoverBy]
	switch {
	case IsProvisioningServiceIdentity(auth):
		value = sent
	case present && sent == "" && isAdmin(auth):
		value = ""
	}

	// A repository can take over a resource that another manager owns. The claim ends the mark.
	if manager, managed := obj.GetManagerProperties(); managed && manager.Kind == utils.ManagerKindRepo {
		value = ""
	}

	obj.SetAnnotation(utils.AnnoKeyTakeoverBy, value)
}

func isAdmin(auth authtypes.AuthInfo) bool {
	requester, ok := auth.(Requester)
	return ok && (requester.GetIsGrafanaAdmin() || requester.HasRole(authtypes.RoleAdmin))
}

// CheckManagerOnCreate refuses creating a resource with manager annotations the
// caller may not assign.
func CheckManagerOnCreate(auth authtypes.AuthInfo, obj utils.GrafanaMetaAccessor) error {
	if err := CheckClassicFPAssignment(auth, obj); err != nil {
		return err
	}

	if err := CheckRegisteredKindAssignment(auth, obj); err != nil {
		return err
	}

	return CheckManagerWriteAuthz(auth, obj)
}

// CheckManagerOnUpdate refuses a spec update that changes the manager in a way the
// annotations do not allow, or that the caller is not entitled to make. Adding,
// rewriting and removing a manager are each gated differently, so this needs both
// the proposed and the stored object.
func CheckManagerOnUpdate(auth authtypes.AuthInfo, obj, old utils.GrafanaMetaAccessor) error {
	managerNew, hasNew := obj.GetManagerProperties()
	managerOld, hasOld := old.GetManagerProperties()

	if !hasNew && !hasOld {
		return nil // neither old nor new are managed
	}

	// Removing a manager: the caller must be authorized for the *old* manager.
	if !hasNew && hasOld {
		if err := CheckManagerWriteAuthz(auth, old); err != nil {
			// Allow admins to release repo-managed resources. There is no
			// reconciliation loop that automatically releases orphaned
			// resources, so admins need the ability to detach manually.
			if errors.Is(err, ErrResourceIsManagedInRepository) {
				if requester, ok := auth.(Requester); ok &&
					(requester.GetIsGrafanaAdmin() || requester.HasRole(authtypes.RoleAdmin)) {
					return nil
				}
			}
			return &apierrors.StatusError{ErrStatus: metav1.Status{
				Status:  metav1.StatusFailure,
				Code:    http.StatusForbidden,
				Reason:  metav1.StatusReasonForbidden,
				Message: "Can not remove resource manager from resource",
			}}
		}
		return nil
	}

	transition := false
	if hasOld {
		changed, err := checkTransition(old, obj, managerOld.Kind, managerNew.Kind)
		if err != nil {
			return err
		}
		transition = changed
	}

	if !transition {
		if err := utils.CheckManagerPropertiesOnUpdate(managerOld, managerNew, hasOld, hasNew); err != nil {
			return err
		}
	}

	// Adding a manager or updating flags on the same owner. Gate only a *new* classic-FP
	// or registered-kind assignment: rewriting one that already carries it must keep working (allowUiUpdates).
	if !hasOld || managerOld.Kind != utils.ManagerKindClassicFP { // nolint:staticcheck
		if err := CheckClassicFPAssignment(auth, obj); err != nil {
			return err
		}
	}

	if !hasOld || transition {
		if err := CheckRegisteredKindAssignment(auth, obj); err != nil {
			return err
		}
	}

	return CheckManagerWriteAuthz(auth, obj)
}
