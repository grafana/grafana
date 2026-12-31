## 100.1.0 (2026-12-31)

### 🚀 Features

- **ui:** track usage of exports scheduled for removal in Grafana 14 ([#140871](https://github.com/grafana/grafana/pull/140871))
- **table:** Expose scroll to the displayed top and bottom ([#140070](https://github.com/grafana/grafana/pull/140070))
- **ui:** Export CodeMirrorInlineInput from @grafana/ui/unstable ([#139373](https://github.com/grafana/grafana/pull/139373))
- **@grafana/ui:** add a minimum command for plugin grafanaDependency ([#140689](https://github.com/grafana/grafana/pull/140689))
- **table:** test the plugin-facing TableNG renderer behind a feature toggle ([#140565](https://github.com/grafana/grafana/pull/140565))
- **table:** use CodeMirror for all cell inspectors ([#140699](https://github.com/grafana/grafana/pull/140699))
- **docs:** Rewrite Card guidance around behavior and slots ([#140398](https://github.com/grafana/grafana/pull/140398))
- **TimeZonePicker:** Forward data attributes to the time zone select ([#140413](https://github.com/grafana/grafana/pull/140413))
- **text:** edit and preview custom CSS in the protected panel frame ([#140282](https://github.com/grafana/grafana/pull/140282))
- **Slider:** Forward data attributes to the slider handles ([#140395](https://github.com/grafana/grafana/pull/140395))
- **Legend:** Support sorting in list mode ([#137470](https://github.com/grafana/grafana/pull/137470))
- **Notebooks:** Add create presentation and exec summary page actions ([#138528](https://github.com/grafana/grafana/pull/138528))
- **Table:** Detect JSON strings when inspecting cell values ([#136868](https://github.com/grafana/grafana/pull/136868))

### 🩹 Fixes

- **table:** Measure wrapped pill row height from mapped display labels ([#139784](https://github.com/grafana/grafana/pull/139784))
- **cursorsync:** Fix crosshair staying on after leaving a Logs or Table panel ([#140878](https://github.com/grafana/grafana/pull/140878), [#140776](https://github.com/grafana/grafana/issues/140776))
- **tooltip:** Undo hook and listener registrations when the tooltip effect is cleaned up ([#140077](https://github.com/grafana/grafana/pull/140077), [#140056](https://github.com/grafana/grafana/issues/140056))
- **timeseries:** Center value labels on bars aligned before or after the point ([#140027](https://github.com/grafana/grafana/pull/140027))
- **table:** preserve precision of 64-bit integers in JSON cells ([#141124](https://github.com/grafana/grafana/pull/141124))
- **stat:** Calculate center styling based on text height ([#140830](https://github.com/grafana/grafana/pull/140830))
- **TimeRangePicker:** Include timezone abbreviation in open button aria-label ([#140916](https://github.com/grafana/grafana/pull/140916))
- **MultiCombobox:** Add accessible name to toggle button icon ([#140918](https://github.com/grafana/grafana/pull/140918))
- Animate dropdown from the edge attached to the trigger ([#140266](https://github.com/grafana/grafana/pull/140266))
- **stat:** safely center contents to prevent title disappearing ([#140323](https://github.com/grafana/grafana/pull/140323))
- **TimeSeries:** Fix missing y-axis labels for large values with IEC units ([#137993](https://github.com/grafana/grafana/pull/137993), [#115853](https://github.com/grafana/grafana/issues/115853))

# 100.0.0 (2026-12-11)

### 🚀 Features

- ⚠️ **@grafana/ui:** move Grafana packages to peerDependencies ([#139733](https://github.com/grafana/grafana/pull/139733))

### ⚠️ Breaking Changes

- **@grafana/ui:** move Grafana packages to peerDependencies ([#139733](https://github.com/grafana/grafana/pull/139733))
  @grafana/data, @grafana/e2e-selectors, @grafana/i18n and @grafana/schema are now peer dependencies of @grafana/ui. Install them alongside @grafana/ui.
