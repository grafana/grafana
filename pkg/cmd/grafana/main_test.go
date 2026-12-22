package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/tests/testbackend"
)

func TestMainApp_NoDuplicateSubcommands(t *testing.T) {
	app := MainApp(testbackend.Initialize, testbackend.InitializeModuleServer, testbackend.InitializeForCLI, testbackend.InitializeAPIServerFactory)
	found := map[string]bool{}
	for _, cmd := range app.Commands {
		require.False(t, found[cmd.Name], "command %q registered twice", cmd.Name)
		found[cmd.Name] = true
	}
}
