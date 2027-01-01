# Generates the API groups that plugin.cue declares, from CUE and from Go types.
PLUGIN_SDK_VERSION = v3.0.0-alpha.8.0.20270101161820-0e82ee625bf7

.PHONY: generate
generate:
	@GOWORK=off go run github.com/grafana/grafana-plugin-sdk-go/tools/v3/cmd/grafana-plugin-sdk@$(PLUGIN_SDK_VERSION) generate
