#!/bin/bash

# Generate app_manifests.go file

set -e

# Use gawk if available, otherwise fall back to awk
if command -v gawk &> /dev/null; then
    AWK=gawk
else
    AWK=awk
fi

OUTPUT_FILE="pkg/storage/unified/resource/app_manifests.go"
TEMP_FILE=$(mktemp)

# External app manifests: apps whose code lives in another Go module (a
# different repo), so they are not discoverable under ./apps. One line per
# package exposing `func LocalManifest() app.Manifest`, as: <alias> <import-path>
EXTERNAL_MANIFESTS="
alerting_historian github.com/grafana/alerting/apps/historian/pkg/apis
"

# Manifest packages under ./apps that are deliberately not registered, one
# package directory per line.
EXCLUDED_MANIFESTS="
apps/alerting/alertenrichment/pkg/generated/manifestdata
apps/scope/pkg/apis/manifestdata
"

# Find all paths and store them
find apps -name '*.go' 2>/dev/null | \
  xargs grep -H -e 'func LocalManifest() app.Manifest' -e 'func Group() sdkmanifest.GroupDefinition' 2>/dev/null | \
  excluded="$EXCLUDED_MANIFESTS" $AWK '
  BEGIN { n = split(ENVIRON["excluded"], lines, "\n"); for (i = 1; i <= n; i++) if (lines[i] != "") skip[lines[i]] = 1 }
  {
    split($1, fields, ":")
    path = fields[1]
    sub(/\/[^\/]+\.go$/, "", path)
    if (path in skip) next
    if (path ~ /^apps\/.+\/pkg/) {
      print path, ($2 == "Group()" ? "core" : "app")
    }
  }' | sort > "$TEMP_FILE"

# Start generating the file
cat > "$OUTPUT_FILE" << 'HEADER'
package resource

// Generated: edits are overwritten. To add a manifest that is compiled into a
// distribution but lives outside apps/, see RegisterAppManifest.

//go:generate sh -c "cd ../../../.. && bash pkg/storage/unified/resource/generate_manifests.sh"

import (
	"github.com/grafana/grafana-app-sdk/app"

	"github.com/grafana/grafana/pkg/apimachinery/manifestcompat"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
HEADER

# Generate imports with duplicate handling
$AWK '{
  path = $1
  if (path ~ /^apps\/.+\/pkg/) {
    pkg = path
    sub(/^apps\//, "", pkg)
    sub(/\/pkg.*/, "", pkg)
    gsub("/", "_", pkg)

    # Handle duplicates by adding numeric suffix
    if (pkg in seen) {
      suffix = seen[pkg]
      seen[pkg] = suffix + 1
      pkg = pkg suffix
    } else {
      seen[pkg] = 1
    }

    # Store the mapping for later use in function calls
    pkg_map[path] = pkg

    print "\t" pkg " \"github.com/grafana/grafana/" path "\""
  }
}' "$TEMP_FILE" >> "$OUTPUT_FILE"

echo "$EXTERNAL_MANIFESTS" | $AWK 'NF { print "\t" $1 " \"" $2 "\"" }' >> "$OUTPUT_FILE"

# Close imports and start function
cat >> "$OUTPUT_FILE" << 'MIDDLE'
)

func generatedAppManifests() []*app.ManifestData {
	// TODO: don't use hardcoded list of manifests when possible.
	return []*app.ManifestData{
MIDDLE

# Generate manifest calls with same duplicate handling
$AWK '{
  path = $1
  if (path ~ /^apps\/.+\/pkg/) {
    pkg = path
    sub(/^apps\//, "", pkg)
    sub(/\/pkg.*/, "", pkg)
    gsub("/", "_", pkg)

    # Handle duplicates by adding numeric suffix (same logic as above)
    if (pkg in seen) {
      suffix = seen[pkg]
      seen[pkg] = suffix + 1
      pkg = pkg suffix
    } else {
      seen[pkg] = 1
    }

    if ($2 == "core")
      print "\t\tcoreManifest(" pkg ".Group()),"
    else
      print "\t\t" pkg ".LocalManifest().ManifestData,"
  }
}' "$TEMP_FILE" >> "$OUTPUT_FILE"

echo "$EXTERNAL_MANIFESTS" | $AWK 'NF { print "\t\t" $1 ".LocalManifest().ManifestData," }' >> "$OUTPUT_FILE"

# Close function
cat >> "$OUTPUT_FILE" << 'FOOTER'
	}
}

func coreManifest(group manifest.GroupDefinition) *app.ManifestData {
	md, err := manifestcompat.CoreAppManifest(group)
	if err != nil {
		panic(err)
	}
	return md
}
FOOTER

rm -f "$TEMP_FILE"

# gofmt sorts imports by path, placing external manifests in their correct
# position relative to the local github.com/grafana/grafana ones.
gofmt -w "$OUTPUT_FILE"

echo "Generated $OUTPUT_FILE"
