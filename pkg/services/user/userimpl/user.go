package userimpl

import (
	"context"
	"errors"

	"github.com/open-feature/go-sdk/openfeature"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	claims "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/services/contexthandler"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardpreferences"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/quota"
	"github.com/grafana/grafana/pkg/services/supportbundles"
	"github.com/grafana/grafana/pkg/services/team"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/services/user/userk8s"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/storage/legacysql/legacywatch"
)

type Service struct {
	legacyService     user.Service
	k8sService        user.Service
	openFeatureClient *openfeature.Client
	logger            log.Logger
	tracer            tracing.Tracer
	cfg               *setting.Cfg
}

var _ user.Service = (*Service)(nil)

func ProvideService(sql legacysql.LegacyDatabaseProvider,
	orgService org.Service,
	cfg *setting.Cfg,
	teamService team.Service,
	cacheService *localcache.CacheService, tracer tracing.Tracer,
	quotaService quota.Service, bundleRegistry supportbundles.Service,
	configProvider apiserver.DirectRestConfigProvider) (*Service, error) {
	return ProvideServiceWithWatch(sql, orgService, cfg, teamService, cacheService, tracer, quotaService, bundleRegistry, configProvider, nil)
}

// ProvideServiceWithWatch is ProvideService that also announces legacy user
// writes on the legacy watch subjects. It is separate so wire sets without the
// NATS bus, such as the CLI's, can keep using ProvideService.
// It keeps its signature because code outside this repository constructs the
// service directly.
func ProvideServiceWithWatch(sql legacysql.LegacyDatabaseProvider,
	orgService org.Service,
	cfg *setting.Cfg,
	teamService team.Service,
	cacheService *localcache.CacheService, tracer tracing.Tracer,
	quotaService quota.Service, bundleRegistry supportbundles.Service,
	configProvider apiserver.DirectRestConfigProvider, legacyWatch *legacywatch.Publisher) (*Service, error) {
	return ProvideServiceWithPreferencesCleanup(sql, orgService, cfg, teamService, cacheService, tracer, quotaService, bundleRegistry, configProvider, legacyWatch, nil)
}

// ProvideServiceWithPreferencesCleanup is ProvideServiceWithWatch that also deletes a deleted user's DashboardPreferences user tier.
func ProvideServiceWithPreferencesCleanup(sql legacysql.LegacyDatabaseProvider,
	orgService org.Service,
	cfg *setting.Cfg,
	teamService team.Service,
	cacheService *localcache.CacheService, tracer tracing.Tracer,
	quotaService quota.Service, bundleRegistry supportbundles.Service,
	configProvider apiserver.DirectRestConfigProvider, legacyWatch *legacywatch.Publisher, preferences dashboardpreferences.UserCleaner) (*Service, error) {
	legacyService, err := NewLegacyService(sql, orgService, cfg, teamService, cacheService, tracer, quotaService, bundleRegistry, legacyWatch, preferences)
	if err != nil {
		return nil, err
	}

	k8sService := userk8s.NewUserK8sService(log.New("user.k8s"), cfg, configProvider, tracer)

	return &Service{
		legacyService:     legacyService,
		k8sService:        k8sService,
		openFeatureClient: openfeature.NewDefaultClient(),
		logger:            log.New("user"),
		tracer:            tracer,
		cfg:               cfg,
	}, nil
}

func (s *Service) Create(ctx context.Context, cmd *user.CreateUserCommand) (*user.User, error) {
	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.Create(s.k8sCtxWithIdentity(ctx), cmd)
	}

	return s.legacyService.Create(ctx, cmd)
}

func (s *Service) CreateServiceAccount(ctx context.Context, cmd *user.CreateUserCommand) (*user.User, error) {
	return s.legacyService.CreateServiceAccount(ctx, cmd)
}

func (s *Service) Delete(ctx context.Context, cmd *user.DeleteUserCommand) error {
	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.Delete(s.k8sCtxWithIdentity(ctx), cmd)
	}

	return s.legacyService.Delete(ctx, cmd)
}

func (s *Service) GetByID(ctx context.Context, cmd *user.GetUserByIDQuery) (*user.User, error) {
	ctx, span := s.tracer.Start(ctx, "user.wrapper.GetByID", trace.WithAttributes(
		attribute.Int64("userID", cmd.ID),
	))
	defer span.End()

	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.GetByID(s.k8sCtxForSelfRead(ctx, cmd.ID, ""), cmd)
	}

	return s.legacyService.GetByID(ctx, cmd)
}

func (s *Service) GetByUID(ctx context.Context, cmd *user.GetUserByUIDQuery) (*user.User, error) {
	ctx, span := s.tracer.Start(ctx, "user.wrapper.GetByUID", trace.WithAttributes(
		attribute.String("userUID", cmd.UID),
	))
	defer span.End()

	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.GetByUID(s.k8sCtxWithIdentity(ctx), cmd)
	}

	return s.legacyService.GetByUID(ctx, cmd)
}

func (s *Service) ListByIdOrUID(ctx context.Context, uids []string, ids []int64) ([]*user.User, error) {
	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.ListByIdOrUID(s.k8sCtxWithIdentity(ctx), uids, ids)
	}

	return s.legacyService.ListByIdOrUID(ctx, uids, ids)
}

func (s *Service) GetByLoginWithPassword(ctx context.Context, cmd *user.GetUserByLoginQuery) (*user.User, error) {
	// Redirect to legacy service as support for passwords is not implemented in the k8s service
	return s.legacyService.GetByLoginWithPassword(ctx, cmd)
}

func (s *Service) GetByLogin(ctx context.Context, cmd *user.GetUserByLoginQuery) (*user.User, error) {
	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.GetByLogin(s.k8sCtxWithIdentity(ctx), cmd)
	}

	return s.legacyService.GetByLogin(ctx, cmd)
}

func (s *Service) GetByEmail(ctx context.Context, cmd *user.GetUserByEmailQuery) (*user.User, error) {
	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.GetByEmail(s.k8sCtxWithIdentity(ctx), cmd)
	}

	return s.legacyService.GetByEmail(ctx, cmd)
}

func (s *Service) Update(ctx context.Context, cmd *user.UpdateUserCommand) error {
	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.Update(s.k8sCtxForSelfRead(ctx, cmd.UserID, cmd.UID), cmd)
	}

	return s.legacyService.Update(ctx, cmd)
}

func (s *Service) UpdateLastSeenAt(ctx context.Context, cmd *user.UpdateUserLastSeenAtCommand) error {
	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.UpdateLastSeenAt(s.k8sCtxWithIdentity(ctx), cmd)
	}

	return s.legacyService.UpdateLastSeenAt(ctx, cmd)
}

func (s *Service) GetSignedInUser(ctx context.Context, cmd *user.GetSignedInUserQuery) (*user.SignedInUser, error) {
	ctx, span := s.tracer.Start(ctx, "user.wrapper.GetSignedInUser", trace.WithAttributes(
		attribute.Int64("userID", cmd.UserID),
		attribute.Int64("orgID", cmd.OrgID),
	))
	defer span.End()

	ctxLogger := s.logger.FromContext(ctx)

	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		orgID := cmd.OrgID
		if orgID == 0 {
			if requester, err := identity.GetRequester(ctx); err == nil && requester.GetOrgID() != 0 {
				orgID = requester.GetOrgID()
			} else {
				orgID = s.cfg.DefaultOrgID()
			}
		}

		k8sCmd := *cmd
		k8sCmd.OrgID = orgID

		// GetSignedInUser resolves a user's identity for the system (sign-in sync,
		// internal validation such as permission assignment), not a user-facing
		// RBAC-gated read, so run the lookup as the service identity.
		result, err := s.k8sService.GetSignedInUser(identity.WithServiceIdentityContext(ctx, orgID), &k8sCmd)
		if err == nil {
			span.SetAttributes(attribute.Bool("fallback_to_legacy", false))
			return result, nil
		}
		if !isNotFoundError(err) || s.isFallbackDisabled(ctx) {
			span.RecordError(err)
			span.SetAttributes(attribute.Bool("fallback_to_legacy", false))
			return nil, err
		}
		ctxLogger.Warn("k8s GetSignedInUser not found, falling back to legacy", "userID", cmd.UserID, "err", err)
	}

	span.SetAttributes(attribute.Bool("fallback_to_legacy", true))
	return s.legacyService.GetSignedInUser(ctx, cmd)
}

func (s *Service) Search(ctx context.Context, cmd *user.SearchUsersQuery) (*user.SearchUserQueryResult, error) {
	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.Search(s.k8sCtxWithIdentity(ctx), cmd)
	}

	return s.legacyService.Search(ctx, cmd)
}

func (s *Service) BatchDisableUsers(ctx context.Context, cmd *user.BatchDisableUsersCommand) error {
	return s.legacyService.BatchDisableUsers(ctx, cmd)
}

func (s *Service) GetProfile(ctx context.Context, cmd *user.GetUserProfileQuery) (*user.UserProfileDTO, error) {
	if s.isKubernetesUserServiceEnabled(ctx) && !s.shouldFallbackToLegacy(ctx) {
		return s.k8sService.GetProfile(s.k8sCtxForSelfRead(ctx, cmd.UserID, cmd.UID), cmd)
	}

	return s.legacyService.GetProfile(ctx, cmd)
}

// k8sCtxWithIdentity returns ctx unchanged when auth info is already present;
// otherwise it injects a service identity so internal lookups (e.g. authn
// post-auth user-sync) don't go out as User "" and 403 with "invalid org".
func (s *Service) k8sCtxWithIdentity(ctx context.Context) context.Context {
	if _, ok := claims.AuthInfoFrom(ctx); ok {
		return ctx
	}
	orgID := s.cfg.DefaultOrgID()
	if id, ok := identity.OrgIDFrom(ctx); ok && id != 0 {
		orgID = id
	}
	return identity.WithServiceIdentityContext(ctx, orgID)
}

// k8sCtxForSelfRead elevates ctx to the service identity when the caller is a
// user reading their own profile.
func (s *Service) k8sCtxForSelfRead(ctx context.Context, targetID int64, targetUID string) context.Context {
	requester, err := identity.GetRequester(ctx)
	if err != nil || requester == nil || requester.GetIdentityType() != claims.TypeUser {
		return s.k8sCtxWithIdentity(ctx)
	}
	if !isSelfUser(requester, targetID, targetUID) {
		return s.k8sCtxWithIdentity(ctx)
	}
	return identity.WithServiceIdentityContext(ctx, requester.GetOrgID())
}

// isSelfUser reports whether targetID/targetUID identify the requester itself.
func isSelfUser(requester identity.Requester, targetID int64, targetUID string) bool {
	if targetUID != "" {
		return targetUID == requester.GetRawIdentifier()
	}
	if targetID != 0 {
		if internalID, err := requester.GetInternalID(); err == nil {
			return internalID == targetID
		}
	}
	return false
}

func (s *Service) GetUsageStats(ctx context.Context) map[string]any {
	return s.legacyService.GetUsageStats(ctx)
}

func (s *Service) isKubernetesUserServiceEnabled(ctx context.Context) bool {
	if s.openFeatureClient == nil {
		return false
	}

	return s.openFeatureClient.Boolean(ctx, featuremgmt.FlagKubernetesUsersRedirect, false, openfeature.EvaluationContextFromContext(ctx))
}

func (s *Service) isFallbackDisabled(ctx context.Context) bool {
	if s.openFeatureClient == nil {
		return false
	}

	return s.openFeatureClient.Boolean(ctx, featuremgmt.FlagKubernetesUsersRedirectNoFallback, false, openfeature.EvaluationContextFromContext(ctx))
}

// shouldFallbackToLegacy determines whether to fall back to the legacy service
// for a given request. The k8s redirect path builds its rest.Config from the
// request context's *contextmodel.ReqContext so that the K8s apiserver sees
// the original end-user identity; non-HTTP callers (authn sign-in sync,
// grafana-cli) run as a service identity with no ReqContext on the context
// and must keep working via the legacy path, unless fallback has been
// explicitly disabled.
func (s *Service) shouldFallbackToLegacy(ctx context.Context) bool {
	if s.isFallbackDisabled(ctx) {
		return false
	}
	return identity.IsServiceIdentity(ctx) && contexthandler.FromContext(ctx) == nil
}

func isNotFoundError(err error) bool {
	return errors.Is(err, user.ErrUserNotFound) || apierrors.IsNotFound(err)
}
