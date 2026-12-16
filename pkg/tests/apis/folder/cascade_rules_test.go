package folder

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/setting"
)

// ruleFixture inserts and lists alert rules in a test server's own database. Alert rules live in SQL
// rather than unified storage, so the cascade reaches them through a RuleStore. With no
// LegacyDatabaseProvider it falls back to this database and bare table names, which is what the
// operator does per stack.
type ruleFixture struct {
	store *rules.RuleStore
	ctx   context.Context
	orgID int64
}

// ruleInterval only matters because the fixture inserts rules; the cascade's list and delete path
// never validates, which is why the operator leaves BaseInterval unset.
const ruleInterval = 10 * time.Second

func newRuleFixture(ctx context.Context, sqlStore db.DB, orgID int64) *ruleFixture {
	return &ruleFixture{
		store: &rules.RuleStore{
			Cfg:            setting.UnifiedAlertingSettings{BaseInterval: ruleInterval, DeletedRuleRetention: setting.DefaultDeletedRuleRetention},
			FeatureToggles: featuremgmt.WithFeatures(),
			Logger:         log.New("cascade-test.rulestore"),
			SQLStore:       sqlStore,
		},
		ctx:   ctx,
		orgID: orgID,
	}
}

func (f *ruleFixture) insert(t *testing.T, folderUID, title string) {
	t.Helper()
	rule := ngmodels.RuleGen.With(
		ngmodels.RuleMuts.WithOrgID(f.orgID),
		ngmodels.RuleMuts.WithNamespaceUID(folderUID),
		ngmodels.RuleMuts.WithTitle(title),
		ngmodels.RuleMuts.WithIntervalMatching(ruleInterval),
	).Generate()
	usr := ngmodels.UserUID("cascade-test")
	_, err := f.store.InsertAlertRules(f.ctx, &usr, []ngmodels.InsertRule{{AlertRule: rule}})
	require.NoError(t, err)
}

func (f *ruleFixture) in(t *testing.T, folderUID string) []string {
	t.Helper()
	uids, err := f.store.ListAlertRuleUIDsInFolder(f.ctx, f.orgID, folderUID)
	require.NoError(t, err)
	return uids
}
