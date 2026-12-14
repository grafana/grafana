package pluginsettings

import (
	"context"
	"time"
)

type FakePluginSettings struct {
	Service

	Plugins map[string]*DTO
	// UpdateErr, when set, is returned by UpdatePluginSetting.
	UpdateErr error
}

// GetPluginSettings returns all Plugin Settings for the provided Org
func (ps *FakePluginSettings) GetPluginSettings(_ context.Context, _ *GetArgs) ([]*InfoDTO, error) {
	res := make([]*InfoDTO, 0, len(ps.Plugins))
	for _, dto := range ps.Plugins {
		res = append(res, &InfoDTO{
			PluginID:      dto.PluginID,
			OrgID:         dto.OrgID,
			Enabled:       dto.Enabled,
			PluginVersion: dto.PluginVersion,
		})
	}
	return res, nil
}

// GetPluginSettingByPluginID returns a Plugin Settings by Plugin ID
func (ps *FakePluginSettings) GetPluginSettingByPluginID(ctx context.Context, args *GetByPluginIDArgs) (*DTO, error) {
	if res, ok := ps.Plugins[args.PluginID]; ok {
		return res, nil
	}
	return nil, ErrPluginSettingNotFound
}

// UpdatePluginSetting updates a Plugin Setting
func (ps *FakePluginSettings) UpdatePluginSetting(ctx context.Context, args *UpdateArgs) error {
	if ps.UpdateErr != nil {
		return ps.UpdateErr
	}
	var secureData map[string][]byte
	if args.SecureJSONData != nil {
		secureData := map[string][]byte{}
		for k, v := range args.SecureJSONData {
			secureData[k] = ([]byte)(v)
		}
	}
	// save
	ps.Plugins[args.PluginID] = &DTO{
		ID:             int64(len(ps.Plugins)),
		OrgID:          args.OrgID,
		PluginID:       args.PluginID,
		PluginVersion:  args.PluginVersion,
		JSONData:       args.JSONData,
		SecureJSONData: secureData,
		Enabled:        args.Enabled,
		Updated:        time.Now(),
	}
	return nil
}

// UpdatePluginSettingPluginVersion updates a Plugin Setting's plugin version
func (ps *FakePluginSettings) UpdatePluginSettingPluginVersion(ctx context.Context, args *UpdatePluginVersionArgs) error {
	if res, ok := ps.Plugins[args.PluginID]; ok {
		res.PluginVersion = args.PluginVersion
		return nil
	}
	return ErrPluginSettingNotFound
}

// DecryptedValues returns the secureJSONData of the provided plugin setting. The fake
// does not encrypt, so the stored bytes are the plaintext.
func (ps *FakePluginSettings) DecryptedValues(_ context.Context, dto *DTO) map[string]string {
	values := make(map[string]string, len(dto.SecureJSONData))
	for k, v := range dto.SecureJSONData {
		values[k] = string(v)
	}
	return values
}
