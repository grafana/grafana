package identity_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/authlib/authn"
	authtypes "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func managedBy(t *testing.T, manager utils.ManagerProperties) utils.GrafanaMetaAccessor {
	t.Helper()
	meta, err := utils.MetaAccessor(&unstructured.Unstructured{Object: map[string]any{}})
	require.NoError(t, err)
	meta.SetManagerProperties(manager)
	return meta
}

func unmanaged(t *testing.T) utils.GrafanaMetaAccessor {
	t.Helper()
	meta, err := utils.MetaAccessor(&unstructured.Unstructured{Object: map[string]any{}})
	require.NoError(t, err)
	return meta
}

type callers struct {
	user, service, provisioner, orgAdmin, serverAdmin authtypes.AuthInfo
}

func identities(t *testing.T) callers {
	t.Helper()
	_, provisioner, err := identity.WithProvisioningIdentity(t.Context(), "default")
	require.NoError(t, err)
	return callers{
		user:        &identity.StaticRequester{Type: authtypes.TypeUser, UserUID: "uuu"},
		service:     &identity.StaticRequester{Type: authtypes.TypeAccessPolicy, UserUID: "service"},
		provisioner: provisioner,
		orgAdmin:    &identity.StaticRequester{Type: authtypes.TypeUser, UserUID: "org-admin", OrgRole: authtypes.RoleAdmin},
		serverAdmin: &identity.StaticRequester{Type: authtypes.TypeUser, UserUID: "server-admin", IsGrafanaAdmin: true},
	}
}

const classicFPAssignerServiceIdentity = "test-classic-fp-assigner"

// A registration lasts for the whole test binary, so the tests share this one.
func init() {
	identity.RegisterClassicFPAssigner(func(auth authtypes.AuthInfo) bool {
		return auth != nil && slices.Equal(auth.GetExtra()[authn.ServiceIdentityKey], []string{classicFPAssignerServiceIdentity})
	})
}

func TestCheckWriteAuthz(t *testing.T) {
	who := identities(t)

	tests := []struct {
		name    string
		auth    authtypes.AuthInfo
		manager utils.ManagerProperties
		wantErr error
	}{
		{
			name:    "a who.user may not write a repo-managed resource",
			auth:    who.user,
			manager: utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"},
			wantErr: identity.ErrResourceIsManagedInRepository,
		},
		{
			name:    "the provisioning service may",
			auth:    who.provisioner,
			manager: utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"},
		},
		{
			name:    "a plain service identity is not the provisioning service",
			auth:    who.service,
			manager: utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"},
			wantErr: identity.ErrResourceIsManagedInRepository,
		},
		{
			name:    "classic file provisioning is not gated",
			auth:    who.user,
			manager: utils.ManagerProperties{Kind: utils.ManagerKindClassicFP}, //nolint:staticcheck
		},
		{
			name:    "plugin-managed is not gated",
			auth:    who.user,
			manager: utils.ManagerProperties{Kind: utils.ManagerKindPlugin, Identity: "some-plugin"},
		},
		{
			name:    "terraform without allowEdits is still not gated today",
			auth:    who.user,
			manager: utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "terraform-provider"},
		},
		{
			name:    "unmanaged",
			auth:    who.user,
			manager: utils.ManagerProperties{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := identity.CheckManagerWriteAuthz(tt.auth, managedBy(t, tt.manager))
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestCheckClassicFPAssignment(t *testing.T) {
	who := identities(t)
	classicFP := utils.ManagerProperties{Kind: utils.ManagerKindClassicFP} //nolint:staticcheck

	t.Run("only the file who.provisioner may assign it", func(t *testing.T) {
		require.True(t, apierrors.IsForbidden(identity.CheckClassicFPAssignment(who.user, managedBy(t, classicFP))))
		require.NoError(t, identity.CheckClassicFPAssignment(who.service, managedBy(t, classicFP)))
	})

	t.Run("a registered assigner may assign it", func(t *testing.T) {
		withClaim := func(typ authtypes.IdentityType, serviceIdentity string) authtypes.AuthInfo {
			return &identity.StaticRequester{
				Type:    typ,
				UserUID: "8042171d-6044-424f-962c-ded606c0670b",
				AccessTokenClaims: &authn.Claims[authn.AccessTokenClaims]{
					Rest: authn.AccessTokenClaims{ServiceIdentity: serviceIdentity},
				},
			}
		}

		require.NoError(t, identity.CheckClassicFPAssignment(withClaim(authtypes.TypeAccessPolicy, classicFPAssignerServiceIdentity), managedBy(t, classicFP)))
		require.True(t, apierrors.IsForbidden(identity.CheckClassicFPAssignment(withClaim(authtypes.TypeAccessPolicy, "another-service"), managedBy(t, classicFP))))
		require.True(t, apierrors.IsForbidden(identity.CheckClassicFPAssignment(withClaim(authtypes.TypeAccessPolicy, ""), managedBy(t, classicFP))))
	})

	t.Run("a second assigner or a nil one panics", func(t *testing.T) {
		require.Panics(t, func() { identity.RegisterClassicFPAssigner(func(authtypes.AuthInfo) bool { return true }) })
		require.Panics(t, func() { identity.RegisterClassicFPAssigner(nil) })
		require.True(t, apierrors.IsForbidden(identity.CheckClassicFPAssignment(who.user, managedBy(t, classicFP))))
	})

	t.Run("other kinds are not its business", func(t *testing.T) {
		require.NoError(t, identity.CheckClassicFPAssignment(who.user,
			managedBy(t, utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"})))
	})
}

func TestCheckOnUpdate(t *testing.T) {
	who := identities(t)
	repo := utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"}

	tests := []struct {
		name      string
		auth      authtypes.AuthInfo
		old       utils.GrafanaMetaAccessor
		proposed  utils.GrafanaMetaAccessor
		forbidden bool
	}{
		{
			name:     "neither side managed",
			auth:     who.user,
			old:      unmanaged(t),
			proposed: unmanaged(t),
		},
		{
			name:     "the who.provisioner rewriting its own resource",
			auth:     who.provisioner,
			old:      managedBy(t, repo),
			proposed: managedBy(t, repo),
		},
		{
			name:      "a who.user editing a repo-managed resource",
			auth:      who.user,
			old:       managedBy(t, repo),
			proposed:  managedBy(t, repo),
			forbidden: true,
		},
		{
			name:      "a who.user may not release it either",
			auth:      who.user,
			old:       managedBy(t, repo),
			proposed:  unmanaged(t),
			forbidden: true,
		},
		{
			name:     "an org admin may release it",
			auth:     who.orgAdmin,
			old:      managedBy(t, repo),
			proposed: unmanaged(t),
		},
		{
			name:     "a server admin may release it",
			auth:     who.serverAdmin,
			old:      managedBy(t, repo),
			proposed: unmanaged(t),
		},
		{
			name:      "the kind may not change",
			auth:      who.provisioner,
			old:       managedBy(t, repo),
			proposed:  managedBy(t, utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "my-repo"}),
			forbidden: true,
		},
		{
			name:     "adopting an unmanaged resource",
			auth:     who.provisioner,
			old:      unmanaged(t),
			proposed: managedBy(t, repo),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := identity.CheckManagerOnUpdate(tt.auth, tt.proposed, tt.old)
			if tt.forbidden {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestCheckOnCreateAndDelete(t *testing.T) {
	who := identities(t)
	repo := managedBy(t, utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"})

	require.ErrorIs(t, identity.CheckManagerOnCreate(who.user, repo), identity.ErrResourceIsManagedInRepository)
	require.ErrorIs(t, identity.CheckManagerOnDelete(who.user, repo), identity.ErrResourceIsManagedInRepository)
	require.NoError(t, identity.CheckManagerOnCreate(who.provisioner, repo))
	require.NoError(t, identity.CheckManagerOnDelete(who.provisioner, repo))

	// Create additionally gates the classic-file-provisioning assignment.
	classicFP := managedBy(t, utils.ManagerProperties{Kind: utils.ManagerKindClassicFP}) //nolint:staticcheck
	require.True(t, apierrors.IsForbidden(identity.CheckManagerOnCreate(who.user, classicFP)))
	require.NoError(t, identity.CheckManagerOnDelete(who.user, classicFP))
}

var (
	errMayNotAssign      = errors.New("may not assign")
	errRefusedTransition = errors.New("refused transition")
)

type transition struct{ from, to utils.ManagerKind }

type testManagerKind struct {
	kind        utils.ManagerKind
	mayAssign   func(authtypes.AuthInfo) bool
	transitions []transition
	refusals    []transition
}

func (k testManagerKind) Kind() utils.ManagerKind {
	return k.kind
}

func (k testManagerKind) CheckAssignment(auth authtypes.AuthInfo, _ utils.GrafanaMetaAccessor) error {
	if k.mayAssign(auth) {
		return nil
	}
	return errMayNotAssign
}

func (k testManagerKind) CheckTransition(oldObj, newObj utils.GrafanaMetaAccessor) (bool, error) {
	oldManager, _ := oldObj.GetManagerProperties()
	newManager, _ := newObj.GetManagerProperties()
	move := transition{oldManager.Kind, newManager.Kind}

	if slices.Contains(k.refusals, move) {
		return false, errRefusedTransition
	}

	return slices.Contains(k.transitions, move), nil
}

const (
	kindAssignedByProvisioner utils.ManagerKind = "test-assigned-by-provisioner"
	kindAssignedByNobody      utils.ManagerKind = "test-assigned-by-nobody"
	kindWithoutTakeover       utils.ManagerKind = "test-without-takeover"
	kindTakingOverItself      utils.ManagerKind = "test-taking-over-itself"
	kindTakingOverRegistered  utils.ManagerKind = "test-taking-over-registered"
	kindRefusingTakeover      utils.ManagerKind = "test-refusing-takeover"
)

// A registration lasts for the whole test binary and a second one panics, so the
// tests share these instead of registering their own.
func init() {
	identity.RegisterManagerKind(testManagerKind{
		kind:      kindAssignedByProvisioner,
		mayAssign: identity.IsProvisioningServiceIdentity,
		transitions: []transition{
			{utils.ManagerKindClassicFP, kindAssignedByProvisioner}, //nolint:staticcheck
			{kindAssignedByProvisioner, utils.ManagerKindClassicFP}, //nolint:staticcheck
			{kindAssignedByProvisioner, kindTakingOverRegistered},
		},
	})
	identity.RegisterManagerKind(testManagerKind{
		kind:      kindAssignedByNobody,
		mayAssign: func(authtypes.AuthInfo) bool { return false },
	})
	identity.RegisterManagerKind(testManagerKind{
		kind:      kindWithoutTakeover,
		mayAssign: identity.IsProvisioningServiceIdentity,
	})
	identity.RegisterManagerKind(testManagerKind{
		kind:        kindTakingOverItself,
		mayAssign:   identity.IsProvisioningServiceIdentity,
		transitions: []transition{{kindTakingOverItself, kindTakingOverItself}},
	})
	identity.RegisterManagerKind(testManagerKind{
		kind:        kindTakingOverRegistered,
		mayAssign:   identity.IsProvisioningServiceIdentity,
		transitions: []transition{{kindAssignedByProvisioner, kindTakingOverRegistered}},
	})
	identity.RegisterManagerKind(testManagerKind{
		kind:      kindRefusingTakeover,
		mayAssign: identity.IsProvisioningServiceIdentity,
		refusals:  []transition{{utils.ManagerKindClassicFP, kindRefusingTakeover}}, //nolint:staticcheck
	})
}

func TestRegisteredKindTakeover(t *testing.T) {
	who := identities(t)
	classicFP := func() utils.GrafanaMetaAccessor {
		return managedBy(t, utils.ManagerProperties{Kind: utils.ManagerKindClassicFP, Identity: "dashboards"}) //nolint:staticcheck
	}
	takenOver := func() utils.GrafanaMetaAccessor {
		return managedBy(t, utils.ManagerProperties{Kind: kindAssignedByProvisioner, Identity: "the-manager"})
	}
	forbidden := func(t *testing.T, err error, msg string) {
		t.Helper()
		require.True(t, apierrors.IsForbidden(err), "%s: %v", msg, err)
	}

	t.Run("the registered kind may take over the old kind when CheckTransition allows it", func(t *testing.T) {
		require.NoError(t, identity.CheckManagerOnUpdate(who.provisioner, takenOver(), classicFP()))
	})

	t.Run("the registered kind's CheckAssignment still decides who may take over the old kind", func(t *testing.T) {
		require.ErrorIs(t, identity.CheckManagerOnUpdate(who.user, takenOver(), classicFP()), errMayNotAssign, "user")
		require.ErrorIs(t, identity.CheckManagerOnUpdate(who.service, takenOver(), classicFP()), errMayNotAssign, "service")
	})

	t.Run("an unregistered kind may not take over the old kind", func(t *testing.T) {
		obj := managedBy(t, utils.ManagerProperties{Kind: "test-never-registered", Identity: "the-manager"})
		forbidden(t, identity.CheckManagerOnUpdate(who.provisioner, obj, classicFP()), "unregistered kind")
	})

	t.Run("a registered kind whose CheckTransition allows nothing may not take over the old kind", func(t *testing.T) {
		obj := managedBy(t, utils.ManagerProperties{Kind: kindWithoutTakeover, Identity: "the-manager"})
		forbidden(t, identity.CheckManagerOnUpdate(who.provisioner, obj, classicFP()), "kind without takeover")
	})

	t.Run("a registered kind whose CheckTransition returns an error refuses the takeover with that error", func(t *testing.T) {
		obj := managedBy(t, utils.ManagerProperties{Kind: kindRefusingTakeover, Identity: "the-manager"})
		require.ErrorIs(t, identity.CheckManagerOnUpdate(who.provisioner, obj, classicFP()), errRefusedTransition)
	})

	t.Run("the registered kind may not take over an old kind that CheckTransition does not allow", func(t *testing.T) {
		repo := managedBy(t, utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"})
		forbidden(t, identity.CheckManagerOnUpdate(who.provisioner, takenOver(), repo), "from repo")
		classicAPI := managedBy(t, utils.ManagerProperties{Kind: utils.ManagerKindClassicAPI}) //nolint:staticcheck
		forbidden(t, identity.CheckManagerOnUpdate(who.provisioner, takenOver(), classicAPI), "from classic-api-provisioning")
	})

	t.Run("the old kind may take back over from the registered kind when CheckTransition allows it", func(t *testing.T) {
		require.NoError(t, identity.CheckManagerOnUpdate(who.service, classicFP(), takenOver()), "service")
		require.NoError(t, identity.CheckManagerOnUpdate(who.provisioner, classicFP(), takenOver()), "provisioner")
	})

	t.Run("the old kind's assignment check decides who may take back over from the registered kind", func(t *testing.T) {
		forbidden(t, identity.CheckManagerOnUpdate(who.user, classicFP(), takenOver()), "user")
		forbidden(t, identity.CheckManagerOnUpdate(who.serverAdmin, classicFP(), takenOver()), "server admin")
	})

	t.Run("the old kind may not take back over from a registered kind whose CheckTransition does not allow it", func(t *testing.T) {
		obj := managedBy(t, utils.ManagerProperties{Kind: kindWithoutTakeover, Identity: "the-manager"})
		forbidden(t, identity.CheckManagerOnUpdate(who.service, classicFP(), obj), "kind without takeover")
	})

	t.Run("a registered kind may not take over another registered kind, even when both CheckTransition allow it", func(t *testing.T) {
		obj := managedBy(t, utils.ManagerProperties{Kind: kindTakingOverRegistered, Identity: "the-manager"})
		forbidden(t, identity.CheckManagerOnUpdate(who.provisioner, obj, takenOver()), "registered to registered")
	})

	t.Run("a registered kind whose CheckTransition allows its own kind still may not change the manager identity", func(t *testing.T) {
		old := managedBy(t, utils.ManagerProperties{Kind: kindTakingOverItself, Identity: "the-manager"})
		obj := managedBy(t, utils.ManagerProperties{Kind: kindTakingOverItself, Identity: "another-manager"})
		forbidden(t, identity.CheckManagerOnUpdate(who.provisioner, obj, old), "identity change")
		require.NoError(t, identity.CheckManagerOnUpdate(who.user, old, old), "a user's update")
	})

	t.Run("after the takeover, updates follow the usual rules for the registered kind", func(t *testing.T) {
		require.NoError(t, identity.CheckManagerOnUpdate(who.user, takenOver(), takenOver()), "update")
		forbidden(t, identity.CheckManagerOnUpdate(who.provisioner,
			managedBy(t, utils.ManagerProperties{Kind: kindAssignedByProvisioner, Identity: "another-manager"}), takenOver()),
			"the identity may not change")
	})
}

func TestRegisteredManagerKind(t *testing.T) {
	who := identities(t)
	anyone := func(authtypes.AuthInfo) bool { return true }
	repo := managedBy(t, utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"})

	t.Run("its check decides who may assign it", func(t *testing.T) {
		withIdentity := func() utils.GrafanaMetaAccessor {
			return managedBy(t, utils.ManagerProperties{Kind: kindAssignedByProvisioner, Identity: "the-manager"})
		}
		withoutIdentity := func() utils.GrafanaMetaAccessor {
			return managedBy(t, utils.ManagerProperties{Kind: kindAssignedByProvisioner})
		}

		require.ErrorIs(t, identity.CheckManagerOnCreate(who.user, withIdentity()), errMayNotAssign, "create")
		require.ErrorIs(t, identity.CheckManagerOnCreate(who.user, withoutIdentity()), errMayNotAssign, "create without a manager identity")
		require.NoError(t, identity.CheckManagerOnCreate(who.provisioner, withIdentity()), "create")

		require.ErrorIs(t, identity.CheckManagerOnUpdate(who.user, withIdentity(), unmanaged(t)), errMayNotAssign, "adopt")
		require.NoError(t, identity.CheckManagerOnUpdate(who.provisioner, withIdentity(), unmanaged(t)), "adopt")
		require.True(t, apierrors.IsForbidden(identity.CheckManagerOnUpdate(who.provisioner, withIdentity(), repo)),
			"the kind may not change from another manager")

		require.NoError(t, identity.CheckManagerOnUpdate(who.user, withIdentity(), withIdentity()), "update")
		require.True(t, apierrors.IsForbidden(identity.CheckManagerOnUpdate(who.provisioner,
			managedBy(t, utils.ManagerProperties{Kind: kindAssignedByProvisioner, Identity: "another-manager"}), withIdentity())),
			"the identity may not change")

		require.NoError(t, identity.CheckManagerOnUpdate(who.user, unmanaged(t), withIdentity()), "release")
		require.NoError(t, identity.CheckManagerOnUpdate(who.user, withoutIdentity(), withIdentity()), "dropping the identity releases it")
		require.NoError(t, identity.CheckManagerOnDelete(who.user, withIdentity()), "delete")
	})

	t.Run("an update adding it without an identity leaves the resource unmanaged, as for the built-in kinds", func(t *testing.T) {
		obj := managedBy(t, utils.ManagerProperties{Kind: kindAssignedByProvisioner})
		_, managed := obj.GetManagerProperties()
		require.False(t, managed)
		require.NoError(t, identity.CheckManagerOnUpdate(who.user, obj, unmanaged(t)))
	})

	t.Run("each kind has its own check, which leaves other kinds alone", func(t *testing.T) {
		require.ErrorIs(t, identity.CheckManagerOnCreate(who.provisioner,
			managedBy(t, utils.ManagerProperties{Kind: kindAssignedByNobody, Identity: "the-manager"})), errMayNotAssign)
		require.NoError(t, identity.CheckManagerOnCreate(who.provisioner, repo))
		require.NoError(t, identity.CheckManagerOnCreate(who.user, unmanaged(t)))
	})

	t.Run("only a registered kind counts as registered", func(t *testing.T) {
		require.True(t, identity.IsRegisteredManagerKind(kindAssignedByProvisioner))
		require.False(t, identity.IsRegisteredManagerKind(utils.ManagerKindRepo))
		require.False(t, identity.IsRegisteredManagerKind(utils.ManagerKindClassicFP)) //nolint:staticcheck
		require.False(t, identity.IsRegisteredManagerKind("test-never-registered"))
	})

	t.Run("a kind nobody registered is not managed", func(t *testing.T) {
		obj := managedBy(t, utils.ManagerProperties{Kind: "test-never-registered", Identity: "the-manager"})
		require.NoError(t, identity.CheckManagerOnCreate(who.user, obj))
	})

	t.Run("a second registration panics and keeps the first", func(t *testing.T) {
		require.Panics(t, func() {
			identity.RegisterManagerKind(testManagerKind{
				kind:      kindAssignedByProvisioner,
				mayAssign: anyone,
			})
		})
		obj := managedBy(t, utils.ManagerProperties{Kind: kindAssignedByProvisioner, Identity: "the-manager"})
		require.ErrorIs(t, identity.CheckManagerOnCreate(who.user, obj), errMayNotAssign)
	})

	t.Run("built-in kinds are refused", func(t *testing.T) {
		require.Panics(t, func() {
			identity.RegisterManagerKind(testManagerKind{
				kind:      utils.ManagerKindRepo,
				mayAssign: anyone,
			})
		})
		require.ErrorIs(t, identity.CheckManagerOnCreate(who.user, repo), identity.ErrResourceIsManagedInRepository)
	})

	t.Run("an empty kind is refused", func(t *testing.T) {
		require.Panics(t, func() {
			identity.RegisterManagerKind(testManagerKind{mayAssign: anyone})
		})
	})
}

func takeoverBy(t *testing.T, value string) utils.GrafanaMetaAccessor {
	t.Helper()
	meta := unmanaged(t)
	if value != "" {
		meta.SetAnnotation(utils.AnnoKeyTakeoverBy, value)
	}
	return meta
}

func clearedTakeoverBy(t *testing.T) utils.GrafanaMetaAccessor {
	t.Helper()
	meta := unmanaged(t)
	meta.SetAnnotations(map[string]string{utils.AnnoKeyTakeoverBy: ""})
	return meta
}

func TestApplyTakeoverByOnWrite(t *testing.T) {
	who := identities(t)
	repo := utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"}

	managedWithTakeover := func(t *testing.T) utils.GrafanaMetaAccessor {
		t.Helper()
		meta := takeoverBy(t, "repo:a")
		meta.SetManagerProperties(repo)
		return meta
	}
	kubectlManaged := func(t *testing.T) utils.GrafanaMetaAccessor {
		t.Helper()
		return managedBy(t, utils.ManagerProperties{Kind: utils.ManagerKindKubectl, Identity: "kubectl-user"})
	}
	kubectlWithTakeover := func(t *testing.T) utils.GrafanaMetaAccessor {
		t.Helper()
		meta := kubectlManaged(t)
		meta.SetAnnotation(utils.AnnoKeyTakeoverBy, "repo:a")
		return meta
	}

	tests := []struct {
		name     string
		auth     authtypes.AuthInfo
		old      func(t *testing.T) utils.GrafanaMetaAccessor
		proposed func(t *testing.T) utils.GrafanaMetaAccessor
		expected string
	}{
		{name: "create: the provisioner sets it", auth: who.provisioner, proposed: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, expected: "repo:a"},
		{name: "create: a user is ignored", auth: who.user, proposed: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, expected: ""},
		{name: "create: an admin is ignored", auth: who.orgAdmin, proposed: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, expected: ""},
		{name: "create: a repository-managed object loses it", auth: who.provisioner, proposed: managedWithTakeover, expected: ""},
		{name: "create: a kubectl-managed object keeps it", auth: who.provisioner, proposed: kubectlWithTakeover, expected: "repo:a"},

		{name: "update: the provisioner sets it", auth: who.provisioner, old: unmanaged, proposed: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, expected: "repo:a"},
		{name: "update: the provisioner changes it", auth: who.provisioner, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:b") }, expected: "repo:b"},
		{name: "update: the provisioner leaves it out", auth: who.provisioner, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: unmanaged, expected: ""},
		{name: "update: the provisioner sends an empty value", auth: who.provisioner, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: clearedTakeoverBy, expected: ""},
		{name: "update: a claim drops it", auth: who.provisioner, old: kubectlWithTakeover, proposed: managedWithTakeover, expected: ""},
		{name: "update: the provisioner marks a kubectl-managed object", auth: who.provisioner, old: kubectlManaged, proposed: kubectlWithTakeover, expected: "repo:a"},
		{name: "update: a user keeps the mark on a kubectl-managed object", auth: who.user, old: kubectlWithTakeover, proposed: kubectlManaged, expected: "repo:a"},

		{name: "update: an admin clears it with an empty value", auth: who.orgAdmin, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: clearedTakeoverBy, expected: ""},
		{name: "update: a server admin clears it with an empty value", auth: who.serverAdmin, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: clearedTakeoverBy, expected: ""},
		{name: "update: an admin leaves it out", auth: who.orgAdmin, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: unmanaged, expected: "repo:a"},
		{name: "update: an admin changes it", auth: who.orgAdmin, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:b") }, expected: "repo:a"},
		{name: "update: an admin sets it", auth: who.orgAdmin, old: unmanaged, proposed: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, expected: ""},

		{name: "update: a user leaves it out", auth: who.user, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: unmanaged, expected: "repo:a"},
		{name: "update: a user sends an empty value", auth: who.user, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: clearedTakeoverBy, expected: "repo:a"},
		{name: "update: a user changes it", auth: who.user, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:b") }, expected: "repo:a"},
		{name: "update: a user sets it", auth: who.user, old: unmanaged, proposed: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, expected: ""},
		{name: "update: a service leaves it out", auth: who.service, old: func(t *testing.T) utils.GrafanaMetaAccessor { return takeoverBy(t, "repo:a") }, proposed: unmanaged, expected: "repo:a"},
		{name: "update: nothing stored", auth: who.user, old: unmanaged, proposed: unmanaged, expected: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var old utils.GrafanaMetaAccessor
			if tt.old != nil {
				old = tt.old(t)
			}
			proposed := tt.proposed(t)

			identity.ApplyTakeoverByOnWrite(tt.auth, proposed, old)

			require.Equal(t, tt.expected, proposed.GetAnnotation(utils.AnnoKeyTakeoverBy))
			_, present := proposed.GetAnnotations()[utils.AnnoKeyTakeoverBy]
			require.Equal(t, tt.expected != "", present, "an empty annotation must not be stored")
		})
	}
}
