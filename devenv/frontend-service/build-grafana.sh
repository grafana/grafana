#!/bin/bash

# Support running this file from tilt (where the cwd is devenv/frontend-service), or directly from the root
if [[ -f build-grafana.sh ]]; then
  cd ../../
fi

# The docker container, even on macOS, is linux, so we need to cross-compile
# on macOS hosts to work on linux.
if [[ "$(uname)" == "Darwin" ]]; then
  echo "Setting up cross-compilation environment for macOS"
  export CGO_ENABLED=0
  export GOOS=linux
  export GOARCH=arm64
fi

# Need to build version into the binary so plugin compatibility works correctly
VERSION=$(jq -r .version package.json)

output="$PWD/devenv/frontend-service/build/grafana"
args=(-v -ldflags "-X main.version=${VERSION}" -gcflags "all=-N -l" -o "$output")
if [[ -f local/enterprise.enabled ]]; then
  cd "${ENTERPRISE_DIR:-../grafana-enterprise}" || exit 1
  go build "${args[@]}" -tags enterprise ./cmd/grafana-enterprise
else
  go build "${args[@]}" ./pkg/cmd/grafana
fi
