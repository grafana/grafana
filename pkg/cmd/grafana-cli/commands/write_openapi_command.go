package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest/manifestio"
	sdkopenapi "github.com/grafana/grafana-plugin-sdk-go/v3/openapi"
	"github.com/grafana/grafana-plugin-sdk-go/v3/routes"
	"github.com/grafana/grafana/pkg/cmd/grafana-cli/logger"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/urfave/cli/v2"
	"k8s.io/kube-openapi/pkg/spec3"
)

// writeOpenAPICommand renders the manifest with the same plugin SDK
// renderer as the live server, including all eligible built-in routes.
func writeOpenAPICommand(c *cli.Context) error {
	target, output, version, err := writeOpenAPIArgs(c)
	if err != nil {
		return cli.Exit(err.Error(), 1)
	}

	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return cli.Exit(fmt.Sprintf("%s is a directory; pass the manifest file inside it", target), 1)
	}
	specs, err := openAPISpecs(c, target)
	if err != nil {
		return err
	}
	if len(specs) == 0 {
		return fmt.Errorf("manifest %q has no served versions", target)
	}
	if version != "" {
		var matches []openAPISpec
		for _, spec := range specs {
			if version == spec.version || version == spec.group+"/"+spec.version {
				matches = append(matches, spec)
			}
		}
		switch len(matches) {
		case 0:
			return fmt.Errorf("manifest %q does not serve version %q", target, version)
		case 1:
			oas, err := matches[0].build()
			if err != nil {
				return err
			}
			if output == "" {
				return writeSpecTo(c.App.Writer, oas)
			}
			return writeSpecFile(output, oas)
		default:
			return fmt.Errorf("multiple groups serve %q, select one with --api-version <group>/<version>", version)
		}
	}
	if output == "" {
		return cli.Exit("pass -o <directory> to write all versions, or select one with --api-version", 1)
	}
	if err := ensureOutputDir(output); err != nil {
		return err
	}
	for _, spec := range specs {
		oas, err := spec.build()
		if err != nil {
			return err
		}
		if err := writeSpecFile(filepath.Join(output, spec.group+"-"+spec.version+".json"), oas); err != nil {
			return err
		}
	}
	return nil
}

type openAPISpec struct {
	group, version string
	build          func() (*spec3.OpenAPI, error)
}

func openAPISpecs(c *cli.Context, target string) ([]openAPISpec, error) {
	var specs []openAPISpec
	// Render native groups directly. The app SDK cannot represent every hook
	// or the settings health and query contracts.
	if filepath.Base(target) == "plugin.api.json" {
		file, err := os.Open(target) // #nosec G304 -- operator-selected manifest.
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		pm, err := manifestio.Read(file)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", target, err)
		}
		for _, group := range pm.APIs {
			opts := sdkopenapi.BuildOptions{
				PluginID: pm.ID, PluginVersion: pm.Version, Description: pm.Description, BuildVersion: setting.BuildVersion,
				ReportRouteProblem: func(problem routes.Problem) {
					_, _ = fmt.Fprintf(c.App.ErrWriter, "Warning: skipping OpenAPI route in %s: %s\n", group.Group, problem.Error())
				},
			}
			for _, v := range sdkopenapi.ServedVersions(&group) {
				specs = append(specs, openAPISpec{group.Group, v, func() (*spec3.OpenAPI, error) { return pluginroute.BuildGroupOpenAPI(&group, v, opts) }})
			}
		}
		return specs, nil
	}
	plugin, err := loadOpenAPIManifest(c.Context, target)
	if err != nil {
		return nil, err
	}
	opts := pluginroute.OpenAPIOptions{PluginInfo: plugin.JSONData.Info, BuildVersion: setting.BuildVersion}
	for _, m := range plugin.Manifests {
		group, err := definition.GroupFromAppManifest(m)
		if err != nil {
			return nil, err
		}
		if err := pluginroute.ValidateManifest(plugin.JSONData.ID, group); err != nil {
			return nil, err
		}
		for _, v := range pluginroute.ServedVersions(group) {
			specs = append(specs, openAPISpec{group.Group, v, func() (*spec3.OpenAPI, error) { return pluginroute.BuildOpenAPI(plugin.JSONData.ID, group, v, opts) }})
		}
	}
	return specs, nil
}

// ensureOutputDir prepares the directory the per-version specs are written to.
// A path that names a file is refused rather than turned into a directory: it
// is a caller who meant to write one version and did not say which.
func ensureOutputDir(path string) error {
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return cli.Exit(fmt.Sprintf("%s is a file; pass a directory to write every version", path), 1)
	}
	if strings.HasSuffix(path, ".json") {
		return cli.Exit(fmt.Sprintf("%s names a file; pass a directory to write every version, or select one with --api-version", path), 1)
	}
	return os.MkdirAll(path, 0o750)
}

func writeSpecFile(path string, oas *spec3.OpenAPI) error {
	f, err := os.Create(path) // #nosec G304 -- a path the operator typed
	if err != nil {
		return err
	}
	if err := writeSpecTo(f, oas); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	logger.Infof("Wrote %s for %s\n", path, oas.Info.Title)
	return nil
}

// writeSpecTo encodes the spec the way a file that people read and diff wants
// it: indented, and without escaping the angle brackets that fill Kubernetes
// descriptions.
func writeSpecTo(w io.Writer, oas *spec3.OpenAPI) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(oas)
}

// writeOpenAPIArgs reads the target and the output path off the command line.
// The output is also read out of the positional arguments because flag parsing
// stops at the first one, and `write-openapi <target> -o spec.json` is the
// natural way to type this.
func writeOpenAPIArgs(c *cli.Context) (target, output, version string, err error) {
	output, version = c.String("output"), c.String("api-version")
	for _, name := range []string{"output", "api-version"} {
		if c.IsSet(name) && c.String(name) == "" {
			return "", "", "", fmt.Errorf("missing value for --%s", name)
		}
	}
	args := c.Args().Slice()
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, hasValue := strings.Cut(arg, "=")
		switch name {
		case "-o", "--output", "--api-version":
			if !hasValue {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
					return "", "", "", fmt.Errorf("missing value for %s", name)
				}
				i++
				value = args[i]
			}
			if value == "" {
				return "", "", "", fmt.Errorf("missing value for %s", name)
			}
			if name == "--api-version" {
				version = value
			} else {
				output = value
			}
		default:
			if strings.HasPrefix(arg, "-") {
				return "", "", "", fmt.Errorf("unknown flag %q", arg)
			}
			if target != "" {
				return "", "", "", fmt.Errorf("unexpected argument %q", arg)
			}
			target = arg
		}
	}
	if target == "" {
		return "", "", "", fmt.Errorf("expected a manifest file as the first argument")
	}
	return target, output, version, nil
}
