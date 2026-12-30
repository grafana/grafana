# Shared ECharts runtime (draft)

When a listed external panel first loads, Grafana registers the experimental imports for the rest of the page session. Core panels with the same IDs do not trigger registration.

The host exposes ECharts 6.1.0 through `echarts/core`, `echarts/charts`,
`echarts/components`, `echarts/features`, and `echarts/renderers`. Its transitive
zrender dependency is 6.1.0. The full `echarts` barrel and internal package paths
are not part of this contract. The first request for any of the five modules loads the runtime and runs the dataviz
initializer before the plugin receives its imports.

First compatible Grafana release: **not assigned**. Do not publish consumers
with these externals until a released host version and minimum Grafana version
are confirmed.

## Consumer configuration

Keep ECharts installed for TypeScript types. Configure the five exact specifiers
as webpack externals in the plugin's custom configuration, preserving its existing
externals and SystemJS output. Do not edit generated `.config` files. Host support
cannot remove implementation code already bundled into a plugin. Audit production
stats for residual ECharts and zrender imports, including internal paths.

Keep standalone renderer libraries and non-Grafana builds self-contained. Older
Grafana releases need a separate bundled build or an explicit compatibility floor.

## Registration ownership

Grafana initializes the shared runtime. Concurrent subpath imports evaluate a single
lazy module. The standalone dataviz renderer calls the same initializer on its own
runtime. It can run in an MCP App without Grafana's plugin loader.

Plugins must register every chart, component, feature, and renderer they use
with `core.use` before drawing. For example, a canvas pie needs
`core.use([charts.PieChart, renderers.CanvasRenderer])`. Host defaults can change.

Grafana imports the initializer from `@grafana/viz-renderer/runtime` and the
registration defaults from `@grafana/viz-renderer/echarts/defaults`. Each call
passes its native modules to ECharts, so later consumers can add chart types.
The initializer tracks extensions by ID and revision on the shared registration
function. It skips installed extensions and rejects incompatible protocol or
extension revisions.

## Differences from stock ECharts

Grafana registers the canvas renderer, tooltip, legend, axis pointer, LabelLayout,
and edge-label hooks. These hooks apply to every plugin sharing the runtime.
For graph, sankey, and chord series, they can disable edge-label animation and
hide overlapping edge labels. The first hook runs before LabelLayout and the
second runs afterward. The host does not install the chord fill extension by
default. If a consumer registers it, ribbon fills can change for chord series
in other plugins too.

## Execution environments and remaining evidence

ECharts is available only to ordinary SystemJS plugins. The host deliberately
excludes all ECharts specifiers from the sandbox dependency map: its global chart
registry would otherwise let sandboxed code read and mutate another panel without
access to that panel's DOM. Sandboxed consumers cannot use these host externals.
Sandbox support requires a separate isolation design and owner approval.

Before release, validate two independently built plugins in both load orders,
concurrent and repeated loads, resize/update/dispose, Relations labels and callback
counts, CDN/subpath loading, and a dashboard without consumers. Inspect production
stats for one host module graph, no initial ECharts/zrender implementation modules,
and no implementation modules in externalized plugins. Public component barrels
may include geo implementation code; no geo isolation guarantee is made here.

Record minified, gzip, and Brotli sizes without source maps for each plugin, host
startup, lazy chunks, cold single-panel pages, and mixed-panel pages. Report archive
size separately. Host measurements are recorded below; controlled consumer/page comparisons remain pending. The
previous dataviz app measurement is not a standalone baseline, and moving bytes to
the host does not eliminate the first panel's cold download.

## Host production audit

Run `pnpm build:stats`, then `node scripts/echarts/audit.mjs`. The audit reads
Rsdoctor module/chunk graphs and fails if ECharts, zrender, or the dataviz initializer appears
in initial chunks or spans multiple JavaScript assets. Compression is per asset;
source maps are excluded.

With the previous revision 1 initializer, the audit found one lazy asset with 1,197,581 minified bytes,
399,496 gzip bytes, and 319,033 Brotli bytes. No initial chunk contains the audited modules.

Before host initialization was added, the production build with the dedicated ECharts cache group emitted one lazy
`echarts.js`: 1,182,191 bytes minified, 390,355 bytes gzip, and 313,914 bytes Brotli.
No ECharts/zrender implementation appears in initial chunks. Before the cache
group, implementation spanned 11 lazy assets totaling 1,195,739 bytes minified and
400,930 bytes gzip, with some helper modules emitted in multiple chunks.

These are local host-build measurements, not page transfer measurements or
consumer savings. Consolidating the public entry points includes geo code in the
lazy runtime; geo is not independently downloaded. Browser request checks,
externalized plugin comparisons, and host startup before/after measurements remain
pending.

Galen's browser review of c880d698 confirmed ordinary loading, subpath/CDN serving,
resize/disposal, and zero ECharts requests on a dashboard without consumers (48
requests total). His esbuild comparisons measured 281 KiB gzip for core + charts +
renderers and 157 KiB gzip for a pie bundle containing only its used parts. These
use a different build setup from the host and are not a controlled before/after
comparison. They demonstrate why a single panel can download more with broad host
entry points; savings are workload-dependent and must not be promised.
