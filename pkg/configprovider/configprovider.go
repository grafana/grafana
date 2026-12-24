package configprovider

import (
	"context"
	"regexp"

	"gopkg.in/ini.v1"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/setting"
)

type ConfigProvider interface {
	Get(context.Context) (*setting.Cfg, error)
	GetSections(context.Context, ...string) (*ini.File, error)
}

type OSSConfigProvider struct {
	Cfg *setting.Cfg
	log log.Logger
}

func ProvideService(cfg *setting.Cfg) (ConfigProvider, error) {
	return &OSSConfigProvider{Cfg: cfg, log: log.New("configprovider")}, nil
}

func (c *OSSConfigProvider) Get(_ context.Context) (*setting.Cfg, error) {
	c.log.Debug("OSSConfigProvider Get")
	return c.Cfg, nil
}

func (c *OSSConfigProvider) GetSections(_ context.Context, sections ...string) (*ini.File, error) {
	c.log.Debug("OSSConfigProvider GetSections")

	result := ini.Empty()
	copiedDefaults := result.Section("")
	for _, section := range sections {
		src, _ := c.Cfg.Raw.GetSection(section)
		if src == nil {
			continue
		}
		dst, err := result.NewSection(src.Name())
		if err != nil {
			return nil, err
		}
		defaults := c.Cfg.Raw.Section("")
		for _, key := range src.Keys() {
			if _, err := dst.NewKey(key.Name(), key.Value()); err != nil {
				return nil, err
			}
			if err := copyReferencedDefaults(src, key, defaults, copiedDefaults); err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

var iniReference = regexp.MustCompile(`%\(([^)]+)\)s`)

// Keep references intact for later overrides. INI falls back to DEFAULT for
// missing keys and for keys that refer to their own name.
func copyReferencedDefaults(section *ini.Section, key *ini.Key, defaults, copied *ini.Section) error {
	for _, reference := range iniReference.FindAllStringSubmatch(key.Value(), -1) {
		name := reference[1]
		if section != defaults {
			if local, _ := section.GetKey(name); local != nil && local != key {
				continue
			}
		}
		if copied.HasKey(name) {
			continue
		}
		fallback, err := defaults.GetKey(name)
		if err != nil {
			continue
		}
		if _, err := copied.NewKey(name, fallback.Value()); err != nil {
			return err
		}
		if err := copyReferencedDefaults(defaults, fallback, defaults, copied); err != nil {
			return err
		}
	}
	return nil
}
