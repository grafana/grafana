APP_SDK_VERSION = v0.68.1
APP_SDK_DIR     = $(shell go env GOPATH)/bin/app-sdk-$(APP_SDK_VERSION)
APP_SDK_BIN     = $(APP_SDK_DIR)/grafana-app-sdk


.PHONY: install-app-sdk
install-app-sdk: echodir $(APP_SDK_BIN) ## Install the Grafana App SDK

.PHONY: echodir

$(APP_SDK_BIN):
	@echo "Installing Grafana App SDK version $(APP_SDK_VERSION)"
	@mkdir -p $(APP_SDK_DIR)
	# The only way to install specific versions of binaries using `go install`
	# is by setting GOBIN to the directory you want to install the binary to.
	GOBIN=$(APP_SDK_DIR) go install github.com/grafana/grafana-app-sdk/cmd/grafana-app-sdk@$(APP_SDK_VERSION)
	@touch $@

.PHONY: update-app-sdk
update-app-sdk: ## Update the Grafana App SDK dependency in go.mod
	@pwd
	go get github.com/grafana/grafana-app-sdk@$(APP_SDK_VERSION)
	go mod tidy

# Apps whose code comes from grafana-plugin-sdk-go/v3's generator use its CLI,
# from the tools module at the version of the runtime module they require.
PLUGIN_SDK_VERSION = v3.0.0-alpha.3
PLUGIN_SDK_DIR     = $(shell go env GOPATH)/bin/grafana-plugin-sdk-$(PLUGIN_SDK_VERSION)
PLUGIN_SDK_BIN     = $(PLUGIN_SDK_DIR)/grafana-plugin-sdk

.PHONY: install-plugin-sdk
install-plugin-sdk: $(PLUGIN_SDK_BIN) ## Install the grafana-plugin-sdk-go/v3 CLI

$(PLUGIN_SDK_BIN):
	@echo "Installing grafana-plugin-sdk-go/v3 tools version $(PLUGIN_SDK_VERSION)"
	@mkdir -p $(PLUGIN_SDK_DIR)
	GOWORK=off GOBIN=$(PLUGIN_SDK_DIR) go install github.com/grafana/grafana-plugin-sdk-go/tools/v3/cmd/grafana-plugin-sdk@$(PLUGIN_SDK_VERSION)
	@touch $@

.PHONY: update-plugin-sdk
update-plugin-sdk: ## Update the grafana-plugin-sdk-go/v3 dependency in go.mod
	@pwd
	go get github.com/grafana/grafana-plugin-sdk-go/v3@$(PLUGIN_SDK_VERSION)
	go mod tidy
