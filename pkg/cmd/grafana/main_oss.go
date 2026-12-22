//go:build !enterprise && !pro

package main

import (
	"fmt"
	"os"

	"github.com/fatih/color"

	"github.com/grafana/grafana/pkg/server"
	"github.com/grafana/grafana/pkg/server/bootstrap/wire"
)

func main() {
	app := MainApp(wire.Initialize, server.InitializeModuleServer, wire.InitializeForCLI, wire.InitializeAPIServerFactory)

	if err := app.Run(os.Args); err != nil {
		fmt.Printf("%s: %s %s\n", color.RedString("Error"), color.RedString("✗"), err)
		os.Exit(1)
	}

	os.Exit(0)
}
