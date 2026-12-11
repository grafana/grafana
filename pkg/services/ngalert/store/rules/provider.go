package rules

import (
	"context"
	"time"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/ngalert/store/provenance"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

// RuleStore persists alert rules, their versions and the folders they live in.
type RuleStore struct {
	Cfg            setting.UnifiedAlertingSettings
	FeatureToggles featuremgmt.FeatureToggles
	SQLStore       db.DB
	Logger         log.Logger
	FolderService  folder.Service
	AccessControl  accesscontrol.AccessControl
	// Provenance is read when renaming receivers and time intervals, to honour provisioning
	// ownership. It is the only store the rule store depends on.
	Provenance ProvenanceReader
	// LegacyDatabaseProvider resolves table names for this store's SQL queries. If unset, queries
	// use bare table names.
	LegacyDatabaseProvider legacysql.LegacyDatabaseProvider
	// FolderRuleListTimeout bounds the UID lookup, including the re-list before a folder delete,
	// without shortening the write transaction's deadline. Zero uses the caller's context.
	FolderRuleListTimeout time.Duration
}

func ProvideRuleStore(
	cfg *setting.Cfg,
	featureToggles featuremgmt.FeatureToggles,
	sqlstore db.DB,
	folderService folder.Service,
	ac accesscontrol.AccessControl,
	provenanceStore *provenance.ProvenanceStore,
) (*RuleStore, error) {
	store := RuleStore{
		Cfg:            cfg.UnifiedAlerting,
		FeatureToggles: featureToggles,
		SQLStore:       sqlstore,
		Logger:         log.New("ngalert.rulestore"),
		FolderService:  folderService,
		AccessControl:  ac,
		Provenance:     provenanceStore,
		// LegacyDatabaseProvider is left unset here: it must stay nil unless a deployment
		// explicitly routes to a different database, so DeleteAlertRulesByUID can tell "no routed
		// database" apart from "identity provider" and keep the folder-key read on sess.
		// legacyDatabaseProvider still supplies bare table names on demand when this is nil.
	}
	return &store, nil
}

// legacyDatabaseProvider falls back to bare table names when LegacyDatabaseProvider is unset, so
// a RuleStore built directly (as in tests) keeps working unchanged.
func (st RuleStore) legacyDatabaseProvider(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
	if st.LegacyDatabaseProvider == nil {
		return legacysql.NewDatabaseProvider(st.SQLStore)(ctx)
	}
	return st.LegacyDatabaseProvider(ctx)
}

// ambientSessionFor keeps the ambient session only if it was opened on conn's database, so the query
// joins the caller's transaction. sqlstore reuses any session on ctx, so others are dropped.
func ambientSessionFor(ctx context.Context, conn db.DB) context.Context {
	if sess, ok := ctx.Value(sqlstore.ContextSessionKey{}).(*sqlstore.DBSession); ok {
		if engine := conn.GetEngine(); engine != nil && sess.DB() == engine.DB() {
			return ctx
		}
	}
	return withoutAmbientSession(ctx)
}

// withoutAmbientSession forces a fresh session. Use it for reads whose failure is ignored: on
// Postgres a failed statement would otherwise abort the caller's transaction.
func withoutAmbientSession(ctx context.Context) context.Context {
	return context.WithValue(ctx, sqlstore.ContextSessionKey{}, nil)
}
