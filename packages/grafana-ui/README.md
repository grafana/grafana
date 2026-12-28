# Grafana UI components library

@grafana/ui is a collection of components used by [Grafana](https://github.com/grafana/grafana)

Our goal is to deliver Grafana's common UI elements for plugins developers and contributors.

Browse the [Storybook catalog of the components](http://developers.grafana.com/).

See [package source](https://github.com/grafana/grafana/tree/main/packages/grafana-ui) for more details.

## Installation

`pnpm add @grafana/ui`

`npm install @grafana/ui`

## Find the minimum Grafana version

@grafana/ui is released independently of Grafana, so its version doesn't match the Grafana version that ships it. Plugins get @grafana/ui from the Grafana instance they run in. To find the lowest Grafana version to set as `grafanaDependency` in your plugin's `plugin.json`, run:

```shell
npx @grafana/ui@latest minimum 100.0.0
```

Replace `100.0.0` with the @grafana/ui version your plugin builds against. Without a version, the command checks its own version, so `npx @grafana/ui@<version> minimum` works for any version that includes the command. The result is the lowest Grafana version from which every later release includes that version of @grafana/ui or a newer one. The command recommends it with a `-0` suffix, for example `"grafanaDependency": ">=14.1.0-0"`, so that the plugin can also be installed on Grafana Cloud builds of that version, which grafana.com otherwise treats as older. Some of those builds may predate the @grafana/ui version, so check for newer @grafana/ui features at runtime. If no such Grafana version exists yet, the command reports that only Grafana Cloud includes it, with the date in the version's changelog. For versions up to 13.4.0, released before @grafana/ui was versioned independently, the result is the same version.

Add `--json` to print the result as JSON. The command exits with 0 when a Grafana release and every later one include the version, 2 when only Grafana Cloud does, 3 when some releases include it but a later release doesn't, so no `>=` range is safe yet, and 1 on errors. It reads the list of Grafana releases from `https://grafana.com/api/grafana/versions`, and package information from `https://registry.npmjs.org/`, or from the `registry` setting when you run it through npm or npx. Pass `--registry <url>` to use another registry. Releases missing from the npm registry are read from their release tag on GitHub. The command doesn't use proxy settings, and each request times out after 15 seconds.

## Development

For local development, link the library from the consuming project with `pnpm link /absolute/path/to/grafana/packages/grafana-ui`. Run `pnpm unlink @grafana/ui` in that project to remove the link.
