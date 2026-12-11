package setting

import (
	"gopkg.in/ini.v1"

	"github.com/grafana/grafana/pkg/util"
)

type MeticulousSettings struct {
	AllowedNamespaces []string
	Enabled           bool
	Production        bool
	RecordingToken    string
}

func (cfg *Cfg) readMeticulousSettings(file *ini.File) {
	section := file.Section("meticulous")
	cfg.Meticulous = MeticulousSettings{
		AllowedNamespaces: util.SplitString(section.Key("allowed_namespaces").String()),
		Enabled:           section.Key("enabled").MustBool(false),
		Production:        section.Key("production").MustBool(true),
		RecordingToken:    section.Key("recording_token").String(),
	}
}
