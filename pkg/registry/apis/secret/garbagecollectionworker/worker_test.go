package garbagecollectionworker_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"pgregory.net/rapid"

	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/testutils"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
	"github.com/grafana/grafana/pkg/storage/secret/encryption"
)

func TestExampleBased(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []func(*testutils.SetupConfig)
	}{
		{name: "sql", opts: nil},
		{name: "kv", opts: []func(*testutils.SetupConfig){testutils.WithKVStorage()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("when no secure values exist, there's no work to do", func(t *testing.T) {
				t.Parallel()
				sut := testutils.Setup(t, tc.opts...)
				ids, err := sut.GarbageCollectionWorker.CleanupInactiveSecureValues(t.Context())
				require.NoError(t, err)
				require.Empty(t, ids)
			})

			t.Run("inactive secure values are not deleted immediately because of the grace period", func(t *testing.T) {
				t.Parallel()
				sut := testutils.Setup(t, tc.opts...)

				sv1, err := sut.CreateSv(t.Context())
				require.NoError(t, err)

				_, err = sut.DeleteSv(t.Context(), sv1.Namespace, sv1.Name)
				require.NoError(t, err)

				// Try to fetch inactive secure values for deletion
				svs, err := sut.SecureValueMetadataStorage.LeaseInactiveSecureValues(t.Context(), 10)
				require.NoError(t, err)
				require.Empty(t, svs)
			})

			t.Run("secure values are fetched for deletion and deleted from keeper", func(t *testing.T) {
				sut := testutils.Setup(t, tc.opts...)

				sv, err := sut.CreateSv(t.Context())
				require.NoError(t, err)

				keeperCfg, err := sut.KeeperMetadataStorage.GetKeeperConfig(t.Context(), sv.Namespace, sv.Status.Keeper, contracts.ReadOpts{ForUpdate: false})
				require.NoError(t, err)

				keeper, err := sut.KeeperService.KeeperForConfig(keeperCfg)
				require.NoError(t, err)

				// Get the secret value once to make sure it's reachable
				exposedValue, err := keeper.Expose(t.Context(), keeperCfg, xkube.Namespace(sv.Namespace), sv.Name, sv.Status.Version)
				require.NoError(t, err)
				require.NotEmpty(t, exposedValue.DangerouslyExposeAndConsumeValue())

				_, err = sut.DeleteSv(t.Context(), sv.Namespace, sv.Name)
				require.NoError(t, err)

				// Advance time to wait for grace period
				sut.Clock.AdvanceBy(11 * time.Minute)

				svs, err := sut.GarbageCollectionWorker.CleanupInactiveSecureValues(t.Context())
				require.NoError(t, err)
				require.Equal(t, 1, len(svs))
				require.Equal(t, sv.UID, svs[0].UID)

				svs, err = sut.GarbageCollectionWorker.CleanupInactiveSecureValues(t.Context())
				require.NoError(t, err)
				require.Empty(t, svs)

				// Try to get the secreet value again to make sure it's been deleted from the keeper
				exposedValue, err = keeper.Expose(t.Context(), keeperCfg, xkube.Namespace(sv.Namespace), sv.Name, sv.Status.Version)
				require.ErrorIs(t, err, encryption.ErrEncryptedValueNotFound)
				require.Empty(t, exposedValue)
			})

			t.Run("cleaning up secure values is idempotent", func(t *testing.T) {
				t.Parallel()

				sut := testutils.Setup(t, tc.opts...)

				sv, err := sut.CreateSv(t.Context())
				require.NoError(t, err)

				_, err = sut.DeleteSv(t.Context(), sv.Namespace, sv.Name)
				require.NoError(t, err)

				// Clean up the same secure value twice and ensure it succeeds
				require.NoError(t, sut.GarbageCollectionWorker.Cleanup(t.Context(), sv))
				require.NoError(t, sut.GarbageCollectionWorker.Cleanup(t.Context(), sv))
			})

			t.Run("cleaning up secure values that use references", func(t *testing.T) {
				sut := testutils.Setup(t, tc.opts...)

				keeper, err := sut.CreateAWSKeeper(t.Context())
				require.NoError(t, err)

				require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(keeper.Namespace), keeper.Name))

				sv, err := sut.CreateSv(t.Context(), testutils.CreateSvWithSv(&secretv1beta1.SecureValue{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: keeper.Namespace,
						Name:      "sv1",
					},
					Spec: secretv1beta1.SecureValueSpec{
						Description: "desc1",
						Ref:         new("ref1"),
						Decrypters:  []string{"decrypter1"},
					},
				}))
				require.NoError(t, err)

				_, err = sut.DeleteSv(t.Context(), sv.Namespace, sv.Name)
				require.NoError(t, err)
				require.NoError(t, sut.GarbageCollectionWorker.Cleanup(t.Context(), sv))
			})

			t.Run("worker deletes secure value metadata after N failed attempts to clean it up", func(t *testing.T) {
				sut := testutils.Setup(t, append(slices.Clone(tc.opts), testutils.WithMutateCfg(func(cfg *testutils.SetupConfig) {
					cfg.SystemKeeperWrapperFunc = func(k contracts.Keeper) contracts.Keeper {
						return &fakeKeeper{inner: k}
					}
				}))...)

				sv1, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
					cfg.Sv.Name = "sv1"
				})
				require.NoError(t, err)
				sv2, err := sut.CreateSv(t.Context(), func(cfg *testutils.CreateSvConfig) {
					cfg.Sv.Name = "sv2"
				})
				require.NoError(t, err)

				_, err = sut.DeleteSv(t.Context(), sv1.Namespace, sv1.Name)
				require.NoError(t, err)

				for range sut.GarbageCollectionWorker.Cfg.SecretsManagement.GCWorkerMaxAttemptsPerSecureValue {
					// Advance time to wait for grace period
					sut.Clock.AdvanceBy(15 * time.Minute)

					_, _ = sut.GarbageCollectionWorker.CleanupInactiveSecureValues(t.Context())
				}

				// No more secure values to clean up
				svs, err := sut.GarbageCollectionWorker.CleanupInactiveSecureValues(t.Context())
				require.NoError(t, err)
				require.Empty(t, svs)

				// Ensure unrelated secure values have not been deleted
				sv2Read, err := sut.SecureValueService.Read(t.Context(), xkube.Namespace(sv2.Namespace), sv2.Name)
				require.NoError(t, err)
				require.Equal(t, sv2.Namespace, sv2Read.Namespace)
				require.Equal(t, sv2.Name, sv2Read.Name)
			})

			t.Run("gc does not delete in flight version", func(t *testing.T) {
				sut := testutils.Setup(t, tc.opts...)

				// Create and activate v1
				sv1, err := sut.CreateSv(t.Context())
				require.NoError(t, err)

				// Advance time to wait for grace period
				sut.Clock.AdvanceBy(15 * time.Minute)

				// Create from metadata storage directly to insert v2 as *inactive*
				// Here we do not call SetVersionToActive explicitly to simulate the in-flight window
				sv2, err := sut.SecureValueMetadataStorage.Create(t.Context(), sv1.Status.Keeper, &secretv1beta1.SecureValue{
					ObjectMeta: metav1.ObjectMeta{
						Name:      sv1.Name,
						Namespace: sv1.Namespace,
					},
					Spec: secretv1beta1.SecureValueSpec{
						Description: "v2",
						Value:       new(secretv1beta1.NewExposedSecureValue("new-value")),
						Decrypters:  []string{"decrypter1"},
					},
				}, "actor-uid")
				require.NoError(t, err)
				require.NotEqual(t, sv1.Status.Version, sv2.Status.Version)

				// Force the GC, nothing should have been cleaned, v1 is active and v2 is within the grace period
				// If we were relying on the `created` field to check for eligible secure values, v2 would get deleted here!
				cleaned, err := sut.GarbageCollectionWorker.CleanupInactiveSecureValues(t.Context())
				require.NoError(t, err)
				require.Empty(t, cleaned)

				// Activate v2 and read it
				err = sut.SecureValueMetadataStorage.SetVersionToActive(t.Context(), xkube.Namespace(sv2.Namespace), sv2.Name, sv2.Status.Version, sv1.Status.Version)
				require.NoError(t, err)

				read, err := sut.SecureValueService.Read(t.Context(), xkube.Namespace(sv2.Namespace), sv2.Name)
				require.NoError(t, err)
				require.Equal(t, sv2.Status.Version, read.Status.Version)

				// Force the GC again, this time we expect v1 to be cleaned since v2 was activated
				cleaned, err = sut.GarbageCollectionWorker.CleanupInactiveSecureValues(t.Context())
				require.NoError(t, err)
				require.Len(t, cleaned, 1)
				require.Equal(t, sv1.Status.Version, cleaned[0].Status.Version)
			})
		})
	}
}

type fakeKeeper struct{ inner contracts.Keeper }

func (k *fakeKeeper) Store(ctx context.Context, cfg secretv1beta1.KeeperConfig, namespace xkube.Namespace, name string, version int64, exposedValueOrRef string) (contracts.ExternalID, error) {
	return k.inner.Store(ctx, cfg, namespace, name, version, exposedValueOrRef)
}
func (k *fakeKeeper) Expose(ctx context.Context, cfg secretv1beta1.KeeperConfig, namespace xkube.Namespace, name string, version int64) (secretv1beta1.ExposedSecureValue, error) {
	return k.inner.Expose(ctx, cfg, namespace, name, version)
}
func (k *fakeKeeper) RetrieveReference(ctx context.Context, cfg secretv1beta1.KeeperConfig, namespace xkube.Namespace, ref string) (secretv1beta1.ExposedSecureValue, error) {
	return k.inner.RetrieveReference(ctx, cfg, namespace, ref)
}
func (k *fakeKeeper) Delete(ctx context.Context, cfg secretv1beta1.KeeperConfig, namespace xkube.Namespace, name string, version int64) error {
	return fmt.Errorf("Delete: fake error")
}

func TestProperty(t *testing.T) {
	for _, tc := range []struct {
		name       string
		opts       []func(*testutils.SetupConfig)
		kvBehavior bool
	}{
		{name: "sql", opts: nil},
		{name: "kv", opts: []func(*testutils.SetupConfig){testutils.WithKVStorage()}, kvBehavior: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := t

			rapid.Check(t, func(t *rapid.T) {
				sut := testutils.Setup(tt, tc.opts...)
				model := testutils.NewModelGsm(nil)
				model.RejectCreateOverActive = tc.kvBehavior

				t.Repeat(map[string]func(*rapid.T){
					"create": func(t *rapid.T) {
						var sv *secretv1beta1.SecureValue
						if rapid.Bool().Draw(t, "withRef") {
							sv = testutils.AnySecureValueWithRefGen.Draw(t, "sv")
						} else {
							sv = testutils.AnySecureValueGen.Draw(t, "sv")
						}

						svCopy := sv.DeepCopy()

						createdSv, err := sut.CreateSv(t.Context(), testutils.CreateSvWithSv(sv))
						if err == nil {
							svCopy.UID = createdSv.UID
						}
						_, modelErr := model.Create(sut.Clock.Now(), svCopy)
						require.ErrorIs(t, err, modelErr)
					},
					"createKeeper": func(t *rapid.T) {
						input := testutils.AnyKeeperGen.Draw(t, "keeper")
						modelKeeper, modelErr := model.CreateKeeper(input)
						keeper, err := sut.KeeperMetadataStorage.Create(t.Context(), input, "actor-uid")
						if err != nil || modelErr != nil {
							require.ErrorIs(t, err, modelErr)
							return
						}
						require.Equal(t, modelKeeper.Name, keeper.Name)
					},
					"setKeeperAsActive": func(t *rapid.T) {
						namespace := testutils.NamespaceGen.Draw(t, "namespace")
						var keeper string
						if rapid.Bool().Draw(t, "systemKeeper") {
							keeper = contracts.SystemKeeperName
						} else {
							keeper = testutils.KeeperNameGen.Draw(t, "keeper")
						}
						modelErr := model.SetKeeperAsActive(namespace, keeper)
						err := sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(namespace), keeper)
						if err != nil || modelErr != nil {
							require.ErrorIs(t, err, modelErr)
							return
						}
					},
					"delete": func(t *rapid.T) {
						if len(model.SecureValues) == 0 {
							return
						}

						i := rapid.IntRange(0, len(model.SecureValues)-1).Draw(t, "index")
						sv := model.SecureValues[i]
						_, modelErr := model.Delete(sv.Namespace, sv.Name)
						_, err := sut.DeleteSv(t.Context(), sv.Namespace, sv.Name)
						require.ErrorIs(t, err, modelErr)
					},
					"cleanup": func(t *rapid.T) {
						// Taken from secureValueMetadataStorage.acquireLeases
						minAge := 10 * time.Minute
						maxBatchSize := sut.GarbageCollectionWorker.Cfg.SecretsManagement.GCWorkerMaxBatchSize
						eligible := model.EligibleInactiveSecureValues(sut.Clock.Now(), minAge)
						deleted, err := sut.GarbageCollectionWorker.CleanupInactiveSecureValues(t.Context())
						require.NoError(t, err)

						require.Equal(t, min(len(eligible), int(maxBatchSize)), len(deleted), "model and impl deleted a different number of secure values")

						// When more secure values are eligible than fit in a batch, the backends may pick different ones
						// because they order them differently. Delete the model secure values matching the ones the impl deleted
						// so the model and the impl stay in sync.
						// The model and the impl generate uids and versions independently, so match namespaces and names.
						modelDeleted := make([]*testutils.ModelSecureValue, 0, len(deleted))
						for _, v := range deleted {
							i := slices.IndexFunc(eligible, func(m *testutils.ModelSecureValue) bool {
								return m.Namespace == v.Namespace && m.Name == v.Name
							})
							require.NotEqualf(t, -1, i, "impl deleted a secure value that is not eligible in the model: %s/%s", v.Namespace, v.Name)
							modelDeleted = append(modelDeleted, eligible[i])
							eligible = slices.Delete(eligible, i, i+1)
						}
						model.DeleteSecureValues(modelDeleted)
					},
					"advanceTime": func(t *rapid.T) {
						duration := time.Duration(rapid.IntRange(1, 60).Draw(t, "minutes")) * time.Minute
						sut.Clock.AdvanceBy(duration)
					},
				})
			})
		})
	}
}
