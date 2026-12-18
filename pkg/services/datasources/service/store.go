package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/util/xorm"

	"github.com/grafana/grafana/pkg/components/simplejson"
	"github.com/grafana/grafana/pkg/events"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/metrics"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/quota"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/util"
)

// Store is the interface for the datasource Service's storage.
type Store interface {
	GetDataSource(context.Context, *datasources.GetDataSourceQuery) (*datasources.DataSource, error)
	GetDataSourceInNamespace(context.Context, string, string, string) (*datasources.DataSource, error)
	GetDataSources(context.Context, *datasources.GetDataSourcesQuery) ([]*datasources.DataSource, error)
	GetDataSourcesByType(context.Context, *datasources.GetDataSourcesByTypeQuery) ([]*datasources.DataSource, error)
	DeleteDataSource(context.Context, *datasources.DeleteDataSourceCommand) error
	AddDataSource(context.Context, *datasources.AddDataSourceCommand) (*datasources.DataSource, error)
	UpdateDataSource(context.Context, *datasources.UpdateDataSourceCommand) (*datasources.DataSource, error)
	GetAllDataSources(ctx context.Context, query *datasources.GetAllDataSourcesQuery) (res []*datasources.DataSource, err error)
	GetPrunableProvisionedDataSources(ctx context.Context) (res []*datasources.DataSource, err error)

	Count(context.Context, *quota.ScopeParameters) (*quota.Map, error)
}

type SqlStore struct {
	dbProvider legacysql.LegacyDatabaseProvider
	logger     log.Logger
	features   featuremgmt.FeatureToggles

	tenantSchema TenantSchemaResolver
}

func CreateStore(db db.DB, logger log.Logger, opts ...StoreOption) *SqlStore {
	ss := &SqlStore{dbProvider: legacysql.NewDatabaseProvider(db), logger: logger}
	for _, opt := range opts {
		opt(ss)
	}
	return ss
}

func (ss *SqlStore) dbHelper(ctx context.Context) (*legacysql.LegacyDatabaseHelper, error) {
	helper, err := ss.dbProvider(ctx)
	if err != nil {
		return nil, err
	}
	return ss.withTenantSchema(ctx, helper)
}

// quoteTable resolves a table name and quotes it for use in raw SQL.
func quoteTable(dbHelper *legacysql.LegacyDatabaseHelper, name string) string {
	return dbHelper.DB.Quote(dbHelper.Table(name))
}

// GetDataSource adds a datasource to the query model by querying by org_id as well as
// either uid (preferred), id, or name and is added to the bus.
func (ss *SqlStore) GetDataSource(ctx context.Context, query *datasources.GetDataSourceQuery) (*datasources.DataSource, error) {
	metrics.MDBDataSourceQueryByID.Inc()

	var (
		dataSource *datasources.DataSource
		err        error
	)
	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return nil, err
	}
	return dataSource, helper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		dataSource, err = ss.getDataSource(helper, query, sess)
		return err
	})
}

func (ss *SqlStore) getDataSource(helper *legacysql.LegacyDatabaseHelper, query *datasources.GetDataSourceQuery, sess *db.Session) (*datasources.DataSource, error) {
	if query.OrgID == 0 || (query.ID == 0 && len(query.Name) == 0 && len(query.UID) == 0) { // nolint:staticcheck
		return nil, datasources.ErrDataSourceIdentifierNotSet
	}

	if len(query.UID) > 0 {
		if err := util.ValidateUID(query.UID); err != nil {
			logDeprecatedInvalidDsUid(ss.logger, query.UID, query.Name, "read", fmt.Errorf("invalid UID")) // nolint:staticcheck
		}
	}

	datasource := &datasources.DataSource{
		OrgID: query.OrgID,
		UID:   query.UID,
		Name:  query.Name, // nolint:staticcheck
		ID:    query.ID,   // nolint:staticcheck
		Type:  query.Type,
	}
	has, err := sess.Table(helper.Table(dataSourceTable)).Get(datasource)

	if err != nil {
		ss.logger.Error("Failed getting data source", "err", err, "uid", query.UID, "id", query.ID, "name", query.Name, "orgId", query.OrgID) // nolint:staticcheck
		return nil, err
	} else if !has {
		ss.logger.Debug("Data source not found", "uid", query.UID, "id", query.ID, "name", query.Name, "orgId", query.OrgID) // nolint:staticcheck
		return nil, datasources.ErrDataSourceNotFound
	}

	return datasource, nil
}

func (ss *SqlStore) GetDataSourceInNamespace(ctx context.Context, namespace, name, group string) (*datasources.DataSource, error) {
	var (
		dataSource *datasources.DataSource
		err        error
	)
	ns, err := types.ParseNamespace(namespace)
	if err != nil {
		return nil, err
	}

	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return nil, err
	}
	return dataSource, helper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		dataSource, err = ss.getDataSourceInGroup(helper, ns.OrgID, name, group, sess)
		return err
	})
}

func (ss *SqlStore) getDataSourceInGroup(helper *legacysql.LegacyDatabaseHelper, orgID int64, name, group string, sess *db.Session) (*datasources.DataSource, error) {
	datasource := &datasources.DataSource{
		OrgID: orgID,
		Type:  group,
		UID:   name,
	}
	has, err := sess.Table(helper.Table(dataSourceTable)).Get(datasource)

	if err != nil {
		ss.logger.Error("Failed getting data source", "err", err, "name", name, "orgId", orgID, "group", group)
		return nil, err
	} else if !has {
		ss.logger.Debug("Data source not found", "name", name, "orgId", orgID, "group", group)
		return nil, datasources.ErrDataSourceNotFound
	}

	return datasource, nil
}

func (ss *SqlStore) GetDataSources(ctx context.Context, query *datasources.GetDataSourcesQuery) ([]*datasources.DataSource, error) {
	var (
		sess        *xorm.Session
		dataSources []*datasources.DataSource
	)
	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return nil, err
	}
	table := helper.Table(dataSourceTable)
	return dataSources, helper.DB.WithDbSession(ctx, func(dbSess *db.Session) error {
		if query.DataSourceLimit <= 0 {
			sess = dbSess.Table(table).Where("org_id=?", query.OrgID).Asc("name")
		} else {
			sess = dbSess.Table(table).Limit(query.DataSourceLimit, 0).Where("org_id=?", query.OrgID).Asc("name")
		}

		return sess.Find(&dataSources)
	})
}

func (ss *SqlStore) GetAllDataSources(ctx context.Context, query *datasources.GetAllDataSourcesQuery) (res []*datasources.DataSource, err error) {
	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return nil, err
	}
	table := helper.Table(dataSourceTable)
	err = helper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		res = make([]*datasources.DataSource, 0)
		return sess.Table(table).Asc("name").Find(&res)
	})
	return res, err
}

// GetDataSourcesByType returns all datasources for a given type or an error if the specified type is an empty string
func (ss *SqlStore) GetDataSourcesByType(ctx context.Context, query *datasources.GetDataSourcesByTypeQuery) ([]*datasources.DataSource, error) {
	if query.Type == "" {
		return nil, fmt.Errorf("datasource type cannot be empty")
	}

	typeQuery := "type=?"
	args := []interface{}{query.Type}
	for _, alias := range query.AliasIDs {
		typeQuery += " OR type=?"
		args = append(args, alias)
	}
	typeQuery = "(" + typeQuery + ")"

	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return nil, err
	}
	table := helper.Table(dataSourceTable)

	dataSources := make([]*datasources.DataSource, 0)
	return dataSources, helper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		if query.OrgID > 0 {
			args = append([]interface{}{query.OrgID}, args...)
			return sess.Table(table).Where("org_id=? AND "+typeQuery, args...).Asc("id").Find(&dataSources)
		}
		return sess.Table(table).Where(typeQuery, args...).Asc("id").Find(&dataSources)
	})
}

// GetPrunableProvisionedDataSources returns all data sources that can be pruned
func (ss *SqlStore) GetPrunableProvisionedDataSources(ctx context.Context) ([]*datasources.DataSource, error) {
	prunableQuery := "is_prunable  = ?"

	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return nil, err
	}
	table := helper.Table(dataSourceTable)

	dataSources := make([]*datasources.DataSource, 0)
	return dataSources, helper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		return sess.Table(table).Where(prunableQuery, helper.DB.GetDialect().BooleanValue(true)).Asc("id").Find(&dataSources)
	})
}

type dataSourceScopeMappingsChanged struct {
	orgID int64
}

// DeleteDataSource removes a datasource by org_id as well as either uid (preferred), id, or name
// and is added to the bus. It also removes permissions related to the datasource.
func (ss *SqlStore) DeleteDataSource(ctx context.Context, cmd *datasources.DeleteDataSourceCommand) error {
	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return err
	}
	return helper.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		dsQuery := &datasources.GetDataSourceQuery{ID: cmd.ID, UID: cmd.UID, Name: cmd.Name, OrgID: cmd.OrgID} //nolint:staticcheck // Preserve legacy field compatibility.
		ds, errGettingDS := ss.getDataSource(helper, dsQuery, sess)

		if errGettingDS != nil && !errors.Is(errGettingDS, datasources.ErrDataSourceNotFound) {
			return errGettingDS
		}

		if ds != nil {
			// Delete the data source
			result, err := sess.Exec("DELETE FROM "+quoteTable(helper, dataSourceTable)+" WHERE org_id=? AND id=?", ds.OrgID, ds.ID)
			if err != nil {
				return err
			}

			cmd.DeletedDatasourcesCount, _ = result.RowsAffected()
			if cmd.DeletedDatasourcesCount > 0 {
				sess.PublishAfterCommit(&dataSourceScopeMappingsChanged{orgID: cmd.OrgID})
			}
		}

		if cmd.UpdateSecretFn != nil {
			if err := cmd.UpdateSecretFn(); err != nil {
				ss.logger.Error("Failed to update datasource secrets -- rolling back update", "UID", cmd.UID, "name", cmd.Name, "orgId", cmd.OrgID)
				return err
			}
		}

		// Publish data source deletion event
		if cmd.DeletedDatasourcesCount > 0 && !cmd.SkipPublish {
			sess.PublishAfterCommit(&events.DataSourceDeleted{
				Timestamp: time.Now(),
				Name:      ds.Name,
				ID:        ds.ID,
				UID:       ds.UID,
				OrgID:     ds.OrgID,
				Type:      ds.Type,
			})
		}

		return nil
	})
}

func (ss *SqlStore) Count(ctx context.Context, scopeParams *quota.ScopeParameters) (*quota.Map, error) {
	u := &quota.Map{}
	type result struct {
		Count int64
	}

	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return u, err
	}
	table := quoteTable(helper, dataSourceTable)

	r := result{}
	if err := helper.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
		rawSQL := "SELECT COUNT(*) AS count FROM " + table
		if _, err := sess.SQL(rawSQL).Get(&r); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return u, err
	} else {
		tag, err := quota.NewTag(datasources.QuotaTargetSrv, datasources.QuotaTarget, quota.GlobalScope)
		if err != nil {
			return u, err
		}
		u.Set(tag, r.Count)
	}

	if scopeParams != nil && scopeParams.OrgID != 0 {
		if err := helper.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
			rawSQL := "SELECT COUNT(*) AS count FROM " + table + " WHERE org_id=?"
			if _, err := sess.SQL(rawSQL, scopeParams.OrgID).Get(&r); err != nil {
				return err
			}
			return nil
		}); err != nil {
			return u, err
		} else {
			tag, err := quota.NewTag(datasources.QuotaTargetSrv, datasources.QuotaTarget, quota.OrgScope)
			if err != nil {
				return u, err
			}
			u.Set(tag, r.Count)
		}
	}

	return u, nil
}

func (ss *SqlStore) AddDataSource(ctx context.Context, cmd *datasources.AddDataSourceCommand) (*datasources.DataSource, error) {
	var ds *datasources.DataSource

	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return nil, err
	}
	table := helper.Table(dataSourceTable)
	return ds, helper.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		existing := datasources.DataSource{OrgID: cmd.OrgID, Name: cmd.Name}
		has, _ := sess.Table(table).Get(&existing)

		if has {
			return datasources.ErrDataSourceNameExists
		}

		if cmd.JsonData == nil {
			cmd.JsonData = simplejson.New()
		}

		if cmd.UID == "" {
			uid, err := generateNewDatasourceUid(sess, table, cmd.OrgID)
			if err != nil {
				return fmt.Errorf("failed to generate UID for datasource %q: %w", cmd.Name, err)
			}
			cmd.UID = uid
		} else if err := util.ValidateUID(cmd.UID); err != nil {
			logDeprecatedInvalidDsUid(ss.logger, cmd.UID, cmd.Name, "create", err)
			return datasources.ErrDataSourceUIDInvalid.Errorf("invalid UID for datasource %s: %w", cmd.Name, err)
		}

		if cmd.BeforeSave != nil {
			cmd.BeforeSave(ctx, cmd.UID, cmd.JsonData)
		}

		ds = &datasources.DataSource{
			OrgID:           cmd.OrgID,
			Name:            cmd.Name,
			Type:            cmd.Type,
			Access:          cmd.Access,
			URL:             cmd.URL,
			User:            cmd.User,
			Database:        cmd.Database,
			IsDefault:       cmd.IsDefault,
			BasicAuth:       cmd.BasicAuth,
			BasicAuthUser:   cmd.BasicAuthUser,
			WithCredentials: cmd.WithCredentials,
			JsonData:        cmd.JsonData,
			SecureJsonData:  cmd.EncryptedSecureJsonData,
			Created:         time.Now(),
			Updated:         time.Now(),
			Version:         1,
			ReadOnly:        cmd.ReadOnly,
			UID:             cmd.UID,
			IsPrunable:      cmd.IsPrunable,
			APIVersion:      cmd.APIVersion,
		}

		if _, err := sess.Table(table).Insert(ds); err != nil {
			if helper.DB.GetDialect().IsUniqueConstraintViolation(err) && strings.Contains(strings.ToLower(helper.DB.GetDialect().ErrorMessage(err)), "uid") {
				return datasources.ErrDataSourceUidExists
			}
			return err
		}
		sess.PublishAfterCommit(&dataSourceScopeMappingsChanged{orgID: cmd.OrgID})
		if err := updateIsDefaultFlag(ds, helper, sess); err != nil {
			return err
		}

		if cmd.UpdateSecretFn != nil {
			if err := cmd.UpdateSecretFn(); err != nil {
				// ss.logger.Error("Failed to update datasource secrets -- rolling back update", "name", cmd.Name, "type", cmd.Type, "orgId", cmd.OrgID)
				return err
			}
		}
		return nil
	})
}

func updateIsDefaultFlag(ds *datasources.DataSource, helper *legacysql.LegacyDatabaseHelper, sess *db.Session) error {
	// Handle is default flag
	if ds.IsDefault {
		rawSQL := "UPDATE " + quoteTable(helper, dataSourceTable) + " SET is_default=? WHERE org_id=? AND id <> ?"
		if _, err := sess.Exec(rawSQL, false, ds.OrgID, ds.ID); err != nil {
			return err
		}
	}
	return nil
}

func (ss *SqlStore) UpdateDataSource(ctx context.Context, cmd *datasources.UpdateDataSourceCommand) (*datasources.DataSource, error) {
	var ds *datasources.DataSource
	helper, err := ss.dbHelper(ctx)
	if err != nil {
		return nil, err
	}
	table := helper.Table(dataSourceTable)
	return ds, helper.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		if cmd.JsonData == nil {
			cmd.JsonData = simplejson.New()
		}

		if cmd.ID == 0 || cmd.OrgID == 0 {
			return datasources.ErrDataSourceIdentifierNotSet
		}

		if len(cmd.UID) > 0 {
			if err := util.ValidateUID(cmd.UID); err != nil {
				logDeprecatedInvalidDsUid(ss.logger, cmd.UID, cmd.Name, "update", err)
				return datasources.ErrDataSourceUIDInvalid.Errorf("invalid UID for datasource %s: %w", cmd.Name, err)
			}
		}

		if cmd.BeforeSave != nil {
			cmd.BeforeSave(ctx, cmd.UID, cmd.JsonData)
		}

		ds = &datasources.DataSource{
			ID:              cmd.ID,
			OrgID:           cmd.OrgID,
			Name:            cmd.Name,
			Type:            cmd.Type,
			Access:          cmd.Access,
			URL:             cmd.URL,
			User:            cmd.User,
			Database:        cmd.Database,
			IsDefault:       cmd.IsDefault,
			BasicAuth:       cmd.BasicAuth,
			BasicAuthUser:   cmd.BasicAuthUser,
			WithCredentials: cmd.WithCredentials,
			JsonData:        cmd.JsonData,
			SecureJsonData:  cmd.EncryptedSecureJsonData,
			Updated:         time.Now(),
			ReadOnly:        cmd.ReadOnly,
			Version:         cmd.Version + 1,
			UID:             cmd.UID,
			IsPrunable:      cmd.IsPrunable,
			APIVersion:      cmd.APIVersion,
		}

		sess.UseBool("is_default")
		sess.UseBool("basic_auth")
		sess.UseBool("with_credentials")
		sess.UseBool("read_only")
		sess.UseBool("is_prunable")
		// Make sure database field is zeroed out if empty. We want to migrate away from this field.
		sess.MustCols("database")
		// Make sure password are zeroed out if empty. We do this as we want to migrate passwords from
		// plain text fields to SecureJsonData.
		sess.MustCols("password")
		sess.MustCols("basic_auth_password")
		sess.MustCols("user")
		if cmd.BasicAuthUserSet {
			sess.MustCols("basic_auth_user")
		}
		// Make sure secure json data is zeroed out if empty. We do this as we want to migrate secrets from
		// secure json data to the unified secrets table.
		sess.MustCols("secure_json_data")
		sess.MustCols("api_version")

		var updateSession *xorm.Session
		if cmd.Version != 0 {
			// the reason we allow cmd.version > db.version is make it possible for people to force
			// updates to datasources using the datasource.yaml file without knowing exactly what version
			// a datasource have in the db.
			updateSession = sess.Table(table).Where("id=? and org_id=? and version < ?", ds.ID, ds.OrgID, ds.Version)
		} else {
			updateSession = sess.Table(table).Where("id=? and org_id=?", ds.ID, ds.OrgID)
		}

		affected, err := updateSession.Update(ds)
		if err != nil {
			return err
		}

		if affected == 0 {
			return datasources.ErrDataSourceUpdatingOldVersion
		}
		sess.PublishAfterCommit(&dataSourceScopeMappingsChanged{orgID: cmd.OrgID})

		err = updateIsDefaultFlag(ds, helper, sess)

		if cmd.UpdateSecretFn != nil {
			if err := cmd.UpdateSecretFn(); err != nil {
				ss.logger.Error("Failed to update datasource secrets -- rolling back update", "UID", cmd.UID, "name", cmd.Name, "type", cmd.Type, "orgId", cmd.OrgID)
				return err
			}
		}

		return err
	})
}

func generateNewDatasourceUid(sess *db.Session, table string, orgId int64) (string, error) {
	for range 3 {
		uid := generateNewUid()

		exists, err := sess.Table(table).Where("org_id=? AND uid=?", orgId, uid).Get(&datasources.DataSource{})
		if err != nil {
			return "", err
		}

		if !exists {
			return uid, nil
		}
	}

	return "", datasources.ErrDataSourceFailedGenerateUniqueUid
}

var generateNewUid func() string = util.GenerateShortUID

func logDeprecatedInvalidDsUid(logger log.Logger, uid string, name string, action string, err error) {
	logger.Warn(
		"Invalid datasource uid. A valid uid is a combination of a-z, A-Z, 0-9 (alphanumeric), - (dash) and _ "+
			"(underscore) characters, maximum length 40. Invalid characters will be replaced by dashes.",
		"uid", uid, "action", action, "name", name, "error", err,
	)
}
