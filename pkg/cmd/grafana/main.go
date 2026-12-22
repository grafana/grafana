package main

import (
	"fmt"
	"os"

	// Fallback IANA time zone database for hosts without one, such as Windows.
	_ "time/tzdata"

	"github.com/urfave/cli/v2"

	gcli "github.com/grafana/grafana/pkg/cmd/grafana-cli/commands"
	"github.com/grafana/grafana/pkg/cmd/grafana-server/commands"
	_ "github.com/grafana/grafana/pkg/operators"
	"github.com/grafana/grafana/pkg/server/bootstrap"
	"github.com/grafana/grafana/pkg/services/apiserver/standalone"
)

// The following variables cannot be constants, since they can be overridden through the -X link flag
var version = "10.2.0"
var commit = bootstrap.DefaultCommitValue
var enterpriseCommit = bootstrap.DefaultCommitValue
var buildBranch = "main"
var buildstamp string

func MainApp(initialize bootstrap.ServerInitializer, moduleInitialize bootstrap.ModuleServerInitializer, cliInitialize gcli.RunnerInitializer, apiFactory func() (standalone.APIServerFactory, error)) *cli.App {
	buildInfo := standalone.BuildInfo{
		Version:          version,
		Commit:           commit,
		EnterpriseCommit: enterpriseCommit,
		BuildBranch:      buildBranch,
		BuildStamp:       buildstamp,
	}

	deps := commands.ServerDeps{
		Initialize:       initialize,
		ModuleInitialize: moduleInitialize,
		IsEnterprise:     false,
	}

	app := &cli.App{
		Name:  "grafana",
		Usage: "Grafana server and command line interface",
		Authors: []*cli.Author{
			{
				Name:  "Grafana Project",
				Email: "hello@grafana.com",
			},
		},
		Version: version,
		Commands: []*cli.Command{
			gcli.CLICommand(version, cliInitialize),
			commands.ServerCommand(buildInfo, deps),
		},
		CommandNotFound:      cmdNotFound,
		EnableBashCompletion: true,
	}

	// Set the global build info
	bootstrap.SetBuildInfo(buildInfo, "", deps.IsEnterprise)

	// Add the enterprise command line to build an api server
	f, err := apiFactory()
	if err == nil {
		cmd := f.GetCLICommand(buildInfo)
		if cmd != nil {
			app.Commands = append(app.Commands, cmd)
		}
	}

	return app
}

func cmdNotFound(c *cli.Context, command string) {
	fmt.Printf(
		"%s: '%s' is not a %s command. See '%s --help'.\n",
		c.App.Name,
		command,
		c.App.Name,
		os.Args[0],
	)
	os.Exit(1)
}
