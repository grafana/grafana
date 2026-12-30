# write-openapi

Render OpenAPI v3 from `plugin.api.json` or an app-sdk manifest without starting Grafana, opening
a database, or launching the plugin backend. No Grafana configuration or installed
plugin is required.

```bash
grafana cli write-openapi ./plugin.api.json -o ./openapi
```

This writes one `<group>-<version>.json` file per served manifest version into the
output directory. For `plugin.api.json` this includes every declared group and
its served versions, including settings. The command reads the plugin ID,
description and version directly from the file.

Use `--api-version` to select a single file. If several groups serve the
same version, qualify it with its group.

```bash
grafana cli write-openapi ./plugin.api.json --api-version example.ext.grafana.app/v1 -o spec.json
```

Omit `-o` when selecting a version to write JSON to stdout. Without
`--api-version`, `-o` must name a directory. Flags may appear before or after the
manifest path. Installed plugin IDs are not accepted as targets.

For an app-sdk manifest, if `plugin.json` is beside the manifest, its ID, description, version, and build
metadata are included in the spec. Otherwise the manifest's `appName` supplies
the plugin ID. The API group always comes from the named manifest.

## Docker

Use an image containing this command and override its server entrypoint:

```bash
docker run --rm --entrypoint grafana --user "$(id -u):$(id -g)" \
  -v "$PWD:/work" -w /work grafana/grafana:<version> \
  cli write-openapi ./plugin.api.json -o ./openapi
```

Paths are relative to the container's working directory. The output appears in
the mounted host directory.

## Output

JSON is indented two spaces, with `<`, `>`, and `&` left unescaped. The CLI and
the live handler share the plugin SDK OpenAPI renderer.
Generated specs enable search, trash, and hybrid route registration; per-kind
eligibility rules still apply.

See [pluginroute](../../../services/pluginsintegration/pluginroute/README.md#rendering-the-spec-offline)
for how the spec is rendered and how to compare it with a running server.
