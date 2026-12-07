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

SystemJS and the sandbox dependency map receive the same host factories. A direct
factory identity check is not evidence that DOM/canvas objects work through the
sandbox membrane, nor that singleton state crosses execution realms. Browser
integration with sandbox enabled and disabled remains required.

Before release, validate two independently built plugins in both load orders,
concurrent and repeated loads, resize/update/dispose, Relations labels and callback
counts, CDN/subpath loading, and a dashboard without consumers. Inspect production
stats for one host module graph, no initial ECharts/zrender implementation modules,
and no implementation modules in externalized plugins. Public component barrels
may include geo implementation code; no geo isolation guarantee is made here.

Record minified, gzip, and Brotli sizes without source maps for each plugin, host
startup, lazy chunks, cold single-panel pages, and mixed-panel pages. Report archive
size separately. Measurements are pending; no transfer savings are claimed. The
previous dataviz app measurement is not a standalone baseline, and moving bytes to
the host does not eliminate the first panel's cold download.
