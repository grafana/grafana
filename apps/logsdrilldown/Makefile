include ../sdk.mk

.PHONY: generate # Run Grafana App SDK code generation
generate: install-app-sdk update-app-sdk
	@$(APP_SDK_BIN) generate --source=./kinds/

# The v3 app's types, in pkg/v3apis, come from grafana-plugin-sdk-go/v3's
# generator. Build it from the SDK's tools module:
#   go -C <grafana-plugin-sdk-go>/tools build -o <dir>/grafana-plugin-sdk ./cmd/grafana-plugin-sdk
PLUGIN_SDK_BIN ?= grafana-plugin-sdk

.PHONY: generate-v3 # Run grafana-plugin-sdk-go/v3 code generation
generate-v3:
	@$(PLUGIN_SDK_BIN) generate --source=./kinds/ --config=configV3
	@rm -rf ./.v3-ts
