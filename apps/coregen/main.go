// Command coregen generates Grafana-owned groups. The plugin CLI also validates
// plugin identity and ownership, which do not apply to built-in API groups.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/grafana/grafana-plugin-sdk-go/tools/v3/codegen/cuekind"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: coregen app-directory")
	}
	dir, err := filepath.Abs(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	if err := generate(dir); err != nil {
		log.Fatal(err)
	}
}

func generate(dir string) error {
	source, err := cuekind.LoadCue(os.DirFS(filepath.Join(dir, "kinds")))
	if err != nil {
		return err
	}
	parser, err := cuekind.NewParser(source)
	if err != nil {
		return err
	}
	groups, err := parser.ParseTypes()
	if err != nil {
		return err
	}
	if len(groups) != 1 {
		return fmt.Errorf("expected one core group, got %d", len(groups))
	}
	const out = "pkg/apis"
	module := "github.com/grafana/grafana/apps/" + filepath.Base(dir)
	files, err := cuekind.ResourceGenerator(module, out).Generate(groups...)
	if err != nil {
		return err
	}
	api, err := cuekind.ManifestGoGenerator(cuekind.ManifestGoGeneratorConfig{
		Package:            "manifestdata",
		ManifestGoFilePath: "manifestdata",
		IncludeSchemas:     true,
		ProjectRepo:        module,
		GoGenPath:          out,
	}).Generate(groups...)
	if err != nil {
		return err
	}
	for _, file := range append(files, api...) {
		if err := write(filepath.Join(dir, out, file.RelativePath), file.Data); err != nil {
			return err
		}
	}
	return nil
}

func write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}
