include ../sdk.mk

.PHONY: generate # Run Grafana App SDK code generation
generate: install-app-sdk update-app-sdk
	@$(APP_SDK_BIN) generate --source=./kinds/

	@# Remove generated files for v1alpha1 since it's a thin wrapper around v1
	@rm -f ./pkg/apis/preferences/v1alpha1/preferences_client_gen.go
	@rm -f ./pkg/apis/preferences/v1alpha1/preferences_codec_gen.go
	@rm -f ./pkg/apis/preferences/v1alpha1/preferences_object_gen.go
	@rm -f ./pkg/apis/preferences/v1alpha1/preferences_schema_gen.go
	@rm -f ./pkg/apis/preferences/v1alpha1/preferences_spec_gen.go
	@rm -f ./pkg/apis/preferences/v1alpha1/client_gen.go
	@echo "Removed generated v1alpha1 files (v1alpha1 is a thin wrapper around v1)"

# The v3 app's types, in pkg/v3apis, come from grafana-plugin-sdk-go/v3's
# generator. Build it from the SDK's tools module:
#   go -C <grafana-plugin-sdk-go>/tools build -o <dir>/grafana-plugin-sdk ./cmd/grafana-plugin-sdk
# The v3 manifest serves v1alpha1 from its own kind, so its types are kept.
PLUGIN_SDK_BIN ?= grafana-plugin-sdk

.PHONY: generate-v3 # Run grafana-plugin-sdk-go/v3 code generation
generate-v3:
	@$(PLUGIN_SDK_BIN) generate --source=./kinds/ --config=configV3
