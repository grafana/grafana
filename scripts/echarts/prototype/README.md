# Per-plugin ECharts execution prototype

Run from the Grafana repository root:

```sh
node scripts/echarts/prototype/run.mjs
```

Requires the installed Playwright Chromium browser. The script bundles ECharts
and all five public entry points into one self-contained IIFE, serves it from a
local ephemeral HTTP server, and runs a browser harness. No build output is
written to the repository.

The source promise is shared; evaluated exports are cached separately by plugin
identity. Every evaluation creates a new ECharts/zrender module graph. Repeated
and concurrent imports for one plugin reuse that plugin's exports.

Checks cover no fetch before first use, one source request for four runtimes,
separate core function identities, isolated preprocessors and lifecycle callbacks,
private instance lookup, painted canvases, resize/update, and disposal isolation.
The same checks run in ordinary execution and separate near-membrane environments.

Observed artifact size: 1,143,193 bytes minified, 384,749 gzip, 312,772 Brotli.
These are artifact sizes, not measured page transfer or memory savings. Each
plugin still pays execution and memory costs for its own runtime.

## Limits and next integration step

This is an executable architectural experiment, not a replacement for Grafana's
production dependency resolver. The ordinary path uses `new Function`, so it is
not compatible with a CSP that forbids evaluation. The near-membrane path uses
real separate virtual environments but does not install Grafana's DOM distortions,
Trusted Types policy, or component bridging. Passing these checks is not a sandbox
security audit. The harness also does not exercise SystemJS, CDN or subpath loading.

Production integration must resolve imports by the owning plugin, route all five
specifiers to that plugin's runtime, evaluate sandbox code inside its existing
plugin environment, and deliver a versioned/integrity-checked artifact under the
supported CSP. Avoid leaking the host's evaluated exports into a sandbox. Failure
caching, plugin version changes, runtime lifetime and retry behavior need explicit
contracts. Tests must cover both plugin load orders and the real loader paths.

Plugin packages would still need to externalize these imports and declare a
compatible host version. No plugin author API wrapping is needed for this prototype.
