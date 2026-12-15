package userimpl

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	claims "github.com/grafana/authlib/types"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardpreferences/dashboardpreferencestest"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/org/orgtest"
	"github.com/grafana/grafana/pkg/services/serviceaccounts"
	"github.com/grafana/grafana/pkg/services/team/teamtest"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/usertest"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestUserService(t *testing.T) {
	userStore := newUserStoreFake()
	orgService := orgtest.NewOrgServiceFake()
	userService := LegacyService{
		store:        userStore,
		orgService:   orgService,
		cacheService: localcache.ProvideService(),
		teamService:  &teamtest.FakeService{},
		tracer:       tracing.InitializeTracerForTest(),
		sql:          legacysql.NewDatabaseProvider(db.InitTestDB(t)), //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	}
	userService.cfg = setting.NewCfg()

	t.Run("create user", func(t *testing.T) {
		_, err := userService.Create(t.Context(), &user.CreateUserCommand{
			Email: "email",
			Login: "login",
			Name:  "name",
		})
		require.NoError(t, err)
	})

	t.Run("create user should fail when username and email are empty", func(t *testing.T) {
		_, err := userService.Create(t.Context(), &user.CreateUserCommand{
			Email: "",
			Login: "",
			Name:  "name",
		})

		require.ErrorIs(t, err, user.ErrEmptyUsernameAndEmail)
	})

	t.Run("get user by ID", func(t *testing.T) {
		userService.cfg = setting.NewCfg()
		userStore.ExpectedUser = &user.User{ID: 1, Email: "email", Login: "login", Name: "name"}
		u, err := userService.GetByID(t.Context(), &user.GetUserByIDQuery{ID: 1})
		require.NoError(t, err)
		require.Equal(t, "login", u.Login)
		require.Equal(t, "name", u.Name)
		require.Equal(t, "email", u.Email)
		require.False(t, u.IsProvisioned)
	})

	t.Run("delete user store returns error", func(t *testing.T) {
		userStore.ExpectedDeleteUserError = user.ErrUserNotFound
		t.Cleanup(func() {
			userStore.ExpectedDeleteUserError = nil
		})
		err := userService.Delete(t.Context(), &user.DeleteUserCommand{UserID: 1})
		require.Error(t, err, user.ErrUserNotFound)
	})

	t.Run("delete user successfully", func(t *testing.T) {
		err := userService.Delete(t.Context(), &user.DeleteUserCommand{UserID: 1})
		require.NoError(t, err)
	})

	t.Run("delete user store returns error", func(t *testing.T) {
		userStore.ExpectedDeleteUserError = user.ErrUserNotFound
		t.Cleanup(func() {
			userStore.ExpectedDeleteUserError = nil
		})
		err := userService.Delete(t.Context(), &user.DeleteUserCommand{UserID: 1})
		require.Error(t, err, user.ErrUserNotFound)
	})

	t.Run("delete user successfully", func(t *testing.T) {
		err := userService.Delete(t.Context(), &user.DeleteUserCommand{UserID: 1})
		require.NoError(t, err)
	})

	t.Run("GetByID - email conflict", func(t *testing.T) {
		userStore.ExpectedError = errors.New("email conflict")
		query := user.GetUserByIDQuery{}
		_, err := userService.GetByID(t.Context(), &query)
		require.Error(t, err)
	})

	t.Run("Testing DB - return list users based on their is_disabled flag", func(t *testing.T) {
		userStore := newUserStoreFake()
		orgService := orgtest.NewOrgServiceFake()
		userService := LegacyService{
			store:        userStore,
			orgService:   orgService,
			cacheService: localcache.ProvideService(),
			teamService:  teamtest.NewFakeService(),
			tracer:       tracing.InitializeTracerForTest(),
		}
		usr := &user.SignedInUser{
			OrgID:       1,
			Permissions: map[int64]map[string][]string{1: {"users:read": {"global.users:*"}}},
		}

		usr2 := &user.SignedInUser{
			OrgID:       0,
			Permissions: map[int64]map[string][]string{1: {"users:read": {"global.users:*"}}},
		}

		query1 := &user.GetSignedInUserQuery{OrgID: 1, UserID: 1}
		userStore.ExpectedSignedInUser = usr
		orgService.ExpectedUserOrgDTO = []*org.UserOrgDTO{{OrgID: 0}, {OrgID: 1}}
		result, err := userService.GetSignedInUser(t.Context(), query1)
		require.Nil(t, err)
		require.NotNil(t, result)
		assert.Equal(t, query1.OrgID, result.OrgID)
		userStore.ExpectedSignedInUser = usr2
		query2 := &user.GetSignedInUserQuery{OrgID: 0, UserID: 1}
		result2, err := userService.GetSignedInUser(t.Context(), query2)
		require.Nil(t, err)
		require.NotNil(t, result2)
		assert.Equal(t, query2.OrgID, result2.OrgID)
	})

	t.Run("SignedInUserQuery with a different org", func(t *testing.T) {
		query := user.GetSignedInUserQuery{UserID: 2}
		userStore.ExpectedSignedInUser = &user.SignedInUser{
			OrgID:   1,
			Email:   "ac2@test.com",
			Name:    "ac2 name",
			Login:   "ac2",
			OrgName: "ac1@test.com",
		}
		userStore.ExpectedError = nil
		queryResult, err := userService.GetSignedInUser(t.Context(), &query)

		require.NoError(t, err)
		require.EqualValues(t, queryResult.OrgID, 1)
		require.Equal(t, queryResult.Email, "ac2@test.com")
		require.Equal(t, queryResult.Name, "ac2 name")
		require.Equal(t, queryResult.Login, "ac2")
		require.Equal(t, queryResult.OrgName, "ac1@test.com")
	})
}

func TestCreatePropagatesLoginConflictErrors(t *testing.T) {
	expectedErr := errors.New("database unavailable")
	service := LegacyService{
		store:      &FakeUserStore{ExpectedError: expectedErr},
		orgService: orgtest.NewOrgServiceFake(),
		cfg:        setting.NewCfg(),
		tracer:     tracing.InitializeTracerForTest(),
	}

	_, err := service.Create(t.Context(), &user.CreateUserCommand{
		Email: "user@example.com",
		Login: "user",
	})
	require.ErrorIs(t, err, expectedErr)
}

func TestCreateServiceAccountPropagatesLoginConflictErrors(t *testing.T) {
	expectedErr := errors.New("database unavailable")
	service := LegacyService{
		store:  &FakeUserStore{ExpectedError: expectedErr},
		tracer: tracing.InitializeTracerForTest(),
	}

	_, err := service.CreateServiceAccount(t.Context(), &user.CreateUserCommand{Login: "service-account"})
	require.ErrorIs(t, err, expectedErr)
}

func TestCreateServiceAccountPropagatesInsertErrors(t *testing.T) {
	expectedErr := errors.New("database unavailable")
	service := LegacyService{
		store:  &FakeUserStore{ExpectedInsertError: expectedErr},
		tracer: tracing.InitializeTracerForTest(),
	}

	_, err := service.CreateServiceAccount(t.Context(), &user.CreateUserCommand{Login: "service-account"})
	require.ErrorIs(t, err, expectedErr)
}

func TestCreateServiceAccountReturnsAlreadyExistsOnInsertConflict(t *testing.T) {
	service := LegacyService{
		store:  &FakeUserStore{ExpectedInsertError: user.ErrUserAlreadyExists},
		tracer: tracing.InitializeTracerForTest(),
	}

	_, err := service.CreateServiceAccount(t.Context(), &user.CreateUserCommand{Login: "service-account"})
	require.ErrorIs(t, err, serviceaccounts.ErrServiceAccountAlreadyExists)
}

func TestService_Update(t *testing.T) {
	setup := func(opts ...func(svc *LegacyService)) *LegacyService {
		service := &LegacyService{
			store:  &FakeUserStore{},
			tracer: tracing.InitializeTracerForTest(),
		}
		for _, o := range opts {
			o(service)
		}
		return service
	}

	t.Run("should return error if old password does not match stored password", func(t *testing.T) {
		service := setup(func(svc *LegacyService) {
			stored, err := user.Password("test").Hash("salt")
			require.NoError(t, err)

			svc.store = &FakeUserStore{ExpectedUser: &user.User{Password: stored, Salt: "salt"}}
		})

		err := service.Update(t.Context(), &user.UpdateUserCommand{
			OldPassword: passwordPtr("test123"),
		})
		assert.ErrorIs(t, err, user.ErrPasswordMissmatch)
	})

	t.Run("should return error new password is not valid", func(t *testing.T) {
		service := setup(func(svc *LegacyService) {
			stored, err := user.Password("test").Hash("salt")
			require.NoError(t, err)
			svc.cfg = setting.NewCfg()
			svc.store = &FakeUserStore{ExpectedUser: &user.User{Password: stored, Salt: "salt"}}
		})

		err := service.Update(t.Context(), &user.UpdateUserCommand{
			OldPassword: passwordPtr("test"),
			Password:    passwordPtr("asd"),
		})
		require.ErrorIs(t, err, user.ErrPasswordTooShort)
	})

	t.Run("should return error if new password matches current password", func(t *testing.T) {
		service := setup(func(svc *LegacyService) {
			stored, err := user.Password("test").Hash("salt")
			require.NoError(t, err)
			svc.cfg = setting.NewCfg()
			svc.store = &FakeUserStore{ExpectedUser: &user.User{Password: stored, Salt: "salt"}}
		})

		err := service.Update(t.Context(), &user.UpdateUserCommand{
			OldPassword: passwordPtr("test"),
			Password:    passwordPtr("test"),
		})
		require.ErrorIs(t, err, user.ErrNewPasswordSameAsOld)
	})

	t.Run("should return error if new password matches stored password without old password", func(t *testing.T) {
		service := setup(func(svc *LegacyService) {
			stored, err := user.Password("test").Hash("salt")
			require.NoError(t, err)
			svc.cfg = setting.NewCfg()
			svc.store = &FakeUserStore{ExpectedUser: &user.User{Password: stored, Salt: "salt"}}
		})

		err := service.Update(t.Context(), &user.UpdateUserCommand{
			Password: passwordPtr("test"),
		})
		require.ErrorIs(t, err, user.ErrNewPasswordSameAsOld)
	})

	t.Run("should update password when new password differs from current", func(t *testing.T) {
		service := setup(func(svc *LegacyService) {
			stored, err := user.Password("test").Hash("salt")
			require.NoError(t, err)
			svc.cfg = setting.NewCfg()
			svc.store = &FakeUserStore{ExpectedUser: &user.User{Password: stored, Salt: "salt"}}
		})

		err := service.Update(t.Context(), &user.UpdateUserCommand{
			OldPassword: passwordPtr("test"),
			Password:    passwordPtr("newpassword"),
		})
		require.NoError(t, err)
	})

	t.Run("Can set using org", func(t *testing.T) {
		orgID := int64(1)
		service := setup(func(svc *LegacyService) {
			svc.orgService = &orgtest.FakeOrgService{ExpectedUserOrgDTO: []*org.UserOrgDTO{{OrgID: orgID}}}
		})
		err := service.Update(t.Context(), &user.UpdateUserCommand{UserID: 2, OrgID: &orgID})
		require.NoError(t, err)
	})

	t.Run("Cannot set using org when user is not member of it", func(t *testing.T) {
		orgID := int64(1)
		service := setup(func(svc *LegacyService) {
			svc.orgService = &orgtest.FakeOrgService{ExpectedUserOrgDTO: []*org.UserOrgDTO{{OrgID: 2}}}
		})
		err := service.Update(t.Context(), &user.UpdateUserCommand{UserID: 2, OrgID: &orgID})
		require.Error(t, err)
	})
}

func TestUpdateLastSeenAt(t *testing.T) {
	userStore := newUserStoreFake()
	orgService := orgtest.NewOrgServiceFake()
	userService := LegacyService{
		store:        userStore,
		orgService:   orgService,
		cacheService: localcache.ProvideService(),
		teamService:  &teamtest.FakeService{},
		tracer:       tracing.InitializeTracerForTest(),
	}
	userService.cfg = setting.NewCfg()
	userService.cfg.UserLastSeenUpdateInterval = 5 * time.Minute

	t.Run("update last seen at", func(t *testing.T) {
		userStore.ExpectedSignedInUser = &user.SignedInUser{UserID: 1, OrgID: 1, Email: "email", Login: "login", Name: "name", LastSeenAt: time.Now().Add(-20 * time.Minute)}
		err := userService.UpdateLastSeenAt(t.Context(), &user.UpdateUserLastSeenAtCommand{UserID: 1, OrgID: 1})
		require.NoError(t, err)
	})

	userService.cacheService.Flush()

	t.Run("do not update last seen at", func(t *testing.T) {
		userStore.ExpectedSignedInUser = &user.SignedInUser{UserID: 1, OrgID: 1, Email: "email", Login: "login", Name: "name", LastSeenAt: time.Now().Add(-1 * time.Minute)}
		err := userService.UpdateLastSeenAt(t.Context(), &user.UpdateUserLastSeenAtCommand{UserID: 1, OrgID: 1})
		require.ErrorIs(t, err, user.ErrLastSeenUpToDate, err)
	})
}

func TestMetrics(t *testing.T) {
	userStore := newUserStoreFake()
	orgService := orgtest.NewOrgServiceFake()

	userService := LegacyService{
		store:        userStore,
		orgService:   orgService,
		cacheService: localcache.ProvideService(),
		teamService:  &teamtest.FakeService{},
		tracer:       tracing.InitializeTracerForTest(),
	}

	t.Run("update user with role None", func(t *testing.T) {
		userStore.ExpectedCountUserAccountsWithEmptyRoles = int64(1)

		userService.cfg = setting.NewCfg()
		userService.cfg.BasicAuthStrongPasswordPolicy = true

		stats := userService.GetUsageStats(t.Context())
		assert.NotEmpty(t, stats)

		assert.Len(t, stats, 2, stats)
		assert.Equal(t, int64(1), stats["stats.user.role_none.count"])
		assert.Equal(t, 1, stats["stats.password_policy.count"])
	})
}

func TestService_NoLegacyFallback(t *testing.T) {
	enableK8sUsersRedirect(t)

	k8sErr := errors.New("k8s boom")
	legacyUser := &user.User{ID: 1, Login: "from-legacy"}

	t.Run("GetByID", func(t *testing.T) {
		t.Run("k8s hit is returned without consulting legacy", func(t *testing.T) {
			s := newWrapperServiceForTest(
				&usertest.FakeUserService{ExpectedUser: &user.User{ID: 2, Login: "from-k8s"}},
				&usertest.FakeUserService{ExpectedUser: legacyUser},
			)
			got, err := s.GetByID(t.Context(), &user.GetUserByIDQuery{ID: 5})
			require.NoError(t, err)
			require.Equal(t, "from-k8s", got.Login)
		})

		t.Run("k8s error is surfaced, no fallback to legacy", func(t *testing.T) {
			s := newWrapperServiceForTest(
				&usertest.FakeUserService{ExpectedError: k8sErr},
				&usertest.FakeUserService{ExpectedUser: legacyUser},
			)
			got, err := s.GetByID(t.Context(), &user.GetUserByIDQuery{ID: 5})
			require.ErrorIs(t, err, k8sErr)
			require.Nil(t, got)
		})
	})

	t.Run("GetByUID", func(t *testing.T) {
		t.Run("k8s hit is returned without consulting legacy", func(t *testing.T) {
			s := newWrapperServiceForTest(
				&usertest.FakeUserService{ExpectedUser: &user.User{ID: 2, Login: "from-k8s"}},
				&usertest.FakeUserService{ExpectedUser: legacyUser},
			)
			got, err := s.GetByUID(t.Context(), &user.GetUserByUIDQuery{UID: "uid"})
			require.NoError(t, err)
			require.Equal(t, "from-k8s", got.Login)
		})

		t.Run("k8s error is surfaced, no fallback to legacy", func(t *testing.T) {
			s := newWrapperServiceForTest(
				&usertest.FakeUserService{ExpectedError: k8sErr},
				&usertest.FakeUserService{ExpectedUser: legacyUser},
			)
			got, err := s.GetByUID(t.Context(), &user.GetUserByUIDQuery{UID: "uid"})
			require.ErrorIs(t, err, k8sErr)
			require.Nil(t, got)
		})
	})
}

func TestService_NoFallback_ServiceIdentityWithoutReqContext(t *testing.T) {
	noReqCtx := identity.WithServiceIdentityContext(t.Context(), 1)

	t.Run("fallback disabled: k8s is used and its error is surfaced, not swallowed by legacy", func(t *testing.T) {
		enableK8sUsersRedirectNoFallback(t)

		k8sErr := errors.New("k8s error")
		s := newWrapperServiceForTest(
			&usertest.FakeUserService{ExpectedError: k8sErr},
			&usertest.FakeUserService{ExpectedUser: &user.User{ID: 1, Login: "from-legacy"}},
		)

		got, err := s.GetByID(noReqCtx, &user.GetUserByIDQuery{ID: 5})
		require.ErrorIs(t, err, k8sErr)
		require.Nil(t, got)
	})

	t.Run("fallback enabled (default): legacy is used, k8s is never consulted", func(t *testing.T) {
		enableK8sUsersRedirect(t)

		legacyUser := &user.User{ID: 1, Login: "from-legacy"}
		s := newWrapperServiceForTest(
			&usertest.FakeUserService{ExpectedError: errors.New("k8s should not be called")},
			&usertest.FakeUserService{ExpectedUser: legacyUser},
		)

		got, err := s.GetByID(noReqCtx, &user.GetUserByIDQuery{ID: 5})
		require.NoError(t, err)
		require.Equal(t, "from-legacy", got.Login)
	})
}

func TestService_GetSignedInUser_FallbackOnlyOnNotFound(t *testing.T) {
	enableK8sUsersRedirect(t)

	legacyUser := &user.SignedInUser{UserID: 1, Login: "from-legacy"}

	t.Run("k8s hit is returned without falling back to legacy", func(t *testing.T) {
		s := newWrapperServiceForTest(
			&usertest.FakeUserService{ExpectedSignedInUser: &user.SignedInUser{UserID: 2, Login: "from-k8s"}},
			&usertest.FakeUserService{ExpectedSignedInUser: legacyUser},
		)
		got, err := s.GetSignedInUser(t.Context(), &user.GetSignedInUserQuery{OrgID: 1, UserID: 5})
		require.NoError(t, err)
		require.Equal(t, "from-k8s", got.Login)
	})

	t.Run("k8s not-found falls back to legacy", func(t *testing.T) {
		s := newWrapperServiceForTest(
			&usertest.FakeUserService{ExpectedError: user.ErrUserNotFound},
			&usertest.FakeUserService{ExpectedSignedInUser: legacyUser},
		)
		got, err := s.GetSignedInUser(t.Context(), &user.GetSignedInUserQuery{OrgID: 1, UserID: 5})
		require.NoError(t, err)
		require.Equal(t, "from-legacy", got.Login)
	})

	t.Run("k8s not-found preserves skip-team lookup when falling back for a service account", func(t *testing.T) {
		legacy := &usertest.FakeUserService{
			GetSignedInUserFn: func(_ context.Context, query *user.GetSignedInUserQuery) (*user.SignedInUser, error) {
				require.True(t, query.SkipTeamLookup)
				return &user.SignedInUser{UserID: 5, UserUID: "sa-uid", IsServiceAccount: true}, nil
			},
		}
		s := newWrapperServiceForTest(
			&usertest.FakeUserService{ExpectedError: user.ErrUserNotFound},
			legacy,
		)

		got, err := s.GetSignedInUser(t.Context(), &user.GetSignedInUserQuery{OrgID: 1, UserID: 5, SkipTeamLookup: true})
		require.NoError(t, err)
		require.Equal(t, "sa-uid", got.UserUID)
		require.True(t, got.IsServiceAccount)
	})

	t.Run("k8s forbidden is surfaced, no fallback to legacy", func(t *testing.T) {
		forbidden := apierrors.NewForbidden(schema.GroupResource{Group: "iam.grafana.app", Resource: "users"}, "u", errors.New("nope"))
		s := newWrapperServiceForTest(
			&usertest.FakeUserService{ExpectedError: forbidden},
			&usertest.FakeUserService{ExpectedSignedInUser: legacyUser},
		)
		got, err := s.GetSignedInUser(t.Context(), &user.GetSignedInUserQuery{OrgID: 1, UserID: 5})
		require.True(t, apierrors.IsForbidden(err))
		require.Nil(t, got)
	})

	t.Run("k8s generic error is surfaced, no fallback to legacy", func(t *testing.T) {
		boom := errors.New("k8s boom")
		s := newWrapperServiceForTest(
			&usertest.FakeUserService{ExpectedError: boom},
			&usertest.FakeUserService{ExpectedSignedInUser: legacyUser},
		)
		got, err := s.GetSignedInUser(t.Context(), &user.GetSignedInUserQuery{OrgID: 1, UserID: 5})
		require.ErrorIs(t, err, boom)
		require.Nil(t, got)
	})

	t.Run("k8s lookup runs as the service identity, even for an end-user caller", func(t *testing.T) {
		k8s := &ctxCapturingUserService{}
		s := newWrapperServiceForTest(k8s, &usertest.FakeUserService{})

		caller := &identity.StaticRequester{Type: claims.TypeUser, UserID: 5, OrgID: 2}
		ctx := identity.WithRequester(t.Context(), caller)
		_, err := s.GetSignedInUser(ctx, &user.GetSignedInUserQuery{OrgID: 2, UserID: 5})
		require.NoError(t, err)
		require.True(t, identity.IsServiceIdentity(k8s.gotCtx), "GetSignedInUser must resolve users as the service identity")
	})

	t.Run("fallback disabled: k8s not-found is surfaced, legacy is never consulted", func(t *testing.T) {
		enableK8sUsersRedirectNoFallback(t)

		s := newWrapperServiceForTest(
			&usertest.FakeUserService{ExpectedError: user.ErrUserNotFound},
			&usertest.FakeUserService{ExpectedError: errors.New("legacy should not be called")},
		)
		got, err := s.GetSignedInUser(t.Context(), &user.GetSignedInUserQuery{OrgID: 1, UserID: 5})
		require.ErrorIs(t, err, user.ErrUserNotFound)
		require.Nil(t, got)
	})
}

func TestLegacyService_GetSignedInUserSkipsTeamLookup(t *testing.T) {
	teamSvc := teamtest.NewFakeService()
	teamSvc.ExpectedError = errors.New("team lookup should not be called")
	s := LegacyService{
		store:       &FakeUserStore{ExpectedSignedInUser: &user.SignedInUser{UserID: 5, UserUID: "sa-uid", OrgID: 1, IsServiceAccount: true}},
		teamService: teamSvc,
		tracer:      tracing.InitializeTracerForTest(),
	}

	got, err := s.GetSignedInUser(t.Context(), &user.GetSignedInUserQuery{
		OrgID:          1,
		UserID:         5,
		SkipTeamLookup: true,
	})
	require.NoError(t, err)
	require.Equal(t, "sa-uid", got.UserUID)
	require.True(t, got.IsServiceAccount)
}

func TestLegacyService_DeleteDeletesUserPreferences(t *testing.T) {
	t.Run("deletes the tier in each of the user's orgs, read before the row is deleted", func(t *testing.T) {
		f := newDeletePreferencesFixture(t, 1, 2)

		err := f.delete(t)

		require.NoError(t, err)
		require.Equal(t, []int64{7}, f.orgs.lookups)
		require.True(t, f.store.deleteRan)
		require.ElementsMatch(t, []string{"default/u7", "org-2/u7"}, f.cleaner.Calls)
	})

	t.Run("a failed delete keeps the tier", func(t *testing.T) {
		f := newDeletePreferencesFixture(t, 1)
		boom := errors.New("boom")
		f.store.ExpectedDeleteUserError = boom

		err := f.delete(t)

		require.ErrorIs(t, err, boom)
		require.Empty(t, f.cleaner.Calls)
	})

	t.Run("a missing user", func(t *testing.T) {
		f := newDeletePreferencesFixture(t, 1)
		f.store.ExpectedError = user.ErrUserNotFound

		err := f.delete(t)

		require.ErrorIs(t, err, user.ErrUserNotFound)
		require.Empty(t, f.cleaner.Calls)
	})

	t.Run("a failed org lookup still deletes the user", func(t *testing.T) {
		f := newDeletePreferencesFixture(t, 1)
		f.orgs.ExpectedError = errors.New("boom")

		err := f.delete(t)

		require.NoError(t, err)
		require.True(t, f.store.deleteRan)
		require.Empty(t, f.cleaner.Calls)
	})

	t.Run("a failed cleanup still deletes the user", func(t *testing.T) {
		f := newDeletePreferencesFixture(t, 1)
		f.cleaner.ExpectedError = errors.New("boom")

		err := f.delete(t)

		require.NoError(t, err)
		require.True(t, f.store.deleteRan)
		require.ElementsMatch(t, []string{"default/u7"}, f.cleaner.Calls)
	})

	t.Run("service accounts have no tier", func(t *testing.T) {
		f := newDeletePreferencesFixture(t, 1)
		f.store.ExpectedUser.IsServiceAccount = true

		err := f.delete(t)

		require.NoError(t, err)
		require.Empty(t, f.orgs.lookups)
		require.Empty(t, f.cleaner.Calls)
	})

	t.Run("Cloud deletes the stack's tier once", func(t *testing.T) {
		f := newDeletePreferencesFixture(t, 1, 2)
		f.svc.cfg.StackID = "123"

		err := f.delete(t)

		require.NoError(t, err)
		require.ElementsMatch(t, []string{"stacks-123/u7"}, f.cleaner.Calls)
	})

	t.Run("no cleaner", func(t *testing.T) {
		f := newDeletePreferencesFixture(t, 1)
		f.svc.preferences = nil

		err := f.delete(t)

		require.NoError(t, err)
		require.True(t, f.store.deleteRan)
		require.Empty(t, f.orgs.lookups)
	})

	t.Run("a store that returns no user", func(t *testing.T) {
		f := newDeletePreferencesFixture(t, 1)
		f.store.ExpectedUser = nil

		err := f.delete(t)

		require.NoError(t, err)
		require.True(t, f.store.deleteRan)
		require.Empty(t, f.orgs.lookups)
		require.Empty(t, f.cleaner.Calls)
	})
}

// deletePreferencesFixture deletes user 7 ("u7"), who is a member of the orgs the fixture is created with.
type deletePreferencesFixture struct {
	svc     *LegacyService
	store   *deleteRecordingUserStore
	orgs    *orgListBeforeDeleteService
	cleaner *dashboardpreferencestest.FakeUserCleaner
}

func newDeletePreferencesFixture(t *testing.T, orgIDs ...int64) *deletePreferencesFixture {
	t.Helper()
	store := &deleteRecordingUserStore{FakeUserStore: FakeUserStore{ExpectedUser: &user.User{ID: 7, UID: "u7"}}}
	orgs := &orgListBeforeDeleteService{t: t, store: store}
	for _, orgID := range orgIDs {
		orgs.ExpectedUserOrgDTO = append(orgs.ExpectedUserOrgDTO, &org.UserOrgDTO{OrgID: orgID})
	}
	cleaner := &dashboardpreferencestest.FakeUserCleaner{}
	return &deletePreferencesFixture{
		svc: &LegacyService{
			store:       store,
			orgService:  orgs,
			cfg:         setting.NewCfg(),
			tracer:      tracing.InitializeTracerForTest(),
			preferences: cleaner,
		},
		store:   store,
		orgs:    orgs,
		cleaner: cleaner,
	}
}

func (f *deletePreferencesFixture) delete(t *testing.T) error {
	return f.svc.Delete(t.Context(), &user.DeleteUserCommand{UserID: 7})
}

// deleteRecordingUserStore records whether Delete ran.
type deleteRecordingUserStore struct {
	FakeUserStore
	deleteRan bool
}

func (s *deleteRecordingUserStore) Delete(ctx context.Context, userID int64) error {
	s.deleteRan = true
	return s.FakeUserStore.Delete(ctx, userID)
}

// orgListBeforeDeleteService records the user ID of each GetUserOrgList and fails the test if one
// runs after the user row is deleted.
type orgListBeforeDeleteService struct {
	orgtest.FakeOrgService
	t       *testing.T
	store   *deleteRecordingUserStore
	lookups []int64
}

func (s *orgListBeforeDeleteService) GetUserOrgList(ctx context.Context, query *org.GetUserOrgListQuery) ([]*org.UserOrgDTO, error) {
	if s.store.deleteRan {
		s.t.Error("GetUserOrgList ran after the user row was deleted")
	}
	s.lookups = append(s.lookups, query.UserID)
	return s.FakeOrgService.GetUserOrgList(ctx, query)
}

// ctxCapturingUserService records the context passed to GetProfile so tests can
// assert which identity the k8s lookup runs as.
type ctxCapturingUserService struct {
	usertest.FakeUserService
	gotCtx context.Context
}

func (f *ctxCapturingUserService) GetProfile(ctx context.Context, _ *user.GetUserProfileQuery) (*user.UserProfileDTO, error) {
	f.gotCtx = ctx
	return &user.UserProfileDTO{}, nil
}

func (f *ctxCapturingUserService) GetByID(ctx context.Context, _ *user.GetUserByIDQuery) (*user.User, error) {
	f.gotCtx = ctx
	return &user.User{}, nil
}

func (f *ctxCapturingUserService) Update(ctx context.Context, _ *user.UpdateUserCommand) error {
	f.gotCtx = ctx
	return nil
}

func (f *ctxCapturingUserService) GetSignedInUser(ctx context.Context, _ *user.GetSignedInUserQuery) (*user.SignedInUser, error) {
	f.gotCtx = ctx
	return &user.SignedInUser{}, nil
}

func TestService_GetProfile_SelfReadElevatesToServiceIdentity(t *testing.T) {
	enableK8sUsersRedirect(t)

	const selfUID = "u-self"
	const selfID int64 = 5

	caller := &identity.StaticRequester{Type: claims.TypeUser, UserUID: selfUID, UserID: selfID, OrgID: 2}

	t.Run("reading own profile runs as the service identity", func(t *testing.T) {
		k8s := &ctxCapturingUserService{}
		s := newWrapperServiceForTest(k8s, &usertest.FakeUserService{})

		ctx := identity.WithRequester(t.Context(), caller)
		_, err := s.GetProfile(ctx, &user.GetUserProfileQuery{UserID: selfID, UID: selfUID})
		require.NoError(t, err)
		require.True(t, identity.IsServiceIdentity(k8s.gotCtx), "self-read should be elevated to the service identity")
	})

	t.Run("reading own profile by internal ID only is elevated", func(t *testing.T) {
		k8s := &ctxCapturingUserService{}
		s := newWrapperServiceForTest(k8s, &usertest.FakeUserService{})

		ctx := identity.WithRequester(t.Context(), caller)
		_, err := s.GetProfile(ctx, &user.GetUserProfileQuery{UserID: selfID})
		require.NoError(t, err)
		require.True(t, identity.IsServiceIdentity(k8s.gotCtx))
	})

	t.Run("reading another user's profile keeps the caller identity", func(t *testing.T) {
		k8s := &ctxCapturingUserService{}
		s := newWrapperServiceForTest(k8s, &usertest.FakeUserService{})

		ctx := identity.WithRequester(t.Context(), caller)
		_, err := s.GetProfile(ctx, &user.GetUserProfileQuery{UserID: 99, UID: "u-other"})
		require.NoError(t, err)
		require.False(t, identity.IsServiceIdentity(k8s.gotCtx), "reading another user must not be elevated")
		got, err := identity.GetRequester(k8s.gotCtx)
		require.NoError(t, err)
		require.Equal(t, selfUID, got.GetRawIdentifier())
	})
}

func TestService_GetByID_SelfReadElevatesToServiceIdentity(t *testing.T) {
	enableK8sUsersRedirect(t)

	const selfID int64 = 5
	caller := &identity.StaticRequester{Type: claims.TypeUser, UserUID: "u-self", UserID: selfID, OrgID: 2}

	t.Run("reading own user runs as the service identity", func(t *testing.T) {
		k8s := &ctxCapturingUserService{}
		s := newWrapperServiceForTest(k8s, &usertest.FakeUserService{})

		ctx := identity.WithRequester(t.Context(), caller)
		_, err := s.GetByID(ctx, &user.GetUserByIDQuery{ID: selfID})
		require.NoError(t, err)
		require.True(t, identity.IsServiceIdentity(k8s.gotCtx))
	})

	t.Run("reading another user keeps the caller identity", func(t *testing.T) {
		k8s := &ctxCapturingUserService{}
		s := newWrapperServiceForTest(k8s, &usertest.FakeUserService{})

		ctx := identity.WithRequester(t.Context(), caller)
		_, err := s.GetByID(ctx, &user.GetUserByIDQuery{ID: 99})
		require.NoError(t, err)
		require.False(t, identity.IsServiceIdentity(k8s.gotCtx))
	})
}

func TestService_Update_SelfUpdateElevatesToServiceIdentity(t *testing.T) {
	enableK8sUsersRedirect(t)

	const selfUID = "u-self"
	const selfID int64 = 5
	caller := &identity.StaticRequester{Type: claims.TypeUser, UserUID: selfUID, UserID: selfID, OrgID: 2}

	t.Run("updating self by UID runs as the service identity", func(t *testing.T) {
		k8s := &ctxCapturingUserService{}
		s := newWrapperServiceForTest(k8s, &usertest.FakeUserService{})

		ctx := identity.WithRequester(t.Context(), caller)
		require.NoError(t, s.Update(ctx, &user.UpdateUserCommand{UserID: selfID, UID: selfUID}))
		require.True(t, identity.IsServiceIdentity(k8s.gotCtx))
	})

	t.Run("updating self by internal ID only is elevated", func(t *testing.T) {
		k8s := &ctxCapturingUserService{}
		s := newWrapperServiceForTest(k8s, &usertest.FakeUserService{})

		ctx := identity.WithRequester(t.Context(), caller)
		require.NoError(t, s.Update(ctx, &user.UpdateUserCommand{UserID: selfID}))
		require.True(t, identity.IsServiceIdentity(k8s.gotCtx))
	})

	t.Run("updating another user keeps the caller identity", func(t *testing.T) {
		k8s := &ctxCapturingUserService{}
		s := newWrapperServiceForTest(k8s, &usertest.FakeUserService{})

		ctx := identity.WithRequester(t.Context(), caller)
		require.NoError(t, s.Update(ctx, &user.UpdateUserCommand{UserID: 99}))
		require.False(t, identity.IsServiceIdentity(k8s.gotCtx))
		got, err := identity.GetRequester(k8s.gotCtx)
		require.NoError(t, err)
		require.Equal(t, selfUID, got.GetRawIdentifier())
	})
}

func newWrapperServiceForTest(k8sService, legacyService user.Service) *Service {
	return &Service{
		legacyService:     legacyService,
		k8sService:        k8sService,
		openFeatureClient: openfeature.NewDefaultClient(),
		logger:            log.New("test"),
		tracer:            tracing.InitializeTracerForTest(),
		cfg:               setting.NewCfg(),
	}
}

func enableK8sUsersRedirect(t *testing.T) {
	t.Helper()
	flag, err := setting.ParseFlag(featuremgmt.FlagKubernetesUsersRedirect, "true")
	require.NoError(t, err)
	provider, err := featuremgmt.CreateStaticProviderWithStandardFlags(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagKubernetesUsersRedirect: flag,
	})
	require.NoError(t, err)
	require.NoError(t, openfeature.SetProviderAndWait(provider))
	t.Cleanup(func() {
		_ = openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(nil))
	})
}

func enableK8sUsersRedirectNoFallback(t *testing.T) {
	t.Helper()
	redirectFlag, err := setting.ParseFlag(featuremgmt.FlagKubernetesUsersRedirect, "true")
	require.NoError(t, err)
	noFallbackFlag, err := setting.ParseFlag(featuremgmt.FlagKubernetesUsersRedirectNoFallback, "true")
	require.NoError(t, err)
	provider, err := featuremgmt.CreateStaticProviderWithStandardFlags(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagKubernetesUsersRedirect:           redirectFlag,
		featuremgmt.FlagKubernetesUsersRedirectNoFallback: noFallbackFlag,
	})
	require.NoError(t, err)
	require.NoError(t, openfeature.SetProviderAndWait(provider))
	t.Cleanup(func() {
		_ = openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(nil))
	})
}

func TestIntegrationCreateUser(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	cfg := setting.NewCfg()
	ss := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	userStore := &sqlStore{
		sql:    legacysql.NewDatabaseProvider(ss),
		logger: log.NewNopLogger(),
		cfg:    cfg,
	}

	t.Run("SkipOrgSetup=true: InsertOrgUser is not called, DefaultOrgRole is ignored", func(t *testing.T) {
		var inserted *org.OrgUser
		userService := LegacyService{
			store: userStore,
			orgService: &orgtest.FakeOrgService{
				InsertOrgUserFn: func(_ context.Context, orgUser *org.OrgUser) (int64, error) {
					inserted = orgUser
					return 1, nil
				},
			},
			cacheService: localcache.ProvideService(),
			teamService:  &teamtest.FakeService{},
			tracer:       tracing.InitializeTracerForTest(),
			cfg:          setting.NewCfg(),
			sql:          legacysql.NewDatabaseProvider(ss),
		}
		_, err := userService.Create(t.Context(), &user.CreateUserCommand{
			Email:          "skip@example.com",
			Login:          "skipuser",
			Name:           "skipuser",
			DefaultOrgRole: "Editor",
			SkipOrgSetup:   true,
		})
		require.NoError(t, err)
		require.Nil(t, inserted, "InsertOrgUser must not be called when SkipOrgSetup=true")
	})

	t.Run("SkipOrgSetup=false, empty DefaultOrgRole: org_user inserted with AutoAssignOrgRole", func(t *testing.T) {
		var inserted *org.OrgUser
		cfg := setting.NewCfg()
		cfg.AutoAssignOrg = true
		cfg.AutoAssignOrgRole = string(org.RoleViewer)
		userService := LegacyService{
			store: userStore,
			orgService: &orgtest.FakeOrgService{
				InsertOrgUserFn: func(_ context.Context, orgUser *org.OrgUser) (int64, error) {
					inserted = orgUser
					return 1, nil
				},
			},
			cacheService: localcache.ProvideService(),
			teamService:  &teamtest.FakeService{},
			tracer:       tracing.InitializeTracerForTest(),
			cfg:          cfg,
			sql:          legacysql.NewDatabaseProvider(ss),
		}
		_, err := userService.Create(t.Context(), &user.CreateUserCommand{
			Email: "fallback@example.com",
			Login: "fallbackuser",
			Name:  "fallbackuser",
		})
		require.NoError(t, err)
		require.NotNil(t, inserted, "InsertOrgUser must be called when SkipOrgSetup=false")
		assert.Equal(t, org.RoleViewer, inserted.Role, "Role must come from cfg.AutoAssignOrgRole when DefaultOrgRole is empty")
	})

	t.Run("create user should roll back created user if OrgUser cannot be created", func(t *testing.T) {
		userService := LegacyService{
			store: userStore,
			orgService: &orgtest.FakeOrgService{InsertOrgUserFn: func(ctx context.Context, orgUser *org.OrgUser) (int64, error) {
				return 0, errors.New("some error")
			}},
			cacheService: localcache.ProvideService(),
			teamService:  &teamtest.FakeService{},
			tracer:       tracing.InitializeTracerForTest(),
			cfg:          setting.NewCfg(),
			sql:          legacysql.NewDatabaseProvider(ss),
		}
		_, err := userService.Create(t.Context(), &user.CreateUserCommand{
			Email: "email",
			Login: "login",
			Name:  "name",
		})
		require.Error(t, err)

		usr, err := userService.GetByLogin(t.Context(), &user.GetUserByLoginQuery{LoginOrEmail: "login"})
		require.Nil(t, usr)
		require.Error(t, err)
		require.ErrorIs(t, err, user.ErrUserNotFound)
	})
}

type FakeUserStore struct {
	ExpectedUser                            *user.User
	ExpectedSignedInUser                    *user.SignedInUser
	ExpectedUserProfile                     *user.UserProfileDTO
	ExpectedSearchUserQueryResult           *user.SearchUserQueryResult
	ExpectedError                           error
	ExpectedInsertError                     error
	ExpectedDeleteUserError                 error
	ExpectedCountUserAccountsWithEmptyRoles int64
	ExpectedListUsersByIdOrUid              []*user.User
}

func newUserStoreFake() *FakeUserStore {
	return &FakeUserStore{}
}

func (f *FakeUserStore) Insert(ctx context.Context, query *user.User) (int64, error) {
	return 0, f.ExpectedInsertError
}

func (f *FakeUserStore) Delete(ctx context.Context, userID int64) error {
	return f.ExpectedDeleteUserError
}

func (f *FakeUserStore) GetByID(context.Context, int64) (*user.User, error) {
	return f.ExpectedUser, f.ExpectedError
}

func (f *FakeUserStore) GetByUID(context.Context, string) (*user.User, error) {
	return f.ExpectedUser, f.ExpectedError
}

func (f *FakeUserStore) ListByIdOrUID(context.Context, []string, []int64) ([]*user.User, error) {
	return f.ExpectedListUsersByIdOrUid, f.ExpectedError
}

func (f *FakeUserStore) LoginConflict(context.Context, string, string) error {
	return f.ExpectedError
}

func (f *FakeUserStore) GetByLogin(ctx context.Context, query *user.GetUserByLoginQuery) (*user.User, error) {
	return f.ExpectedUser, f.ExpectedError
}

func (f *FakeUserStore) GetByEmail(ctx context.Context, query *user.GetUserByEmailQuery) (*user.User, error) {
	return f.ExpectedUser, f.ExpectedError
}

func (f *FakeUserStore) Update(ctx context.Context, cmd *user.UpdateUserCommand) error {
	return f.ExpectedError
}

func (f *FakeUserStore) UpdateLastSeenAt(ctx context.Context, cmd *user.UpdateUserLastSeenAtCommand) error {
	return f.ExpectedError
}

func (f *FakeUserStore) GetSignedInUser(ctx context.Context, query *user.GetSignedInUserQuery) (*user.SignedInUser, error) {
	return f.ExpectedSignedInUser, f.ExpectedError
}

func (f *FakeUserStore) GetProfile(ctx context.Context, query *user.GetUserProfileQuery) (*user.UserProfileDTO, error) {
	return f.ExpectedUserProfile, f.ExpectedError
}

func (f *FakeUserStore) BatchDisableUsers(ctx context.Context, cmd *user.BatchDisableUsersCommand) error {
	return f.ExpectedError
}

func (f *FakeUserStore) Search(ctx context.Context, query *user.SearchUsersQuery) (*user.SearchUserQueryResult, error) {
	return f.ExpectedSearchUserQueryResult, f.ExpectedError
}

func (f *FakeUserStore) Count(ctx context.Context) (int64, error) {
	return 0, nil
}

func (f *FakeUserStore) CountUserAccountsWithEmptyRole(ctx context.Context) (int64, error) {
	return f.ExpectedCountUserAccountsWithEmptyRoles, nil
}
