package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/secrets"
)

// maxJSONDataBytes is the MySQL TEXT size of plugin_setting.json_data and secure_json_data, used as the limit on all databases.
// Grafana's MySQL connection is not in strict mode, so a longer value is silently truncated and the row
// can no longer be read.
const maxJSONDataBytes = 65535

func ProvideService(db db.DB,
	secretsService secrets.Service, //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature
) *Service {
	s := &Service{
		db: db,
		decryptionCache: secureJSONDecryptionCache{
			cache: make(map[int64]cachedDecryptedJSON),
		},
		secretsService: secretsService,
		logger:         log.New("pluginsettings"),
	}

	return s
}

type Service struct {
	db              db.DB
	decryptionCache secureJSONDecryptionCache
	secretsService  secrets.Service //nolint:staticcheck // SA1019: Legacy envelope encryption for single-tenant feature

	logger log.Logger
}

type cachedDecryptedJSON struct {
	updated   time.Time
	encrypted map[string][]byte
	json      map[string]string
}

type secureJSONDecryptionCache struct {
	cache map[int64]cachedDecryptedJSON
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

func (s *Service) DecryptedValues(ps *pluginsettings.DTO) map[string]string {
	s.decryptionCache.Lock()
	defer s.decryptionCache.Unlock()

	// Updated has second precision in the database, so two writes in the same second
	// have the same Updated. Encryption is not deterministic, so compare the
	// ciphertext too.
	if item, present := s.decryptionCache.cache[ps.ID]; present && ps.Updated.Equal(item.updated) &&
		maps.EqualFunc(item.encrypted, ps.SecureJSONData, bytes.Equal) {
		return item.json
	}

	json, err := s.secretsService.DecryptJsonData(context.Background(), ps.SecureJSONData)
	if err != nil {
		s.logger.Error("Failed to decrypt secure json data", "error", err)
		return map[string]string{}
	}

	s.decryptionCache.cache[ps.ID] = cachedDecryptedJSON{
		updated:   ps.Updated,
		encrypted: maps.Clone(ps.SecureJSONData),
		json:      json,
	}

	return json
}

func (s *Service) getPluginSettingsInfo(ctx context.Context, orgID int64) ([]*pluginsettings.PluginSettingInfo, error) {
	sql := `SELECT org_id, plugin_id, enabled, plugin_version FROM plugin_setting `
	params := make([]any, 0)

	if orgID != 0 {
		sql += "WHERE org_id=?"
		params = append(params, orgID)
	}

	var rslt []*pluginsettings.PluginSettingInfo
	err := s.db.WithDbSession(ctx, func(sess *db.Session) error {
		return sess.SQL(sql, params...).Find(&rslt)
	})
	if err != nil {
		return nil, err
	}

	return rslt, nil
}

func (s *Service) getPluginSettingById(ctx context.Context, query *pluginsettings.GetPluginSettingByIdQuery) error {
	return s.db.WithDbSession(ctx, func(sess *db.Session) error {
		pluginSetting := pluginsettings.PluginSetting{OrgId: query.OrgId, PluginId: query.PluginId}
		has, err := sess.Get(&pluginSetting)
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
	return s.db.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		var pluginSetting pluginsettings.PluginSetting

		exists, err := sess.Where("org_id=? and plugin_id=?", cmd.OrgId, cmd.PluginId).Get(&pluginSetting)
		if err != nil {
			return err
		}
		sess.UseBool("enabled")
		if !exists {
			pluginSetting = pluginsettings.PluginSetting{
				PluginId:       cmd.PluginId,
				OrgId:          cmd.OrgId,
				Enabled:        cmd.Enabled,
				JsonData:       cmd.JsonData,
				PluginVersion:  cmd.PluginVersion,
				SecureJsonData: cmd.EncryptedSecureJsonData,
				Created:        time.Now(),
				Updated:        time.Now(),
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

			_, err = sess.Insert(&pluginSetting)
			return err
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

		pluginSetting.Updated = time.Now()
		pluginSetting.Enabled = cmd.Enabled
		pluginSetting.JsonData = cmd.JsonData
		pluginSetting.PluginVersion = cmd.PluginVersion

		update := sess.ID(pluginSetting.Id)
		if len(cmd.EncryptedSecureJsonData) > 0 || len(cmd.RemovedSecureJsonKeys) > 0 {
			// xorm skips empty maps, so removing the last secure value would keep the old column.
			update = update.MustCols("secure_json_data")
		} else {
			// Without secure changes, writing the map read above could overwrite a secure value
			// that another request committed in the meantime.
			update = update.Omit("secure_json_data")
		}
		_, err = update.Update(&pluginSetting)
		return err
	})
}

func (s *Service) updatePluginSettingVersion(ctx context.Context, cmd *pluginsettings.UpdatePluginSettingVersionCmd) error {
	return s.db.WithTransactionalDbSession(ctx, func(sess *db.Session) error {
		_, err := sess.Exec("UPDATE plugin_setting SET plugin_version=? WHERE org_id=? AND plugin_id=?", cmd.PluginVersion, cmd.OrgId, cmd.PluginId)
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
