package sources

import (
	"context"
	"io/fs"
	"path"
	"path/filepath"

	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/log"
)

// IOFSSource finds plugins in an fs.FS, such as an embed.FS. Unlike
// LocalSource, it does not nest child plugins under their parents.
type IOFSSource struct {
	basePath string
	fsys     fs.FS
	class    plugins.Class
	log      log.Logger
}

// NewIOFSSource returns a source that finds plugin.json files in fsys.
// basePath is the path that fsys stands for, and is used to build each
// plugin's Base().
func NewIOFSSource(class plugins.Class, basePath string, fsys fs.FS) *IOFSSource {
	return &IOFSSource{
		basePath: basePath,
		fsys:     fsys,
		class:    class,
		log:      log.New("iofs.source"),
	}
}

func (s *IOFSSource) PluginClass(_ context.Context) plugins.Class {
	return s.class
}

func (s *IOFSSource) DefaultSignature(_ context.Context, _ string) (plugins.Signature, bool) {
	if s.class == plugins.ClassCore {
		return plugins.Signature{Status: plugins.SignatureStatusInternal}, true
	}
	return plugins.Signature{}, false
}

func (s *IOFSSource) Discover(_ context.Context) ([]*plugins.FoundBundle, error) {
	var bundles []*plugins.FoundBundle
	err := s.walk(".", func(p string) error {
		jsonData, err := s.readPluginJSON(p)
		if err != nil {
			s.log.Warn("Skipping plugin loading as its plugin.json could not be read", "path", p, "error", err)
			return nil
		}

		dir := path.Dir(p)
		sub, err := fs.Sub(s.fsys, dir)
		if err != nil {
			return err
		}
		bundles = append(bundles, &plugins.FoundBundle{
			Primary: plugins.FoundPlugin{
				JSONData: jsonData,
				FS:       plugins.NewIOFS(filepath.Join(s.basePath, filepath.FromSlash(dir)), sub),
			},
		})
		return nil
	})
	return bundles, err
}

// walk calls fn for each plugin.json under dir. Like plugins.Walk, it only
// descends into dist when a directory has one, and skips node_modules.
func (s *IOFSSource) walk(dir string, fn func(pluginJSON string) error) error {
	entries, err := fs.ReadDir(s.fsys, dir)
	if err != nil {
		return err
	}

	for _, e := range entries {
		if e.IsDir() && e.Name() == "dist" {
			return s.walk(path.Join(dir, "dist"), fn)
		}
	}

	for _, e := range entries {
		p := path.Join(dir, e.Name())
		switch {
		case e.IsDir() && e.Name() == "node_modules":
		case e.IsDir():
			if err := s.walk(p, fn); err != nil {
				return err
			}
		case e.Name() == "plugin.json":
			if err := fn(p); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *IOFSSource) readPluginJSON(name string) (plugins.JSONData, error) {
	f, err := s.fsys.Open(name)
	if err != nil {
		return plugins.JSONData{}, err
	}
	defer func() {
		_ = f.Close()
	}()
	return plugins.ReadPluginJSON(f)
}
