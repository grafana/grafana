# Grafana UI components library

@grafana/ui is a collection of components used by [Grafana](https://github.com/grafana/grafana)

Our goal is to deliver Grafana's common UI elements for plugins developers and contributors.

Browse the [Storybook catalog of the components](http://developers.grafana.com/).

See [package source](https://github.com/grafana/grafana/tree/main/packages/grafana-ui) for more details.

## Installation

`pnpm add @grafana/ui`

`npm install @grafana/ui`

## Find the @grafana/ui version of a Grafana build

@grafana/ui is released independently of Grafana, so its version does not match the Grafana version. Plugins that do not bundle @grafana/ui get it from the Grafana instance they run in.

Each Grafana frontend build writes the file `public/build/fe-package-versions.json`:

```json
{
  "schemaVersion": 1,
  "packages": { "@grafana/ui": "100.2.0" }
}
```

On the CDN, the file is at the same `public/build` path under the folder for that Grafana version. The CDN path for a version never changes, so the CDN copy is the source of truth. Your browser can keep a copy served by your own Grafana instance for up to a year after an upgrade. Do a hard refresh if the value looks old.

The value is the last released version of @grafana/ui when the build was made. The build can also contain newer @grafana/ui changes that are not released yet. Use the file to check that a build has @grafana/ui X or newer. Do not use it to check for exactly X.

Grafana builds made before this file was added do not have it.

## Development

For local development, link the library from the consuming project with `pnpm link /absolute/path/to/grafana/packages/grafana-ui`. Run `pnpm unlink @grafana/ui` in that project to remove the link.
