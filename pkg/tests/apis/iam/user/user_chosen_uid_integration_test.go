package user

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationUserCallerSpecifiedUID(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	helper := newTestEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				"users.iam.grafana.app": {DualWriterMode: rest.Mode0},
			}
		},
		FeatureFlags: []string{
			featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
			featuremgmt.FlagKubernetesUsersApi,
		},
	})

	ctx := t.Context()
	namespace := helper.Org1.Admin.Identity.Namespace
	userClient := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User:      helper.Org1.Admin,
		Namespace: namespace,
		GVR:       gvrUsers,
	})

	t.Run("stores a caller-specified uid", func(t *testing.T) {
		const name = "chosenuid1"

		created, err := userClient.Create(ctx, userObject(namespace, name), metav1.CreateOptions{})
		require.NoError(t, err)
		require.Equal(t, name, created.GetName())
		t.Cleanup(func() {
			_ = userClient.Delete(context.WithoutCancel(t.Context()), name, metav1.DeleteOptions{})
		})

		fetched, err := userClient.Get(ctx, name, metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, name, fetched.GetName())

		row := userUIDRow(t, helper, name)
		require.Equal(t, name, row.UID)
		require.NotEqual(t, int64(1), row.ID)
	})

	t.Run("rejects a numeric name", func(t *testing.T) {
		for _, name := range []string{"1", "01"} {
			t.Run(name, func(t *testing.T) {
				_, err := userClient.Create(ctx, userObject(namespace, name), metav1.CreateOptions{})
				require.Error(t, err)
				var statusErr *errors.StatusError
				require.ErrorAs(t, err, &statusErr)
				require.Equal(t, int32(400), statusErr.ErrStatus.Code)
				require.Contains(t, statusErr.ErrStatus.Message, "name must not be a number")

				require.False(t, userUIDExists(t, helper, name))
			})
		}
	})
}

func userObject(namespace, name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "iam.grafana.app/v0alpha1",
		"kind":       "User",
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
		},
		"spec": map[string]any{
			"email": name + "@example.com",
			"login": "chosen-uid-" + name,
			"title": "Chosen UID " + name,
			"role":  "None",
		},
	}}
}

type storedUserUID struct {
	ID  int64  `xorm:"id"`
	UID string `xorm:"uid"`
}

func userUIDRow(t *testing.T, helper *testEnvironment, uid string) storedUserUID {
	t.Helper()
	var row storedUserUID
	var found bool
	err := helper.DB.WithDbSession(t.Context(), func(sess *db.Session) error {
		var err error
		found, err = sess.Table("user").Where("uid = ?", uid).Get(&row)
		return err
	})
	require.NoError(t, err)
	require.True(t, found)
	return row
}

func userUIDExists(t *testing.T, helper *testEnvironment, uid string) bool {
	t.Helper()
	var found bool
	err := helper.DB.WithDbSession(t.Context(), func(sess *db.Session) error {
		var err error
		found, err = sess.Table("user").Where("uid = ?", uid).Exist()
		return err
	})
	require.NoError(t, err)
	return found
}
