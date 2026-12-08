# Shared ECharts runtime (draft)

The host exposes ECharts 6.1.0 through `echarts/core`, `echarts/charts`,
`echarts/components`, `echarts/features`, and `echarts/renderers`. Its transitive
zrender dependency is 6.1.0. The full `echarts` barrel and internal package paths
are not part of this contract. Factories import modules on demand; they do not
register charts, components, renderers, or dataviz lifecycle hooks.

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

## Registration ownership: rollout blocked

The host does not initialize dataviz. Module-local booleans in separate plugin
bundles cannot protect a shared registry. Before rollout, consumers must agree on
one initialization owner or a protocol attached to the actual runtime instance.
That protocol must serialize concurrent initialization, record the initialization
version, skip identical initialization, and reject incompatible versions before
mutating the registry. Failed partial initialization must not be retried blindly.

Relations requires its fade-in lifecycle callback before LabelLayout and its
repair callback afterward. Other plugins can install LabelLayout first. Until
mixed-version and mixed-order integration tests establish safe ownership, shared
Pie/Relations rollout remains blocked. Do not hide this with duplicate runtimes.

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
Rsdoctor module/chunk graphs and fails if ECharts/zrender implementation appears
in initial chunks or spans multiple JavaScript assets. Compression is per asset;
source maps are excluded.

The production build with the dedicated ECharts cache group emits one lazy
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
