---
title: Auto fit panels to content
comments: |
  This file is used in the following visualizations: table, text.
---

{{< docs/public-preview product="Auto fit" featureFlag="`grafana.dashboardsAutoHeightPanels`" >}}

In dashboards that use the auto grid layout, you can have panels with this visualization size themselves to their content instead of to a fixed row height.
Each panel grows or shrinks within the **Min height** and **Max height** range set for the layout.
If the content is taller than the max height, the panel stops growing and the content scrolls.

To override the layout setting for an individual panel, select it and choose one of the following options in the **Auto fit** section of the sidebar:

- **Default:** The panel follows the layout setting.
- **On:** The panel fits to its content, even when **Auto fit** is off for the layout.
- **Off:** The panel keeps the row height, even when **Auto fit** is on for the layout.

For more information, refer to [Auto fit panels to content](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/#auto-fit-panels-to-content).
