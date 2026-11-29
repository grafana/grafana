package service_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/testutils"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
)

func TestCrud(t *testing.T) {
	t.Parallel()

	t.Run("creating a secure value creates new versions", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv1, err := sut.CreateSv(t.Context())
		require.NoError(t, err)

		// Create the same secure value twice
		input := sv1.DeepCopy()
		input.Spec.Description = "d2"
		input.Spec.Value = new(secretv1beta1.NewExposedSecureValue("v2"))

		sv2, err := sut.CreateSv(t.Context(), testutils.CreateSvWithSv(input))
		require.NoError(t, err)
		require.True(t, sv2.Status.Version > sv1.Status.Version)

		// Read the secure value
		sv, err := sut.SecureValueService.Read(t.Context(), xkube.Namespace(sv2.Namespace), sv2.Name)
		require.NoError(t, err)

		// It should be the latest version
		require.Equal(t, sv2.Namespace, sv.Namespace)
		require.Equal(t, sv2.Name, sv.Name)
		require.Equal(t, "d2", sv.Spec.Description)
		require.Equal(t, sv2.Status.Version, sv.Status.Version)
	})

	t.Run("updating a secure value creates new versions", func(t *testing.T) {
		t.Parallel()

		sut := testutils.Setup(t)

		// Create a secure value
		sv1, err := sut.CreateSv(t.Context())
		require.NoError(t, err)

		ns := sv1.Namespace
		name := sv1.Name

		// Update the secure value
		input := sv1.DeepCopy()
		input.Spec.Description = "d2"
		input.Spec.Value = new(secretv1beta1.NewExposedSecureValue("v3"))
		sv2, err := sut.UpdateSv(t.Context(), input)
		require.NoError(t, err)

		// Read the secure value
		sv3, err := sut.SecureValueService.Read(t.Context(), xkube.Namespace(ns), name)
		require.NoError(t, err)

		// Nothing has changed except for the updated field.
		require.Equal(t, ns, sv2.Namespace)
		require.Equal(t, name, sv2.Name)
		require.True(t, sv2.Status.Version > sv1.Status.Version)
		require.Equal(t, "d2", sv2.Spec.Description)

		require.Equal(t, ns, sv3.Namespace)
		require.Equal(t, name, sv3.Name)
		require.Equal(t, sv2.Status.Version, sv3.Status.Version)
		require.Equal(t, "d2", sv3.Spec.Description)
	})

	t.Run("deleting secure values", func(t *testing.T) {
		t.Parallel()

		sut := testutils.Setup(t)

		sv1, err := sut.CreateSv(t.Context())
		require.NoError(t, err)

		sv2, err := sut.DeleteSv(t.Context(), sv1.Namespace, sv1.Name)
		require.NoError(t, err)

		require.Equal(t, sv1.Namespace, sv2.Namespace)
		require.Equal(t, sv1.Name, sv2.Name)

		_, err = sut.SecureValueMetadataStorage.Read(t.Context(), xkube.Namespace(sv1.Namespace), sv1.Name, contracts.ReadOpts{})
		require.ErrorIs(t, err, contracts.ErrSecureValueNotFound)
	})

	t.Run("secret can be referenced only when the active keeper is a 3rd party keeper", func(t *testing.T) {
		t.Parallel()

		sut := testutils.Setup(t)

		ref := "path-to-secret"
		sv := &secretv1beta1.SecureValue{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sv1",
				Namespace: "ns1",
			},
			Spec: secretv1beta1.SecureValueSpec{
				Description: "desc1",
				Ref:         &ref,
				Decrypters:  []string{"decrypter1"},
			},
			Status: secretv1beta1.SecureValueStatus{},
		}

		// Creating a secure value using ref with the system keeper
		createdSv, err := sut.CreateSv(t.Context(), testutils.CreateSvWithSv(sv))
		require.NotNil(t, err)
		require.Nil(t, createdSv)
		require.Contains(t, err.Error(), "tried to create secure value using reference with system keeper, references can only be used with 3rd party keepers")

		// Create a 3rd party keeper
		keeper := &secretv1beta1.Keeper{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "k1",
				Namespace: "ns1",
			},
			Spec: secretv1beta1.KeeperSpec{
				Description: "desc",
				Aws: &secretv1beta1.KeeperAWSConfig{
					Region: "us-east-1",
					AssumeRole: &secretv1beta1.KeeperAWSAssumeRole{
						AssumeRoleArn: "arn",
						ExternalID:    "id",
					},
				},
			},
		}

		// Create a 3rd party keeper
		_, err = sut.KeeperMetadataStorage.Create(t.Context(), keeper, "actor-uid")
		require.NoError(t, err)

		// Set the new keeper as active
		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(keeper.Namespace), keeper.Name))

		// Create a secure value using a ref
		createdSv, err = sut.CreateSv(t.Context(), testutils.CreateSvWithSv(sv))
		require.NoError(t, err)
		require.Equal(t, keeper.Name, createdSv.Status.Keeper)
	})

	t.Run("creating secure value with reference", func(t *testing.T) {
		t.Parallel()

		sut := testutils.Setup(t)

		// Create a keeper because references cannot be used with the system keeper
		keeper, err := sut.KeeperMetadataStorage.Create(t.Context(), &secretv1beta1.Keeper{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "ns",
				Name:      "k1",
			},
			Spec: secretv1beta1.KeeperSpec{
				Aws: &secretv1beta1.KeeperAWSConfig{},
			},
		}, "actor-uid")
		require.NoError(t, err)

		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(keeper.Namespace), keeper.Name))

		sv, err := sut.CreateSv(t.Context())
		require.NoError(t, err)
		require.NotNil(t, sv)
	})

	t.Run("inline secure values always use the system keeper, even when a 3rd party keeper is active", func(t *testing.T) {
		t.Parallel()

		sut := testutils.Setup(t)

		ns := "ns1"

		// Create a 3rd party keeper and set it as active in the namespace.
		keeper, err := sut.KeeperMetadataStorage.Create(t.Context(), &secretv1beta1.Keeper{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      "k1",
			},
			Spec: secretv1beta1.KeeperSpec{
				Aws: &secretv1beta1.KeeperAWSConfig{},
			},
		}, "actor-uid")
		require.NoError(t, err)
		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(keeper.Namespace), keeper.Name))

		// If not inline, it will use the active keeper.
		notInlineSv, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
			cfg.Sv.Name = "not-inline"
			cfg.Sv.Namespace = ns
		})
		require.NoError(t, err)
		require.Equal(t, keeper.Name, notInlineSv.Status.Keeper)

		// An inline secure value (one with OwnerReferences) must use the `system` keeper.
		owner := common.ObjectReference{
			APIGroup:   "prometheus.datasource.grafana.app",
			APIVersion: "v0alpha1",
			Kind:       "DataSource",
			Name:       "test-ds",
			Namespace:  ns,
		}
		inlineSv, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
			cfg.Sv.Name = "inline"
			cfg.Sv.Namespace = ns
			cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
		})
		require.NoError(t, err)
		require.Equal(t, contracts.SystemKeeperName, inlineSv.Status.Keeper)
	})

	t.Run("delete all from group", func(t *testing.T) {
		t.Parallel()

		sut := testutils.Setup(t)

		apiGroup := "prometheus.datasource.grafana.app"
		ns := "ns1"

		owner := common.ObjectReference{
			APIGroup:   apiGroup,
			APIVersion: "v0alpha1",
			Kind:       "DataSource",
			Name:       "test-ds",
			Namespace:  ns,
		}

		// Create 2 owned secure values from the same API group
		owned1, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
			cfg.Sv.Name = "owned-1"
			cfg.Sv.Namespace = ns
			cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
		})
		require.NoError(t, err)
		require.NotNil(t, owned1)

		owned2, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
			cfg.Sv.Name = "owned-2"
			cfg.Sv.Namespace = ns
			cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
		})
		require.NoError(t, err)
		require.NotNil(t, owned2)

		// Create 1 shared secure value in the same ns (no owner)
		shared, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
			cfg.Sv.Name = "shared"
			cfg.Sv.Namespace = ns
		})
		require.NoError(t, err)
		require.NotNil(t, shared)

		// Delete all from group
		err = sut.SecureValueService.DeleteAllFromGroup(t.Context(), xkube.Namespace(ns), apiGroup)
		require.NoError(t, err)

		// Owned ones should be (soft) deleted
		list, err := sut.SecureValueMetadataStorage.List(t.Context(), xkube.Namespace(ns))
		require.NoError(t, err)

		names := make([]string, 0, len(list))
		for _, sv := range list {
			names = append(names, sv.Name)
		}

		require.NotContains(t, names, owned1.Name)
		require.NotContains(t, names, owned2.Name)
		require.Contains(t, names, shared.Name)
	})

	t.Run("reading with an empty namespace", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv, err := sut.SecureValueService.Read(t.Context(), "", "sv1")
		require.ErrorIs(t, err, contracts.ErrSecureValueNamespaceEmpty)
		require.Nil(t, sv)
	})

	t.Run("reading with an empty name", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv, err := sut.SecureValueService.Read(t.Context(), "ns1", "")
		require.ErrorIs(t, err, contracts.ErrSecureValueNameEmpty)
		require.Nil(t, sv)
	})

	t.Run("listing with an empty namespace", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		svList, err := sut.SecureValueService.List(t.Context(), "")
		require.ErrorIs(t, err, contracts.ErrSecureValueNamespaceEmpty)
		require.Nil(t, svList)
	})

	t.Run("deleting with an empty namespace", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv, err := sut.SecureValueService.Delete(t.Context(), "", "sv1")
		require.ErrorIs(t, err, contracts.ErrSecureValueNamespaceEmpty)
		require.Nil(t, sv)
	})

	t.Run("deleting with an empty name", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv, err := sut.SecureValueService.Delete(t.Context(), "ns1", "")
		require.ErrorIs(t, err, contracts.ErrSecureValueNameEmpty)
		require.Nil(t, sv)
	})
}

func TestUpdateOwnerReferences(t *testing.T) {
	t.Parallel()

	namespace := "ns1"
	owner := common.ObjectReference{
		APIGroup:   "prometheus.datasource.grafana.app",
		APIVersion: "v0alpha1",
		Kind:       "DataSource",
		Name:       "test-ds",
		Namespace:  namespace,
	}

	t.Run("update without owner references on either side does not require AccessPolicy identity", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv1, err := sut.CreateSv(t.Context())
		require.NoError(t, err)
		require.Empty(t, sv1.OwnerReferences)

		input := sv1.DeepCopy()
		input.Spec.Description = "updated"

		sv2, err := sut.UpdateSv(t.Context(), input)
		require.NoError(t, err)
		require.Equal(t, "updated", sv2.Spec.Description)
	})

	t.Run("update keeping the same owner reference does not require AccessPolicy identity", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv1, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
			cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
		})
		require.NoError(t, err)
		require.Len(t, sv1.OwnerReferences, 1)

		input := sv1.DeepCopy()
		input.Spec.Description = "updated"

		sv2, err := sut.UpdateSv(t.Context(), input)
		require.NoError(t, err)
		require.Equal(t, "updated", sv2.Spec.Description)
		require.Len(t, sv2.OwnerReferences, 1)
	})

	t.Run("adding an owner reference", func(t *testing.T) {
		t.Parallel()

		t.Run("applied for AccessPolicy identity", func(t *testing.T) {
			t.Parallel()
			sut := testutils.Setup(t)

			sv1, err := sut.CreateSv(t.Context())
			require.NoError(t, err)
			require.Empty(t, sv1.OwnerReferences)

			input := sv1.DeepCopy()
			input.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}

			ctx := testutils.CreateServiceAuthContext(t.Context(), "service-identity", namespace, nil)
			sv2, err := sut.UpdateSv(ctx, input)
			require.NoError(t, err)
			require.Len(t, sv2.OwnerReferences, 1)
			require.Equal(t, owner.Name, sv2.OwnerReferences[0].Name)
		})

		t.Run("ignored for any other identity, owner references stay empty", func(t *testing.T) {
			t.Parallel()
			sut := testutils.Setup(t)

			sv1, err := sut.CreateSv(t.Context())
			require.NoError(t, err)
			require.Empty(t, sv1.OwnerReferences)

			input := sv1.DeepCopy()
			input.Spec.Description = "updated"
			input.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}

			ctx := testutils.CreateUserAuthContext(t.Context(), namespace, nil)
			sv2, err := sut.UpdateSv(ctx, input)
			require.NoError(t, err)
			require.Empty(t, sv2.OwnerReferences)
			// Other fields are still updated.
			require.Equal(t, "updated", sv2.Spec.Description)
		})
	})

	t.Run("removing an owner reference", func(t *testing.T) {
		t.Parallel()

		t.Run("applied for AccessPolicy identity", func(t *testing.T) {
			t.Parallel()
			sut := testutils.Setup(t)

			sv1, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
				cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
			})
			require.NoError(t, err)
			require.Len(t, sv1.OwnerReferences, 1)

			input := sv1.DeepCopy()
			input.OwnerReferences = nil

			ctx := testutils.CreateServiceAuthContext(t.Context(), "service-identity", namespace, nil)
			sv2, err := sut.UpdateSv(ctx, input)
			require.NoError(t, err)
			require.Empty(t, sv2.OwnerReferences)
		})

		t.Run("ignored for any other identity, owner references are preserved", func(t *testing.T) {
			t.Parallel()
			sut := testutils.Setup(t)

			sv1, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
				cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
			})
			require.NoError(t, err)
			require.Len(t, sv1.OwnerReferences, 1)

			input := sv1.DeepCopy()
			input.Spec.Description = "updated"
			input.OwnerReferences = nil

			ctx := testutils.CreateUserAuthContext(t.Context(), namespace, nil)
			sv2, err := sut.UpdateSv(ctx, input)
			require.NoError(t, err)
			require.Len(t, sv2.OwnerReferences, 1)
			require.Equal(t, owner.Name, sv2.OwnerReferences[0].Name)
			require.Equal(t, "updated", sv2.Spec.Description)
		})
	})

	t.Run("changing an owner reference", func(t *testing.T) {
		t.Parallel()

		differentOwner := common.ObjectReference{
			APIGroup:   "prometheus.datasource.grafana.app",
			APIVersion: "v0alpha1",
			Kind:       "DataSource",
			Name:       "other-ds",
			Namespace:  namespace,
		}

		t.Run("applied for AccessPolicy identity", func(t *testing.T) {
			t.Parallel()
			sut := testutils.Setup(t)

			sv1, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
				cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
			})
			require.NoError(t, err)
			require.Len(t, sv1.OwnerReferences, 1)

			input := sv1.DeepCopy()
			input.OwnerReferences = []metav1.OwnerReference{differentOwner.ToOwnerReference()}

			ctx := testutils.CreateServiceAuthContext(t.Context(), "service-identity", namespace, nil)
			sv2, err := sut.UpdateSv(ctx, input)
			require.NoError(t, err)
			require.Len(t, sv2.OwnerReferences, 1)
			require.Equal(t, differentOwner.Name, sv2.OwnerReferences[0].Name)
		})

		t.Run("ignored for any other identity, owner references are preserved", func(t *testing.T) {
			t.Parallel()
			sut := testutils.Setup(t)

			sv1, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
				cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
			})
			require.NoError(t, err)

			input := sv1.DeepCopy()
			input.OwnerReferences = []metav1.OwnerReference{differentOwner.ToOwnerReference()}

			ctx := testutils.CreateUserAuthContext(t.Context(), namespace, nil)
			sv2, err := sut.UpdateSv(ctx, input)
			require.NoError(t, err)
			require.Len(t, sv2.OwnerReferences, 1)
			require.Equal(t, owner.Name, sv2.OwnerReferences[0].Name)
		})

		t.Run("ignored when auth info is missing, owner references are preserved", func(t *testing.T) {
			t.Parallel()
			sut := testutils.Setup(t)

			sv1, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
				cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
			})
			require.NoError(t, err)

			input := sv1.DeepCopy()
			input.OwnerReferences = []metav1.OwnerReference{differentOwner.ToOwnerReference()}

			sv2, err := sut.UpdateSv(t.Context(), input)
			require.NoError(t, err)
			require.Len(t, sv2.OwnerReferences, 1)
			require.Equal(t, owner.Name, sv2.OwnerReferences[0].Name)
		})
	})
}

func Test_SetAsActive(t *testing.T) {
	t.Parallel()

	t.Run("setting the system keeper as the active keeper", func(t *testing.T) {
		t.Parallel()

		sut := testutils.Setup(t)

		namespace := "ns"

		// Create a new keeper
		keeper, err := sut.KeeperMetadataStorage.Create(t.Context(), &secretv1beta1.Keeper{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "ns",
				Name:      "k1",
			},
			Spec: secretv1beta1.KeeperSpec{
				Description: "description",
				Aws:         &secretv1beta1.KeeperAWSConfig{},
			},
		}, "actor-uid")
		require.NoError(t, err)

		// Set the new keeper as active
		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(keeper.Namespace), keeper.Name))
		keeperName, _, err := sut.KeeperMetadataStorage.GetActiveKeeperConfig(t.Context(), namespace)
		require.NoError(t, err)
		require.Equal(t, keeper.Name, keeperName)

		// Set the system keeper as active
		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(namespace), contracts.SystemKeeperName))
		keeperName, _, err = sut.KeeperMetadataStorage.GetActiveKeeperConfig(t.Context(), namespace)
		require.NoError(t, err)
		require.Equal(t, contracts.SystemKeeperName, keeperName)
	})

	t.Run("each namespace can have one active keeper", func(t *testing.T) {
		t.Parallel()

		sut := testutils.Setup(t)

		k1, err := sut.CreateKeeper(t.Context(), func(ckc *testutils.CreateKeeperConfig) {
			ckc.Keeper.Namespace = "ns1"
			ckc.Keeper.Name = "k1"
		})
		require.NoError(t, err)
		k2, err := sut.CreateKeeper(t.Context(), func(ckc *testutils.CreateKeeperConfig) {
			ckc.Keeper.Namespace = "ns2"
			ckc.Keeper.Name = "k2"
		})
		require.NoError(t, err)

		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(k1.Namespace), k1.Name))
		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(k2.Namespace), k2.Name))

		keeperName, _, err := sut.KeeperMetadataStorage.GetActiveKeeperConfig(t.Context(), k1.Namespace)
		require.NoError(t, err)
		require.Equal(t, k1.Name, keeperName)

		keeperName, _, err = sut.KeeperMetadataStorage.GetActiveKeeperConfig(t.Context(), k2.Namespace)
		require.NoError(t, err)
		require.Equal(t, k2.Name, keeperName)
	})
}

func TestStandaloneSecureValues(t *testing.T) {
	t.Parallel()

	ns := "ns1"
	owner := common.ObjectReference{
		APIGroup:   "provisioning.grafana.app",
		APIVersion: "v0alpha1",
		Kind:       "Repository",
		Name:       "platform-dashboards",
		Namespace:  ns,
		UID:        "repo-uid-1",
	}
	standalone := func(cfg *testutils.CreateSvConfig) {
		cfg.Sv.Namespace = ns
		cfg.Sv.Annotations = map[string]string{contracts.AnnoKeyLifecycle: contracts.LifecycleStandalone}
		cfg.Sv.OwnerReferences = []metav1.OwnerReference{owner.ToOwnerReference()}
	}

	t.Run("pins the owner uid and uses the active keeper", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		keeper, err := sut.KeeperMetadataStorage.Create(t.Context(), &secretv1beta1.Keeper{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "k1"},
			Spec:       secretv1beta1.KeeperSpec{Aws: &secretv1beta1.KeeperAWSConfig{}},
		}, "actor-uid")
		require.NoError(t, err)
		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(ns), keeper.Name))

		sv, err := sut.CreateSv(t.Context(), standalone)
		require.NoError(t, err)
		require.Equal(t, keeper.Name, sv.Status.Keeper)
		require.Equal(t, string(owner.UID), sv.Annotations[contracts.AnnoKeyOwnerUID])
	})

	t.Run("an owner without uid only reserves it", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv, err := sut.CreateSv(t.Context(), standalone, func(cfg *testutils.CreateSvConfig) {
			cfg.Sv.OwnerReferences[0].UID = ""
		})
		require.NoError(t, err)
		require.NotContains(t, sv.Annotations, contracts.AnnoKeyOwnerUID)
	})

	t.Run("users can re-point the owner to an instance or a reservation", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv1, err := sut.CreateSv(t.Context(), standalone)
		require.NoError(t, err)
		ctx := testutils.CreateUserAuthContext(t.Context(), ns, nil)

		echoed := sv1.DeepCopy()
		echoed.OwnerReferences[0].UID = ""
		echoed.Annotations[contracts.AnnoKeyOwnerUID] = "tampered"
		sv2, err := sut.UpdateSv(ctx, echoed)
		require.NoError(t, err)
		require.Equal(t, owner.Name, sv2.OwnerReferences[0].Name)
		require.Equal(t, string(owner.UID), sv2.Annotations[contracts.AnnoKeyOwnerUID], "echoing the stored owner keeps its pin")

		withUID := sv2.DeepCopy()
		withUID.OwnerReferences = []metav1.OwnerReference{{APIVersion: "provisioning.grafana.app/v0alpha1", Kind: "Repository", Name: "other", UID: "repo-uid-2"}}
		sv3, err := sut.UpdateSv(ctx, withUID)
		require.NoError(t, err)
		require.Equal(t, "other", sv3.OwnerReferences[0].Name)
		require.Equal(t, "repo-uid-2", sv3.Annotations[contracts.AnnoKeyOwnerUID])

		reserved := sv3.DeepCopy()
		reserved.OwnerReferences = []metav1.OwnerReference{{APIVersion: "provisioning.grafana.app/v0alpha1", Kind: "Repository", Name: "not-created-yet"}}
		sv4, err := sut.UpdateSv(ctx, reserved)
		require.NoError(t, err)
		require.Equal(t, "not-created-yet", sv4.OwnerReferences[0].Name)
		require.NotContains(t, sv4.Annotations, contracts.AnnoKeyOwnerUID)
	})

	t.Run("binding pins a reservation once", func(t *testing.T) {
		t.Parallel()
		sut := testutils.Setup(t)

		sv, err := sut.CreateSv(t.Context(), standalone, func(cfg *testutils.CreateSvConfig) {
			cfg.Sv.OwnerReferences[0].UID = ""
		})
		require.NoError(t, err)

		stored := owner.ToOwnerReference()
		require.NoError(t, sut.SecureValueService.BindOwner(t.Context(), xkube.Namespace(ns), sv.Name, stored, "actor-uid"))
		bound, err := sut.SecureValueService.Read(t.Context(), xkube.Namespace(ns), sv.Name)
		require.NoError(t, err)
		require.Equal(t, string(owner.UID), bound.Annotations[contracts.AnnoKeyOwnerUID])

		require.NoError(t, sut.SecureValueService.BindOwner(t.Context(), xkube.Namespace(ns), sv.Name, stored, "actor-uid"), "binding again is a no-op")

		recreated := stored
		recreated.UID = "repo-uid-2"
		require.ErrorIs(t, sut.SecureValueService.BindOwner(t.Context(), xkube.Namespace(ns), sv.Name, recreated, "actor-uid"), contracts.ErrStandaloneOwnerMismatch)

		other := stored
		other.Name = "other"
		require.ErrorIs(t, sut.SecureValueService.BindOwner(t.Context(), xkube.Namespace(ns), sv.Name, other, "actor-uid"), contracts.ErrStandaloneOwnerMismatch)
	})
}
