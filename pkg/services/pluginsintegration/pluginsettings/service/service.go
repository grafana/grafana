package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"sync"
	"time"

	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/secrets"
	"github.com/grafana/grafana/pkg/storage/legacysql"
)

// maxJSONDataBytes is the MySQL TEXT size of plugin_setting.json_data and secure_json_data, used as the limit on all databases.
// Grafana's MySQL connection is not in strict mode, so a longer value is silently truncated and the row
// can no longer be read.
const maxJSONDataBytes = 65535

const pluginSettingTable = "plugin_setting"

func ProvideService(db db.DB,
	secretsService secrets.Service, //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature
) *Service {
	return NewService(legacysql.NewDatabaseProvider(db), secretsService)
}

// NewService stores plugin settings through dbProvider. Decrypted values are
// cached by request namespace and row ID, so dbProvider and secretsService may
// resolve the tenant from the request context.
//
// Updates take no row locks, so they also work where SELECT FOR UPDATE is
// unavailable. An update applies only if the row is unchanged since the same
// transaction read it, and otherwise fails with ErrPluginSettingConflict.
func NewService(dbProvider legacysql.LegacyDatabaseProvider,
	secretsService secrets.Service, //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature
) *Service {
	return &Service{
		db: dbProvider,
		decryptionCache: secureJSONDecryptionCache{
			cache: make(map[decryptionCacheKey]cachedDecryptedJSON),
		},
		secretsService: secretsService,
		logger:         log.New("pluginsettings"),
	}
}

type Service struct {
	db              legacysql.LegacyDatabaseProvider
	decryptionCache secureJSONDecryptionCache
	secretsService  secrets.Service //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature

	logger log.Logger
}

type cachedDecryptedJSON struct {
	updated   time.Time
	encrypted map[string][]byte
	json      map[string]string
}

// decryptionCacheKey includes the namespace because row IDs repeat across
// tenants' databases.
type decryptionCacheKey struct {
	namespace string
	id        int64
}

type secureJSONDecryptionCache struct {
	cache map[decryptionCacheKey]cachedDecryptedJSON
	sync.Mutex
}

func (s *Service) GetPluginSettings(ctx context.Context, args *pluginsettings.GetArgs) ([]*pluginsettings.InfoDTO, error) {
	ps, err := s.getPluginSettingsInfo(ctx, args.OrgID)
	if err != nil {
		return nil, err
	}

	result := make([]*pluginsettings.InfoDTO, 0, len(ps))
	for _, p := range ps {
		result = append(result, &pluginsettings.InfoDTO{
			OrgID:         p.OrgID,
			PluginID:      p.PluginID,
			PluginVersion: p.PluginVersion,
			Enabled:       p.Enabled,
		})
	}

	return result, nil
}

func (s *Service) GetPluginSettingByPluginID(ctx context.Context, args *pluginsettings.GetByPluginIDArgs) (*pluginsettings.DTO, error) {
	query := &pluginsettings.GetPluginSettingByIdQuery{
		OrgId:    args.OrgID,
		PluginId: args.PluginID,
	}

	err := s.getPluginSettingById(ctx, query)
	if err != nil {
		return nil, err
	}

	return &pluginsettings.DTO{
		ID:             query.Result.Id,
		OrgID:          query.Result.OrgId,
		PluginID:       query.Result.PluginId,
		PluginVersion:  query.Result.PluginVersion,
		JSONData:       query.Result.JsonData,
		SecureJSONData: query.Result.SecureJsonData,
		Enabled:        query.Result.Enabled,
		Updated:        query.Result.Updated,
	}, nil
}

func (s *Service) UpdatePluginSetting(ctx context.Context, args *pluginsettings.UpdateArgs) error {
	if err := validateStoredSize("jsonData", args.JSONData); err != nil {
		return err
	}

	// An empty value removes the key. Storing it encrypted would leave ciphertext that
	// can't be told apart from a set secret without decrypting it.
	toEncrypt := make(map[string]string, len(args.SecureJSONData))
	var removed []string
	for k, v := range args.SecureJSONData {
		if v == "" {
			removed = append(removed, k)
			continue
		}
		toEncrypt[k] = v
	}

	encryptedSecureJsonData, err := s.secretsService.EncryptJsonData(ctx, toEncrypt, secrets.WithoutScope())
	if err != nil {
		return err
	}

	return s.updatePluginSetting(ctx, &pluginsettings.UpdatePluginSettingCmd{
		Enabled:                 args.Enabled,
		JsonData:                args.JSONData,
		SecureJsonData:          args.SecureJSONData,
		PluginVersion:           args.PluginVersion,
		PluginId:                args.PluginID,
		OrgId:                   args.OrgID,
		EncryptedSecureJsonData: encryptedSecureJsonData,
		RemovedSecureJsonKeys:   removed,
	})
}

func (s *Service) UpdatePluginSettingPluginVersion(ctx context.Context, args *pluginsettings.UpdatePluginVersionArgs) error {
	return s.updatePluginSettingVersion(ctx, &pluginsettings.UpdatePluginSettingVersionCmd{
		PluginVersion: args.PluginVersion,
		PluginId:      args.PluginID,
		OrgId:         args.OrgID,
	})
}

func (s *Service) DecryptedValues(ctx context.Context, ps *pluginsettings.DTO) map[string]string {
	s.decryptionCache.Lock()
	defer s.decryptionCache.Unlock()

	key := decryptionCacheKey{namespace: request.NamespaceValue(ctx), id: ps.ID}
	// Updated has second precision in the database, so two writes in the same second
	// have the same Updated. Encryption is not deterministic, so compare the
	// ciphertext too.
	if item, present := s.decryptionCache.cache[key]; present && ps.Updated.Equal(item.updated) &&
		maps.EqualFunc(item.encrypted, ps.SecureJSONData, bytes.Equal) {
		return item.json
	}

	json, err := s.secretsService.DecryptJsonData(ctx, ps.SecureJSONData)
	if err != nil {
		s.logger.Error("Failed to decrypt secure json data", "error", err)
		return map[string]string{}
	}

	s.decryptionCache.cache[key] = cachedDecryptedJSON{
		updated:   ps.Updated,
		encrypted: maps.Clone(ps.SecureJSONData),
		json:      json,
	}

	return json
}

func (s *Service) getPluginSettingsInfo(ctx context.Context, orgID int64) ([]*pluginsettings.PluginSettingInfo, error) {
	helper, err := s.db(ctx)
	if err != nil {
		return nil, err
	}

	sql := `SELECT org_id, plugin_id, enabled, plugin_version FROM ` + helper.Table(pluginSettingTable) + ` `
	params := make([]any, 0)

	if orgID != 0 {
		sql += "WHERE org_id=?"
		params = append(params, orgID)
	}

	var rslt []*pluginsettings.PluginSettingInfo
	err = helper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		return sess.SQL(sql, params...).Find(&rslt)
	})
	if err != nil {
		return nil, err
	}

	return rslt, nil
}

func (s *Service) getPluginSettingById(ctx context.Context, query *pluginsettings.GetPluginSettingByIdQuery) error {
	helper, err := s.db(ctx)
	if err != nil {
		return err
	}
	return helper.DB.WithDbSession(ctx, func(sess *db.Session) error {
		pluginSetting := pluginsettings.PluginSetting{OrgId: query.OrgId, PluginId: query.PluginId}
		has, err := sess.Table(helper.Table(pluginSettingTable)).Get(&pluginSetting)
		if err != nil {
			return err
		} else if !has {
			return pluginsettings.ErrPluginSettingNotFound
		}
		query.Result = &pluginSetting
		return nil
	})
}

func (s *Service) updatePluginSetting(ctx context.Context, cmd *pluginsettings.UpdatePluginSettingCmd) error {
	helper, err := s.db(ctx)
	if err != nil {
		return err
	}
	return helper.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		var pluginSetting pluginsettings.PluginSetting

		exists, err := sess.Table(helper.Table(pluginSettingTable)).Where("org_id=? and plugin_id=?", cmd.OrgId, cmd.PluginId).Get(&pluginSetting)
		if err != nil {
			return err
		}
		if !exists {
			now := nextUpdated(time.Time{})
			pluginSetting = pluginsettings.PluginSetting{
				PluginId:       cmd.PluginId,
				OrgId:          cmd.OrgId,
				Enabled:        cmd.Enabled,
				JsonData:       cmd.JsonData,
				PluginVersion:  cmd.PluginVersion,
				SecureJsonData: cmd.EncryptedSecureJsonData,
				Created:        now,
				Updated:        now,
			}

			// add state change event on commit success
			sess.PublishAfterCommit(&pluginsettings.PluginStateChangedEvent{
				PluginId: cmd.PluginId,
				OrgId:    cmd.OrgId,
				Enabled:  cmd.Enabled,
			})

			if err := validateStoredSize("secureJsonData", pluginSetting.SecureJsonData); err != nil {
				return err
			}

			return insertPluginSetting(sess, helper, &pluginSetting)
		}

		if pluginSetting.SecureJsonData == nil {
			pluginSetting.SecureJsonData = map[string][]byte{}
		}
		maps.Copy(pluginSetting.SecureJsonData, cmd.EncryptedSecureJsonData)
		for _, k := range cmd.RemovedSecureJsonKeys {
			delete(pluginSetting.SecureJsonData, k)
		}
		if err := validateStoredSize("secureJsonData", pluginSetting.SecureJsonData); err != nil {
			return err
		}

		// add state change event on commit success
		if pluginSetting.Enabled != cmd.Enabled {
			sess.PublishAfterCommit(&pluginsettings.PluginStateChangedEvent{
				PluginId: cmd.PluginId,
				OrgId:    cmd.OrgId,
				Enabled:  cmd.Enabled,
			})
		}

		read := pluginSetting.Updated
		pluginSetting.Enabled = cmd.Enabled
		pluginSetting.JsonData = cmd.JsonData
		pluginSetting.PluginVersion = cmd.PluginVersion
		// Without secure changes the map read above is not written: that could
		// overwrite a secure value another request committed in the meantime.
		writeSecure := len(cmd.EncryptedSecureJsonData) > 0 || len(cmd.RemovedSecureJsonKeys) > 0
		return updateReadPluginSetting(sess, helper, &pluginSetting, read, writeSecure)
	})
}

// insertPluginSetting reports a concurrent insert of the same setting, which
// violates the (org_id, plugin_id) unique index, as a conflict.
func insertPluginSetting(sess *db.Session, helper *legacysql.LegacyDatabaseHelper, ps *pluginsettings.PluginSetting) error {
	_, err := sess.Table(helper.Table(pluginSettingTable)).UseBool("enabled").Insert(ps)
	if err != nil && helper.DB.GetDialect().IsUniqueConstraintViolation(err) {
		return pluginsettings.ErrPluginSettingConflict.Errorf("plugin setting %s was created concurrently: %w", ps.PluginId, err)
	}
	return err
}

// updateReadPluginSetting writes ps only if the row is still at the updated
// time read, so a write committed in between is reported, not overwritten.
// writeSecure also writes secure_json_data, including an empty map after the
// last secure value is removed.
func updateReadPluginSetting(sess *db.Session, helper *legacysql.LegacyDatabaseHelper, ps *pluginsettings.PluginSetting, read time.Time, writeSecure bool) error {
	ps.Updated = nextUpdated(read)
	// Empty values keep the stored ones, as a struct update does. The columns
	// are listed because UseBool("enabled") would also make enabled a condition.
	cols := []string{"enabled", "updated"}
	if len(ps.JsonData) > 0 {
		cols = append(cols, "json_data")
	}
	if writeSecure {
		cols = append(cols, "secure_json_data")
	}
	if ps.PluginVersion != "" {
		cols = append(cols, "plugin_version")
	}
	affected, err := sess.Table(helper.Table(pluginSettingTable)).ID(ps.Id).
		Cols(cols...).
		Update(ps, &pluginsettings.PluginSetting{Updated: read})
	if err != nil {
		return err
	}
	if affected == 0 {
		return pluginsettings.ErrPluginSettingConflict.Errorf("plugin setting %s changed after it was read", ps.PluginId)
	}
	return nil
}

// nextUpdated returns the updated time for a write that replaces a row last
// updated at prev. The column stores whole seconds, so the time is truncated
// and moved past prev: every write then changes it, which the conflict check
// and the settings resource version rely on.
func nextUpdated(prev time.Time) time.Time {
	now := time.Now().Truncate(time.Second)
	if !now.After(prev) {
		return prev.Truncate(time.Second).Add(time.Second)
	}
	return now
}

func (s *Service) updatePluginSettingVersion(ctx context.Context, cmd *pluginsettings.UpdatePluginSettingVersionCmd) error {
	helper, err := s.db(ctx)
	if err != nil {
		return err
	}
	return helper.DB.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		_, err := sess.Exec("UPDATE "+helper.Table(pluginSettingTable)+" SET plugin_version=? WHERE org_id=? AND plugin_id=?", cmd.PluginVersion, cmd.OrgId, cmd.PluginId)
		return err
	})
}

func validateStoredSize(field string, data any) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("failed to encode plugin settings: %w", err)
	}
	if len(encoded) > maxJSONDataBytes {
		return pluginsettings.NewDataTooLargeError(field, len(encoded), maxJSONDataBytes)
	}
	return nil
}
