---
aliases:
keywords:
  - panel
  - dashboard
  - create
  - dynamic dashboard
labels:
  products:
    - cloud
    - enterprise
    - oss
title: Dashboard groupings
description: Group dashboard panels
weight: 300
image_maps:
  - key: panel-groupings
    src: /media/docs/grafana/dashboards/screenshot-dashboard-w-groupings-v13.3.png
    alt: Dashboard with nested groupings
    points:
      - x_coord: 15
        y_coord: 11
        content: |
          You can only have one type of grouping at the first level. In this case, that's two rows: **Row with tabs** and **Another row, collapsed**.
      - x_coord: 21
        y_coord: 92
        content: |
          Inside of those first-level groupings however, you have the freedom to add different dashboard elements. There are tabs nested in **Row with tabs**, but you could nest rows, tabs, or panels inside **Another row, collapsed**.
      - x_coord: 26
        y_coord: 22
        content: |
          Also, you can have different panel layouts in within a row or tab. In this dashboard, one tab contains two rows that have two different layouts.
  - key: ungrouping
    src: /media/docs/grafana/dashboards/screenshot-ungrouping-v13.1.png
    alt: Dashboard with ungrouping behavior annotated
    points:
      - x_coord: 22.5
        y_coord: 64
        content: |
          Ungroups all the rows inside **Nested tab with rows** leaving the panels in that tab.
      - x_coord: 52
        y_coord: 9.5
        content: |
          Ungroups the tabs inside **Row with tabs**. Nested rows move up a level and tabs that contain only panels are converted to rows.
      - x_coord: 20.5
        y_coord: 96
        content: |
          Ungroups the top-level rows. Nested tabs move up a level and rows that contain only panels are converted to tabs.
---

# Dashboard panel groupings

To help create meaningful sections in your dashboard, you can group panels into rows or tabs.
Rows and tabs let you break up big dashboards or make one dashboard out of several smaller ones.

You can think of the dashboard as a series of nested containers: the dashboard is the largest container and it contains panels, rows, or tabs.
Rows and tabs are the next largest containers, and they contain panels or other rows and tabs.

You can nest:

- Rows in a row
- Rows in a tab
- Tabs in a row

You can't nest tabs directly inside a tab, but you can nest them inside a row that's within a tab (tab > row > tabs).

You can nest up to four levels deep, which means a dashboard can have a maximum of six configuration levels:

- Dashboard
- Grouping 1 - Row or tab
- Grouping 2 - Row or tab
- Grouping 3 - Row or tab
- Grouping 4 - Row or tab
- Panels

The following screenshot demonstrates how groupings work:

{{< image-map key="panel-groupings" >}}

In addition to the option to add groupings from the sidebar, when you hover your cursor over relevant parts of the dashboard, **+ Add panel**, **+ New row**, **+ New tab**, **Group panels**, and ungroup buttons are visible.
When you hover your cursor over a row header or a tab in edit mode, the actions tooltip is also displayed, which lets you open the grouping settings in the sidebar or copy, duplicate, or delete the grouping.
For more information, refer to [Edit, copy, duplicate, or delete a grouping](#edit-copy-duplicate-or-delete-a-grouping).

To see a repeating row in action, explore this demo dashboard on Grafana Play:

{{< docs/play title="Repeat rows" url="https://play.grafana.org/d/000000153/" >}}

The following sections describe:

- [Grouping configuration options](#grouping-configuration-options)
- [Grouping layouts](#grouping-layouts)
- [How to group panels](#group-panels)
- [How to edit, copy, duplicate, or delete a grouping](#edit-copy-duplicate-or-delete-a-grouping)
- [How to ungroup panels](#ungroup-panels)

## Grouping configuration options

The following table describes the options you can set for a row or tab:

<!-- prettier-ignore-start -->

| Option          | Description                                                                 |
| ----------------| --------------------------------------------------------------------------- |
| Title           | Title of the row or tab.                                                    |
| Fill screen     | Toggle the switch on to make the row fill the screen. Rows only. |
| Hide row header | Toggle the switch on to hide row headers in view mode. In edit mode, the row header is visible, but crossed out with the hidden icon next to it. Rows only. |
| Filters       | Add filters that apply to only the panels in the grouping. For more information, refer to [Section-level variables and filters](#grouping-level-variables-and-filters). For information on configuring the **Filter and Group by** feature, refer to the [documentation](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/dashboard-controls/#add-filters-and-group-by-controls). |
| Variables       | Add variables that apply to only the panels in the grouping. For more information, refer to [Section-level variables and filters](#grouping-level-variables-and-filters). For information on configuring variables, refer to [Add variables](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/dashboard-controls/#add-variables). |
| Annotations     | Add annotation queries that apply to only the panels in the grouping. For more information, refer to [Section-level annotations](#section-level-annotations). For more information on configuring annotations, refer to [Annotate visualizations](http://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/annotate-visualizations/). |
| Questions       | Add questions that viewers can ask about the panels in the grouping. Experimental. For more information, refer to [Add questions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/dashboard-controls/#add-questions). |
| Layout          | Select the layout. If the grouping contains another grouping, choose from **Rows** or **Tabs**. If the grouping contains panels, choose from **Custom** or **Auto**. For more information, refer to [Panel layouts](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/#panel-layouts) or [Grouping layouts](#grouping-layouts). |
| Repeat options > [Repeat by variable](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/#configure-repeat-options) | Configure the dashboard to dynamically add panels, rows, or tabs based on the value of a variable. |
| Show / hide rules > [Panel/Row/Tab visibility](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/#configure-showhide-rules) | Control whether or not panels, rows, or tabs are displayed based on variable values, a time range, or query results (panels only). |

<!-- prettier-ignore-end -->

## Grouping layouts

When you have panels grouped into rows or tabs, the **Layout** options available depend on which dashboard element is selected and the nesting level of that element.

You can nest up to four levels deep, which means a dashboard can have a maximum of six configuration levels, with the following layout options:

- **Dashboard**: Layout options allow you to choose between rows and tabs or custom and auto layouts.
- **Grouping 1 (outer)**: Layout options allow you to choose between rows and tabs.
- **Grouping 2 (middle)**: Layout options allow you to choose between rows and tabs.
- **Grouping 3 (middle)**: Layout options allow you to choose between rows and tabs.
- **Grouping 4 (inner)**: Layout options allow you to choose between custom and auto grid (refer to [Panel layouts](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/#panel-layouts)).
- **Panels**: No layout options

You can switch between rows and tabs or update the panel layout by clicking the parent container and changing the layout selection.

## Group panels

You can group all the panels on a dashboard or select specific ones.

### Group all panels

To group all the panels on a dashboard, follow these steps:

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. Do one of the following:
   - Click the **Add new element** icon (blue plus sign) and select **Group into rows** or **Group into tabs**.
   - Under a panel or group of panels, hover your mouse to reveal the **Group panels** button, click it and select **Group into row** or **Group into tab**.

   All the panels are moved into the grouping, and a dotted blue line surrounds the row or tab.
   If the sidebar is already open, it displays the grouping options.
   Otherwise, hover your cursor over the row header or tab and click **Row settings** or **Tab settings** in the actions tooltip to open the sidebar.

   {{< admonition type="tip" >}}
   While grouping is typically used for multiple panels, you can start a grouping with just one panel.
   {{< /admonition >}}

1. Set the [grouping configuration options](#grouping-configuration-options) in the sidebar.
1. (Optional) Add one or both of the following:
   - Other [groupings at the same level](#add-more-groupings-at-the-same-level).
   - A [nested grouping](#add-nested-groupings)

1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

### Group select panels

To group select panels on a dashboard:

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. Hold `Shift` and click each panel you want to group.

   A dotted blue line surrounds the selected panels.
   You can select panels inside an existing grouping, but all selected panels must be in the same row, tab, or grid to group them together.

1. Do one of the following:
   - In the sidebar, select **Group into row** or **Group into tab**.
   - Hover your cursor over one of the selected panels and, in the bulk actions tooltip, click **Group into row** or **Group into tab**.

   The panels you've selected are grouped and any remaining panels are added to another grouping of the same type.

1. Set the [grouping configuration options](#grouping-configuration-options) in the sidebar.
1. (Optional) Add one or both of the following:
   - Other [groupings at the same level](#add-more-groupings-at-the-same-level).
   - A [nested grouping](#add-nested-groupings)

1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

### Add more groupings at the same level

To add more groupings at the same level, follow these steps:

1. Click the dashboard or grouping where you want to more groupings, and click **+ New row** or **+ New tab** (only one option will be available).
1. Set the configuration options for the new grouping.
1. Click **+ Add panel** to begin adding panels to the new grouping.
1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

### Add nested groupings

To add a nested grouping, follow these steps:

1. Click the grouping where you want to add the nested grouping.
1. Under a panel or group of panels in the grouping, click **Group panels** and select **Group into row** or **Group into tab** (**Group into tab** is only available if the parent grouping is a row).

   {{< figure src="/media/docs/grafana/dashboards/screenshot-nest-group-v13.0.png" alt="Adding a nested grouping" max-width="500px" >}}

   The new grouping is added inside the first grouping, and the panels are moved into the nested grouping.
   If the sidebar is already open, it displays the configuration options.
   Otherwise, hover your cursor over the nested row header or tab and click **Row settings** or **Tab settings** in the actions tooltip to open the sidebar.

1. Set the configuration options for the nested grouping.
1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

You can add more one more level of grouping if needed.

## Edit, copy, duplicate, or delete a grouping

When you hover your cursor over a row header or a tab in edit mode, the actions tooltip is displayed.
The tooltip also appears when keyboard focus moves onto the row header or tab, and you can close it by pressing `Escape`.
Use the tooltip to manage a grouping without leaving the dashboard.

The tooltip includes the following options:

- **Row settings** or **Tab settings**: Opens the [grouping configuration options](#grouping-configuration-options) in the sidebar.
- **Copy to clipboard**: Copies the grouping, including its panels, so you can paste it elsewhere on the dashboard.
- **Duplicate**: Adds a copy of the grouping next to the original.
- **Delete**: Deletes the grouping and all the panels it contains. If the grouping contains panels, Grafana asks you to confirm. If it's empty, Grafana deletes it immediately.

For repeated instances of a row or tab, **Copy to clipboard**, **Duplicate**, and **Delete** are disabled.
Use them on the original row or tab instead.

To manage a grouping, follow these steps:

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. (Optional) Click the **Content outline** icon to quickly navigate to the grouping you want to update.
1. Hover your cursor over the row header or tab to display the actions tooltip.
1. Click **Row settings**, **Tab settings**, **Copy to clipboard**, **Duplicate**, or **Delete**.
   - If you selected **Row settings** or **Tab settings**, update the options in the sidebar.
   - If you selected **Copy to clipboard**, navigate to the part of the dashboard where you want to add the copied grouping and click **Paste row** or **Paste tab**.

1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

{{< admonition type="caution" >}}
Deleting a grouping also deletes its panels. To remove a grouping and keep its panels, refer to [Ungroup panels](#ungroup-panels).
{{< /admonition >}}

## Ungroup panels

You can ungroup some or all of the dashboard groupings without losing your panels.

What happens when you ungroup rows or tabs depends on what they contain:

- **Groupings that contain only panels**: The grouping level is removed and the panels are merged into the next higher-level grouping. If there are no groupings left, the panels are moved onto the dashboard.
- **Groupings that contain nested groupings**: Only the grouping level you're ungrouping is removed. The nested groupings move up a level, and any groupings at the same level that contain only panels are converted to the same grouping type, so the structure of your dashboard content is preserved.

When the groupings you're ungrouping contain nested groupings, the following rules apply:

- If the nested groupings are all rows or all tabs, Grafana automatically converts everything at that level to that grouping type.
- If the nested groupings are a mix of rows and tabs, or if converting to tabs isn't possible because tabs can't be directly nested inside a tab, you're prompted to choose between **Convert to rows** and **Convert to tabs**.
- If any of the ungrouped groupings have repeat options configured, those repeat options are lost. Grafana warns you before making the change.

Section-level variables and filters configured on the ungrouped groupings aren't lost; they move up to the next level.
Section-level annotation queries don't move up a level; Grafana removes them with the ungrouped groupings.

{{< image-map key="ungrouping" >}}

The **Ungroup rows** and **Ungroup tabs** buttons are only visible when you hover your mouse over the relevant part of the dashboard

{{< admonition type="caution" >}}
If you delete a grouping, rather than ungrouping it, its panels are deleted as well.
{{< /admonition >}}

To remove groupings, follow these steps:

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. (Optional) Click the **Content outline** icon to quickly navigate to the grouping you want to remove.
1. Hover your mouse over the relevant area to show the **Ungroup rows** or **Ungroup tabs** button, then click it.
1. If you've ungrouped panels that were previously in different panel layouts, you'll be prompted to select a common layout type for all the panels; click **Convert to Auto** or **Convert to Custom**.
1. If the ungrouped groupings contain a mix of nested rows and tabs, you'll be prompted to select how to convert them; click **Convert to rows** or **Convert to tabs**.
1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

## Drag tabs between rows

In dashboards that include multiple rows with nested tabs, you can drag and drop nested tabs between rows.
To do this, the receiving row just needs to have one nested tab already.

## Place panels outside of groupings with headerless rows

If you have a row with panels, but you want the panels to appear ungrouped, you can use the **Hide row header** switch in the row configuration to achieve this.

In view mode, the row header is hidden, so that the panels in that row appear ungrouped.
In the following image, the panels are grouped into two rows, but the header of the second row is hidden:

{{< figure src="/media/docs/grafana/dashboards/screenshot-headerless-row-v13.3.png" max-width="750px" alt="Dashboard including a row with a hidden header" >}}

When you hide the header of a row, you can't collapse the row.

## Section-level variables and filters {#grouping-level-variables-and-filters}

You can add variables and filters to groupings that apply only to the panels in that grouping.

For example, if your dashboard includes both an API gateway and a database, you might want to apply two different `$instance` variables.
Section-level variables and filters for address this by letting each row or tab have its own independent scope.
In the API gateway and database scenario, the API gateway grouping can use one set of instances, while a database grouping uses another set.
However, both groupings still share the same time range, and the underlying dashboard remains unchanged.

The following image shows an example using two rows of panels:

{{< figure src="/media/docs/grafana/dashboards/screenshot-section-variables-v13.3.png" max-width="750px" alt="A dashboard with two rows, each with its own variable filter above the panels" >}}

Panels in the grouping resolve section-level variables and filters first, then fall back to dashboard-level variables.

The panel query editor is context-aware, so the autocomplete only shows the variables available to the panel you're editing.
Also, section-level variables and filters carry over when you convert between rows and tabs, change layouts, and work with repeating rows and tabs.
When you ungroup rows or tabs, their section-level variables and filters move up to the next level.

## Section-level annotations

You can add annotation queries to a row or tab so that they apply only to the panels in that grouping.
While a dashboard-level annotation query can't use a variable that exists only on a row or tab, a section-level annotation query can reference the section-level variables of its grouping.

Section-level annotation queries work as follows:

- **Nested groupings**: Panels show annotations from their own grouping, from every grouping that contains that grouping, and from the dashboard.
- **When queries run**: A section-level annotation query runs only while its tab is selected or its row is expanded.
- **Annotation toggles**: The toggles are displayed at the top of the row or tab, after the section-level variables. In panel edit and view panel mode, the toggles for the groupings that contain the panel are displayed with the dashboard controls.
- **Repeating rows and tabs**: Each repeated row or tab runs the annotation query with its own value of the repeat variable. Changes you make to an annotation query from a repeat apply to the original row or tab and all its repeats.

{{< admonition type="caution" >}}
Unlike section-level variables and filters, section-level annotation queries don't carry over when you convert rows to tabs or tabs to rows, or when you ungroup rows or tabs.
Grafana removes them.
{{< /admonition >}}

To add an annotation query to a row or tab, follow these steps:

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. Click the row or tab to select it.
1. Do one of the following:
   - In the **Annotations** section of the sidebar, click the **Add annotation query** icon (plus sign).
   - Click the **Add new element** icon in the toolbar and click **Annotation query**.

     If you've selected a panel instead of a row or tab, Grafana adds the annotation query to the innermost row or tab that contains the panel.

1. Enter a name for the annotation query.

   This name is given to the toggle that allows you to enable/disable showing annotation events from this query.

1. If you don't want to use the annotation query right away, clear the **Enabled** checkbox.
1. Select a color for the annotation event markers.
1. Select one of the following options in the **Show annotation controls in** drop-down list, to control where the annotation is displayed:
   - **Top of row** or **Top of tab** - The annotation toggle is displayed at the top of the grouping. This is the default.
   - **Hidden** - The annotation toggle isn't displayed on the dashboard.

1. Select one of the following options in the **Show in** drop-down list to control the panels in which the annotation is displayed:
   - **All panels** - The annotations are displayed on all panels in the grouping that support annotations.
   - **Selected panels** - The annotations are displayed on all the panels in the grouping you select.
   - **All panels except** - The annotations are displayed on all panels in the grouping except the ones you select.

   Only panels in the grouping are available for selection.

1. To add a query, do one of the following:
   - Click **Open query editor** to open the **Annotation Query** dialog box, select an option in the **Data source** drop-down list, and write or construct a query. The annotation query options are different for each data source. For information about annotations in a specific data source, refer to the specific [data source](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/datasources/) topic. Proceed to the next step.
   - Click **Use saved query** to open the **Saved queries** drawer. Choose a [saved query](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/panels-visualizations/query-transform-data/#saved-queries) to reuse, click **Select query**, and proceed to step 13.

   {{< admonition type="note" >}}
   [Saved queries](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/panels-visualizations/query-transform-data/#saved-queries) is only available on Grafana Enterprise and Grafana Cloud.
   {{< /admonition >}}

1. (Optional) Click **Test annotation query** to ensure that the query is working properly.
1. Click **Close** when you've completed the query setup.
1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.
