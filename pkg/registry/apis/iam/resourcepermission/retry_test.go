package resourcepermission

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/authlib/types"

	"github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/registry/apis/iam/legacy"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/sqlite"
)

// SQLite refuses a transaction's first write when another connection has
// written since the transaction read, without waiting for the busy timeout.
// Each case commits such a write in that window, once.
func TestWritesRetryWhenSQLiteIsBusy(t *testing.T) {
	if !db.IsTestDbSQLite() {
		t.Skip("only SQLite refuses these writes")
	}
	ns := types.NamespaceInfo{Value: "default", OrgID: 1}

	setup := func(t *testing.T) (*ResourcePermSqlBackend, *legacysql.LegacyDatabaseHelper, *conflictingWrite) {
		store := db.NewTestStore(t)
		setupTestRoles(t, store)
		conflict := &conflictingWrite{t: t, store: store}
		helper := &legacysql.LegacyDatabaseHelper{DB: store, Table: func(name string) string { return name }}
		backend := ProvideStorageBackend(func(context.Context) (*legacysql.LegacyDatabaseHelper, error) { return helper, nil }, NewMappersRegistry())
		backend.identityStore = NewFakeIdentityStore(t)
		return backend, helper, conflict
	}
	permission := func(folder string, permissions ...v0alpha1.ResourcePermissionspecPermission) *v0alpha1.ResourcePermission {
		return &v0alpha1.ResourcePermission{
			ObjectMeta: metav1.ObjectMeta{Name: "folder.grafana.app-folders-" + folder, Namespace: "default"},
			Spec: v0alpha1.ResourcePermissionSpec{
				Resource:    v0alpha1.ResourcePermissionspecResource{ApiGroup: "folder.grafana.app", Resource: "folders", Name: folder},
				Permissions: permissions,
			},
		}
	}
	editor := v0alpha1.ResourcePermissionspecPermission{Kind: v0alpha1.ResourcePermissionSpecPermissionKindBasicRole, Name: "Editor", Verb: "view"}

	t.Run("create", func(t *testing.T) {
		backend, helper, conflict := setup(t)
		desired := permission("newfold", editor)
		grn, err := splitResourceName(desired.Name)
		require.NoError(t, err)
		mapper, err := backend.getResourceMapper(grn.Group, grn.Resource)
		require.NoError(t, err)

		// The check for an existing permission names two tables before it reads,
		// so the third is named between that read and the first write.
		calls := 0
		helper.Table = func(name string) string {
			if calls++; calls == 3 {
				conflict.commit()
			}
			return name
		}
		_, err = backend.createResourcePermission(t.Context(), helper, ns, mapper, grn, desired)
		require.NoError(t, err)
		require.True(t, conflict.done)
		require.Equal(t, []string{"managed:builtins:editor:permissions folders:view"}, storedPermissions(t, helper, "folders:uid:newfold"))
	})

	t.Run("update", func(t *testing.T) {
		backend, helper, conflict := setup(t)
		desired := permission("fold1", editor)
		grn, err := splitResourceName(desired.Name)
		require.NoError(t, err)
		mapper, err := backend.getResourceMapper(grn.Group, grn.Resource)
		require.NoError(t, err)

		// The users to remove are looked up after the current permissions are read.
		backend.identityStore = &conflictingIdentityStore{IdentityStore: backend.identityStore, conflict: conflict}
		_, err = backend.updateResourcePermission(t.Context(), helper, ns, mapper, grn, desired)
		require.NoError(t, err)
		require.True(t, conflict.done)
		require.Equal(t, []string{"managed:builtins:editor:permissions folders:view"}, storedPermissions(t, helper, "folders:uid:fold1"))
	})
}

type conflictingWrite struct {
	t     *testing.T
	store db.DB
	done  bool
}

func (c *conflictingWrite) commit() {
	if c.done {
		return
	}
	c.done = true
	_, err := c.store.GetSqlxSession().Exec(context.Background(), "UPDATE role SET version = version + 1")
	require.NoError(c.t, err)
}

type conflictingIdentityStore struct {
	IdentityStore
	conflict *conflictingWrite
}

func (s *conflictingIdentityStore) GetUserInternalID(ctx context.Context, ns types.NamespaceInfo, query legacy.GetUserInternalIDQuery) (*legacy.GetUserInternalIDResult, error) {
	s.conflict.commit()
	return s.IdentityStore.GetUserInternalID(ctx, ns, query)
}

// storedPermissions lists who has which permission on scope in org 1.
func storedPermissions(t *testing.T, helper *legacysql.LegacyDatabaseHelper, scope string) []string {
	t.Helper()
	var stored []string
	require.NoError(t, helper.DB.GetSqlxSession().Select(t.Context(), &stored,
		"SELECT r.name || ' ' || p.action FROM permission p INNER JOIN role r ON r.id = p.role_id WHERE r.org_id = 1 AND p.scope = ? ORDER BY 1", scope))
	return stored
}

func TestRetryWhenBusy(t *testing.T) {
	backend := &ResourcePermSqlBackend{logger: log.NewNopLogger()}
	busy := fmt.Errorf("could not write: %w", sqlite.ErrTestBusy)

	t.Run("gives up with the last error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			attempts := 0
			err := backend.retryWhenBusy(t.Context(), func() error { attempts++; return busy })
			require.ErrorIs(t, err, sqlite.ErrTestBusy)
			require.Equal(t, sqliteBusyBackoff.MaxRetries, attempts)
		})
	})

	t.Run("does not retry other errors", func(t *testing.T) {
		attempts := 0
		failed := errors.New("failed")
		err := backend.retryWhenBusy(t.Context(), func() error { attempts++; return failed })
		require.ErrorIs(t, err, failed)
		require.Equal(t, 1, attempts)
	})

	t.Run("stops when the request is canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		attempts := 0
		err := backend.retryWhenBusy(ctx, func() error { attempts++; cancel(); return busy })
		require.ErrorIs(t, err, sqlite.ErrTestBusy)
		require.Equal(t, 1, attempts)
	})
}
