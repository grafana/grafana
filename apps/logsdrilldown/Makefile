include ../sdk.mk

.PHONY: generate # Run grafana-plugin-sdk-go/v3 code generation
generate: install-plugin-sdk
	@rm -rf ./pkg/apis ./plugin/src/generated
	@$(PLUGIN_SDK_BIN) generate --source=./kinds/
	@$(MAKE) update-plugin-sdk
