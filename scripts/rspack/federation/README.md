# Module Federation host build

Builds Grafana core as a Module Federation 2.0 host named `grafana-core`. This lets remotes share the core copies of `react` and `react-dom`.

## Turning it on

Set `GF_MF_HOST=1` when running a build or the dev server:

```bash
GF_MF_HOST=1 pnpm build
GF_MF_HOST=1 pnpm start
```

Unset, empty, `0` and `false` leave the rspack configs unchanged.

## What it changes

- Adds `ModuleFederationPlugin` to the finished dev or prod config (`withFederationHost` in `config.ts`).
- Shares `react` and `react-dom` as eager singletons with `requiredVersion: '^19.0.0'`. Eager means they load with the page and appear in the assets manifest, so no async boundary is needed. Update the range with the React major version.
- Uses `shareStrategy: 'loaded-first'`, so an unreachable remote cannot block startup.
- Emits `mf-manifest.json` and `mf-stats.json` in the build output.

## What it does not do yet

- No `remoteEntry.js` is emitted, because the plugin only builds a container when `exposes` is set. Core only hosts for now.
- Nothing is loaded into core yet, so `moduleInfo` in the devtools is empty.
- The assets manifest, backend and frontend service do not read the federation files.

## Workers

The federation runtime is embedded in every entry chunk, workers included. A worker has no `__webpack_require__.f`, so the runtime threw at startup and the Node Graph layout worker never started. `workers.ts` makes the runtime define it. Workers that import shared packages such as `react` are not handled. They would need their own copy of the package.

## Build cache

`GF_MF_HOST` is an input of the `build` target in `project.json`, so Nx caches flag-on and flag-off builds separately.
