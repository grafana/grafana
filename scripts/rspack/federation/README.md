# Module Federation host build

Setting `GF_MF_HOST=1` makes the OSS frontend build act as a Module Federation 2 host named
`grafana`. It exposes the OSS modules that the extensions frontend imports, so a separately built
remote can load them from the running app instead of bundling a second copy. With the variable
unset (or `0`), the rspack configs are unchanged.

## What the flag changes

- Adds `ModuleFederationPlugin` (`@module-federation/enhanced/rspack`) with name `grafana`, filename
  `remoteEntry.js`, an ES module container (`library.type: 'module'`), and `manifest: true`, which
  also emits `mf-manifest.json`.
- Generates `exposes` from `exposed-modules.json`. A specifier such as `app/core/services/context_srv`
  becomes the expose key `./app/core/services/context_srv` and resolves to a file under `public/`
  (`.ts`, `.tsx`, `.js`, or a folder `index`). The build fails if a specifier does not resolve.
- Shares React, Redux, rxjs, Emotion, and the `@grafana/*` packages as singletons
  (`shareStrategy: 'loaded-first'`).
- Sets `output.uniqueName` to `grafana` and `optimization.runtimeChunk` to `'single'`. Without a
  shared runtime the container has its own module cache and a remote gets a second instance of
  every exposed module.
- Sets `output.chunkFormat` to `'module'` and `output.chunkLoading` to `'import'`. The production
  config's `array-push` format wraps every entry chunk in a `push()` call, which cannot contain the
  container's `export` and fails minification of `remoteEntry.js`. The dev config already uses these values.
- Puts web workers in their own layer (`workers.ts`), so a worker bundles its own copy of the shared
  packages, and makes the embedded federation runtime work in a worker. Without this a worker throws
  `Cannot read properties of undefined (reading 'consumes')` or fails to find a shared module.
- Replaces the `app` entry with `entry.js`, which registers the guard and then dynamically imports
  `public/app/index.ts`. The guard (`guard.ts`) throws when any remote other than
  `grafanaExtensions` loads an expose from this host. It matches on the container name and on the
  entry URL, so registering the host under another alias does not get around it.

The remote side must keep the host name `grafana` and the `./app/<path>` key shape.

## Build

The Nx cache key for `pnpm build` does not include `GF_MF_HOST`, so a cached build can restore the
output of the other mode. Run `rspack build --config scripts/rspack/rspack.prod.ts` directly when switching modes.

```sh
# Development build, no HMR
GF_MF_HOST=1 pnpm dev

# Production build
GF_MF_HOST=1 pnpm build
```

Output lands in `public/build/`: `remoteEntry.js`, `mf-manifest.json`, and `mf-stats.json`, next to
the normal bundle. `assets-manifest.json` gains an extra `grafana` entrypoint that the backend does
not read.

## Type declarations

`GF_MF_DTS=1` makes the build emit `@mf-types.zip` and `@mf-types.d.ts` next to `mf-manifest.json`, and fills
`metaData.types` in it. A consumer downloads the zip from the manifest's directory. It is off by default because
tsc runs over the exposed modules and everything they import (about 6000 files): roughly 70 seconds and 6 GB more
in a development build. tsc reports declaration-emit errors (TS2883 and similar) for generated RTK Query clients,
so `tsc-emit.mjs` wraps it and exits 0 once declarations are emitted. `GF_MF_DTS_LOG=<file>` keeps the diagnostics.

```sh
GF_MF_HOST=1 GF_MF_DTS=1 pnpm build
```

`tsc-emit.mjs` caches the declarations by a hash of what can change them: the tsconfig the plugin writes, the
tsconfigs it extends, the TypeScript version, the lockfile, and the content of every source file in the graph. When
the hash matches, it copies the stored declarations and skips tsc (about 14 seconds instead of 65 for a host or remote
build, 2.7 to 3.6 GB instead of 5.4). Any edit to a file in the graph, a comment included, makes a new entry. The
newest three entries are kept, and a damaged entry is ignored and rebuilt.

- `GF_MF_DTS_CACHE=0` turns the cache off.
- `GF_MF_DTS_CACHE_DIR=<dir>` replaces the default `node_modules/.cache/mf-types`.

Rather than generating types in every build, generate them once in a release or CI step, publish the host's
`@mf-types.zip` next to the build, and let extension developers download it.

## Updating the exposed list

Edit `exposed-modules.json`. It lists the OSS modules used by the extensions' production code.

## Tests

`pnpm test:rspack` runs the guard test (vitest, because rspack 2 is ESM-only and Jest cannot load it).

## Loading the extensions remote at startup

Set `GF_MF_REMOTE_ENTRY` to the remote's `remoteEntry.js` URL when building the host. The URL is
baked into the bundle with a `DefinePlugin`, so it needs no backend change. Without the URL, or
without `GF_MF_HOST=1`, `public/app/app.ts` does nothing new.

`public/app/core/federation/extensionsRemote.ts` loads `grafanaExtensions/locales` and
`grafanaExtensions/init` after OpenFeature and before i18n. Its `addExtensionReducers` and `init`
run in the slots the `app/extensions` overlay uses. A remote that is unreachable, takes longer than
10 seconds, or throws logs a `[federation]` warning, and the app continues as OSS-only. If
`addExtensionReducers` throws, `init` is skipped.

The remote must be built with `GF_HOST_REMOTE_ENTRY` equal to the exact URL the host serves
`remoteEntry.js` from, for example `http://localhost:3130/public/build/remoteEntry.js`.
