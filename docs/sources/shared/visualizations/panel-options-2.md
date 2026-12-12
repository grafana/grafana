---
title: Panel options
comments: |
  This file is used in the following visualizations: table, text.
---

In the **Panel options** section of the panel editor pane, set options like the panel title, description, and show/hide rules.
To learn more, refer to [Configure panel options](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/panels-visualizations/configure-panel-options/).

<!-- prettier-ignore-start -->

| Option                 | Description                                                                           |
| ---------------------- | ------------------------------------------------------------------------------------- |
| Title                  | Text entered in this field appears at the top of your panel in the panel editor and in the dashboard. You can use [variables you have defined](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/) or [built-in variables](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/built-in-variables). |
| Description            | Add a description to a panel to share with users any important information about it, such as its purpose. Text entered in this field appears in a tooltip in the upper-left corner of the panel. Conversely, toggle on the **Use as subtitle** switch to display the description just below the panel title instead. You can use [variables you have defined](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/) or dashboard-scoped [built-in variables](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/built-in-variables) (such as `$__from`, `$__to`, `$__dashboard`, `$__org`, and `$__user`). Query-scoped global variables (such as `$__interval` and `$__interval_ms`) are not available in this field. |
| Transparent background | Toggle this switch on and off to control whether or not the panel has the same background color as the dashboard. | 
| Panel links | Add [links to the panel](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/manage-dashboard-links/#panel-links) to create shortcuts to other dashboards, panels, and external websites. Access panel links by clicking the icon next to the panel title. |
| Auto fit | In the auto grid layout, set whether the panel sizes to its content or keeps the row height. Choose **Default** to follow the layout setting, or **On** or **Off** to override it. For more information, refer to [Auto fit](#auto-fit). (Public preview) |
| Repeat options         | Set whether to repeat the panel for each value in the selected variable. |
| Show/hide rules        | Set whether to show or hide panels based on various rules. |

<!-- prettier-ignore-end -->

#### Auto fit

{{< docs/public-preview product="Auto fit" featureFlag="`grafana.dashboardsAutoHeightPanels`" >}}

In dashboards that use the auto grid layout, you can have panels with this visualization size themselves to their content instead of to a fixed row height.
Each panel grows or shrinks within the **Min height** and **Max height** range set for the layout.
If the content is taller than the max height, the panel stops growing and the content scrolls.

To override the layout setting for an individual panel, select it and choose one of the following options in the **Auto fit** section of the sidebar:

- **Default:** The panel follows the layout setting.
- **On:** The panel fits to its content, even when **Auto fit** is off for the layout.
- **Off:** The panel keeps the row height, even when **Auto fit** is on for the layout.

For more information, refer to [Auto fit panels to content](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/#auto-fit-panels-to-content).
