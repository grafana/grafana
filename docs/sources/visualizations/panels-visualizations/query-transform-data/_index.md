---
aliases:
  - ../../panels-visualizations/manage-queries/ # /docs/grafana/next/panels-visualizations/manage-queries/
  - ../../panels-visualizations/query-options/ # /docs/grafana/next/panels-visualizations/query-options/
  - ../../panels-visualizations/query-transform-data/ # /docs/grafana/next/panels-visualizations/query-transform-data/
  - ../../panels/expressions/ # /docs/grafana/next/panels/expressions/
  - ../../panels/inspect-panel/ # /docs/grafana/next/panels/inspect-panel/
  - ../../panels/queries/ # /docs/grafana/next/panels/queries/
  - ../../panels/query-a-data-source/ # /docs/grafana/next/panels/query-a-data-source/
  - ../../panels/query-a-data-source/about-queries/ # /docs/grafana/next/panels/query-a-data-source/about-queries/
  - ../../panels/query-a-data-source/add-a-query/ # /docs/grafana/next/panels/query-a-data-source/add-a-query/
  - ../../panels/query-a-data-source/manage-queries/ # /docs/grafana/next/panels/query-a-data-source/manage-queries/
  - ../../panels/query-a-data-source/navigate-query-tab/ # /docs/grafana/next/panels/query-a-data-source/navigate-query-tab/
  - ../../panels/query-options/ # /docs/grafana/next/panels/query-options/
  - ../../panels/reference-query-options/ # /docs/grafana/next/panels/reference-query-options/
  - ../../panels/share-query-results/ # /docs/grafana/next/panels/share-query-results/
labels:
  products:
    - cloud
    - enterprise
    - oss
title: Query and transform data
description: Query and transform your data
weight: 40
keywords:
  - query
  - query editor
  - query options
  - saved queries
  - reuse queries
  - data source
  - transformations
  - expressions
image_maps:
  - key: query-editor
    src: /media/docs/grafana/panels-visualizations/screenshot-query-editor-imagemap-v13.1.png
    alt: An annotated image of the Grafana panel query editor
    points:
      - x_coord: 1
        y_coord: 50
        content: |
          **Sidebar**

          The sidebar displays queries, expressions, and transformations as color-coded cards with visual indicators for state, like error, hidden, and disabled, while a footer tracks your total item count.
      - x_coord: 13
        y_coord: 8
        content: |
          **Data/Alerts buttons**

          Click the buttons to move between data pipeline and related alerts. In **Alerts**, you have the option to start creating a alert rule.
      - x_coord: 24
        y_coord: 8
        content: |
          **Stacked view icon**

          The [stacked view](#navigate-the-query-editor) displays all of your queries, expressions, and transformations in a single list in the editor pane.
      - x_coord: 18
        y_coord: 94
        content: |
          **Multi-select**

          Click **Select...** in the sidebar footer to enter multi-select mode, then check the items you want to work with so you can take bulk actions. You can also press the `Shift` key while you click to select a range. If all items in your selection are queries, you can change the data source for all of them at once.
      - x_coord: 3.5
        y_coord: 27
        content: |
          **Queries & expressions**

          The list of queries and expressions you've written. Click a card in the sidebar to display that query or expression in the editor pane on the right. Click the blue plus sign to add a new query, add a saved query, or an expression. For more information about expressions, refer to [Use expressions to manipulate data](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/panels-visualizations/query-transform-data/expression-queries/).
      - x_coord: 3.5
        y_coord: 69
        content: |
          **Transformations**

          The list of all the transformations you've added. Click the blue plus sign to add a new transformation.
      - x_coord: 99
        y_coord: 50
        content: |
          **Editor pane**
      - x_coord: 46
        y_coord: 8
        content: |
          **Data source selector**

          Select the data source to query. For more information about data sources, refer to [Data sources](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/datasources/).
      - x_coord: 51
        y_coord: 8
        content: |
          **Query name editor**

          The workspace for creating and configuring queries, expressions, and transformations. It displays the selected item from the sidebar and provides controls to edit configuration, switch between available editing modes, configuring options, and running queries to inspect results.
      - x_coord: 96
        y_coord: 27
        content: |
          **Builder/Code modes**

          Click the button to switch between builder and code editor modes when creating queries for some data sources.
      - x_coord: 33
        y_coord: 87
        content: |
          **Query options**

          Click **Query options** in the footer of the editor pane to access options set maximum data retrieval parameters and query execution time intervals.
      - x_coord: 90.5
        y_coord: 87
        content: |
          **Query inspector button**

          Click **Inspect queries** in the footer of the editor pane to open the query inspector panel, where you can view and optimize your query.
---

# Query and transform data

Grafana supports many types of [data sources](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/datasources/).
Data source {{< term "query" >}}queries{{< /term >}} return data that Grafana can {{< term "transformation" >}}transform{{< /term >}} and visualize.
Each data source uses its own query language, and data source plugins each implement a query-building user interface called a _query editor_.

## About queries

Grafana panels communicate with data sources using queries, which retrieve data for the visualization.
A query is a question written in the query language used by the data source.

You can configure query frequency and data collection limits in the panel's data source options.
Grafana supports up to 26 queries per panel.

{{< admonition type="note" >}}
You **must** be familiar with a data source's query language.
For more information, refer to [Data sources](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/datasources/).
{{< /admonition >}}

### Query editors

Each data source's query editor provides a customized user interface that helps you write queries that take advantage of its unique capabilities.

Because of the differences between query languages, each data source query editor looks and functions differently.
Depending on your data source, the query editor might provide auto-completion features, metric names, variable suggestions, or a visual query-building interface.

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-query-editor-v13.1.png" max-width="750px" alt="The Prometheus query editor" >}}

For details on a specific data source's unique query editor features, refer to its documentation:

- For data sources included with Grafana, refer to [Built-in core data sources](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/datasources/#built-in-core-data-sources), which links to each core data source's documentation.
- For data sources installed as plugins, refer to the documentation for the plugin.
  - Data source plugins in the Grafana [plugin catalog](/grafana/plugins/) link to or include their documentation in their catalog listings.
    For details about the plugin catalog, refer to [Plugin management](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/plugin-management/).
  - For links to Grafana Enterprise data source plugin documentation, refer to the [Enterprise plugins index](https://grafana.com/docs/plugins/).

### Query syntax

Each data source uses a different query languages to request data.
For details on a specific data source's unique query language, refer to its documentation.

**PostgreSQL example:**

```
SELECT hostname FROM host WHERE region IN($region)
```

**PromQL example:**

```
query_result(max_over_time(<metric>[${__range_s}s]) != <state>)
```

### Special data sources

Grafana also includes three special data sources: **Grafana**, **Mixed**, and **Dashboard**.
For details, refer to [Data sources](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/datasources/)

## Saved queries

{{< admonition type="note" >}}
Saved queries is only available on Grafana Enterprise and Grafana Cloud.
{{< /admonition >}}

You can save queries that you've created so they can be reused by you and others in your organization.
This helps users across your organization create dashboards without having to create their own queries or know a query language.
It also helps you avoid having several users build the same queries for the same data sources multiple times.

Saved queries are supported in:

- [Dashboards](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/create-dashboard/#create-a-dashboard)
- [Explore](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/explore/query-editor/)
- [Annotations](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/annotate-visualizations/#add-annotation-queries)
- [Notebooks](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/notebooks)

Learn more about saved queries:

- [Saved queries dialog box](#saved-queries-dialog-box)
- [Saved queries page and inline previews](#saved-queries-page-and-inline-previews)
- [Roles, permission, and RBAC](#roles-permissions-and-rbac)
- [How to save a query](#save-a-query)
- [Variables in saved queries](#variables-in-saved-queries)
- [Manage saved queries as code](#manage-saved-queries-as-code)
- [Known limitations](#known-limitations)

### Saved queries dialog box

The **Saved queries** dialog box gives you access to all the saved queries in your organization:

{{< figure src="/media/docs/grafana/dashboards/screenshot-saved-queries-v13.0.png" max-width="750px" alt="List of saved queries" >}}

To access saved queries:

- Click **Replace** in the query editor pane.
- Click the blue plus sign in the query editor sidebar and select **Add saved query**.

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-add-save-reuse-query-v13.1.png" max-width="750px" alt="Access saved queries" >}}

Clicking **Add saved query** adds an additional query, while clicking **Replace** updates your configured query.

{{< admonition type="note" >}}
To review your saved queries, press `Ctrl + K` or `Cmd + K` to open the command palette and search "Saved queries".
From this view, you can also select a query to open in Explore.
{{< /admonition >}}

From the **Saved queries** dialog box, you can:

- Search for queries by data source name, query content, title, or description.
- Sort queries alphabetically or by creation date.
- Filter by data source name, author name, and tags. The tag filter uses the `OR` operator, while the others use the `AND` operator. Use the **Remember filters** switch to persist your filter selections across sessions in your local storage.
- Star queries so that they appear in the **Starred queries** filter view.
- Duplicate or delete a saved query.
- Edit a query title, description, or tags.

You can apply all the same search, filter, and sort options in the **Starred queries** filter view.

To edit the query itself, close the dialog box, go to **Dashboards** > **Saved queries**, open the query, and click **Edit**.
This option requires access to the [Saved queries page](#saved-queries-page-and-inline-previews).

{{< admonition type="tip">}}
When you select a query with a Loki, Mimir, Tempo, or Pyroscope data source, the **Saved queries** dialog box displays a **Drilldown** button.
Click the button to open the associated Drilldown app, while maintaining the context of the query.
Learn more about these apps in the [Drilldown documentation](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/simplified-exploration/).
{{< /admonition >}}

### Saved queries page and inline previews

The **Saved queries** page lets you create, edit, and preview queries without leaving Saved queries.
This experimental experience requires the `grafana.savedQueriesPage` feature toggle.
If you don't have access to this experience, you can still use the existing dialog box and open queries in Explore.
For information about feature availability, refer to [Feature toggles](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/feature-toggles/).

You need saved-query write permissions to create or edit queries.
For details, refer to [Roles, permissions, and RBAC](#roles-permissions-and-rbac).

#### Create or edit a query

Use the Saved queries page to compose a new query or update a query you've already saved:

1. In the navigation menu, go to **Dashboards** > **Saved queries**.
1. Click **New query**, or open an existing query and click **Edit**.
1. Choose a data source and enter your query in its query editor.
   For a new query, you can choose any available data source.
   For an existing query, you can switch to another instance of the same data source type.
1. Enter or update the title, description, and tags as needed.
1. Click **Run query** to preview the current query, or press `Ctrl + Enter` or `Cmd + Enter` while editing.
1. Click **Save** to persist your query and metadata.

Opening the editor and changing fields don't start the first run. Click **Run query** or use its keyboard shortcut to start it.
After the first run, some data source editors run the query again when you change a field.
Running a query doesn't save your edits, and **Cancel** on an in-flight run stops execution without saving or discarding the edits.
If you leave an editor with unsaved changes, Grafana asks you to confirm that you want to discard them.
Saving an edit updates the stored query for everyone who can access it.
To keep the original query unchanged, duplicate it before editing.
For saved queries with multiple targets, the editor shows the first target and leaves the others unchanged.

If **Add from recent queries** is available, click it and choose **Save query** on a history entry to use that entry as the starting point for a new saved query.
Review the query, data source, and description, then click **Save**.
If a history entry contains multiple queries, this action uses its first query.
This option also requires the `queryHistory.recentQueriesUI` feature toggle.
To start a new query in Explore, click **New query in Explore**.
If the edit drawer can't embed your data source's query editor, click **Edit in Explore** to edit the saved query there.

#### Preview and select a saved query in a picker

From Explore or a dashboard query editor, open the **Saved queries** picker and choose a query from the list.
On narrow screens, click **Filters** to expand the additional filters or **Back to query list** to choose another query.

1. (Optional) Click **Preview results** to run the query using the current editor's time range and variable values. A preview doesn't add a query to the editor or change the saved query.
1. Click **Select query** to add it to your current editor.

To change the saved query, click **Edit saved query**. Grafana opens the edit drawer on the Saved queries page in a new tab and leaves your picker open.
When you return after saving an edit, the picker keeps the query selected and clears outdated results without running the query again. To inspect the updated results, click **Preview results** again. You can also click **Select query** without previewing.

#### Preview query results

Open a saved query's detail page and click **Run query**.
Grafana chooses a visualization for the returned data.
After results load, you can choose another visualization, change the relative time range, or hide the results preview.
On narrow surfaces, the visualization and time range controls appear as icon buttons.

Visualization, time range, and preview visibility changes don't update the saved query.
Changing a template variable override in the preview doesn't change the saved query.
If the query fails, the preview displays the error.
If it returns no data, try another time range or edit the query.

### Roles, permissions, and RBAC

Saved queries support role-based access controls.
By default, saved queries have two RBAC roles:

- **Writer**: Create, update, and delete all saved queries.
- **Reader**: Reuse saved queries.

If you used saved queries prior to the addition of RBAC support in Grafana v12.4, Grafana user roles are mapped as follows:

- Admin > Writer
- Editor > Writer
- Viewer > Reader

### Save a query

To save a query you've created:

1. From the query editor, click the **Save**:

   {{< figure src="/media/docs/grafana/panels-visualizations/screenshot-save-query-v13.1.png" max-width="750px" alt="Save a query" >}}

1. In the **Saved queries** dialog box, enter a title for the query that makes it easier to find later.
1. (Optional) Enter a description and relevant tags.
1. Click **Save**.

### Variables in saved queries

If a saved query includes variables, you can substitute the variables in the query without modifying it.
This is useful in environments where variable names or available values differ between dashboards.

You can map the original variables to either:

- A variable in your dashboard
- A custom value that you enter

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-saved-query-variable-v13.0.png" max-width="450px" alt="A saved query with substituted variables" >}}

Grafana applies your selections to the query before inserting it into the dashboard.
However, the substitutions only apply to the query when it's reused, and the original saved query remains unchanged.

### Manage saved queries as code

You can manage saved queries as code with the Grafana Terraform provider, which lets you version-control your query library and keep it consistent across instances.
For more information, refer to [Manage saved queries using Terraform](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/terraform/grafana-resources/manage-saved-queries/).

### Known limitations

- No validation is performed when you save a query, so it's possible to save an invalid query. You should confirm the query is working properly before you save it.
- You can save a maximum of 1000 queries.

## Navigate the query editor

A panel's query editor has the following elements.
Hover your cursor over a number to display information about the query editor element.

{{< image-map key="query-editor" >}}

Grafana organizes queries, expressions, and transformations into rows, each with its own card and editor pane.
Queries and expressions are identified with a letter (A, B, C, and so on) by default.

You can also rearrange the order of elements by dragging and dropping the cards in the list.

When you hover your cursor over the cards, a blue plus sign appears beside the card.
You can use that to add queries, expressions, or transformations in that position.
Hovering your cursor over a card also displays duplicate, hide, and delete actions for a specific data element:

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-query-editor-card-actions-v13.1.png" max-width="250px" alt="Query card on hover showing available actions." >}}

For pipelines with many queries, expressions, or transformations, you can expand the sidebar to full height to see everything at once:

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-query-editor-expanded-v13.1.png" max-width="750px" alt="Query editor with expanded sidebar" >}}

You can also use the stacked view to see all of the data elements at once in the editor pane.
In this view, when you click a card, it takes you to the corresponding element:

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-query-editor-stacked-view-v13.1.png" max-width="750px" alt="Query editor in stacked view" >}}

## Add a query

A query returns data that Grafana visualizes in dashboard panels.
When you create a panel, Grafana automatically selects the default data source.

To add a query to a panel, follow these steps:

1. Hover the cursor over any part of the panel to which you're adding a query and click **Configure visualization**.

   The panel opens in edit mode with a first query card added and selected in the query editor pane.

1. In the editor pane, click the **Data source** drop-down menu and select a data source.

   If you're creating a new dashboard, you'll be prompted to select a data source when you add the first panel.

1. Click **Query options** to configure the maximum number of data points you need.

   For more information about query options, refer to [Query options](#query-options).

1. To create a query, do one of the following:
   - Write or construct a query in the query language of your data source.
   - Click **Replace** to reuse a saved query.

   {{< admonition type="note" >}}
   [Saved queries](#saved-queries) is only available on Grafana Enterprise and Grafana Cloud.
   {{< /admonition >}}

1. (Optional) To [save the query](#save-a-query) for reuse, click the **Save** in the editor pane.
1. (Optional) In the sidebar, click the blue plus sign next to **Queries & Expressions** and select **Add query** or **Add saved query** to add more queries as needed.

1. Click **Run queries** in the editor pane.

Grafana queries the data source and visualizes the data.

## Manage queries

The following table describes actions you can take for each query:

<!-- prettier-ignore-start -->
| Icon    | Description                                  |
| ------- | -------------------------------------------- |
| {{< figure src="/media/docs/grafana/panels-visualizations/replace-query-icon-v13.1.png" max-width="30px" max-height="30px" alt="Replace query icon" >}} | Replace the configured query with a saved query. For more information, refer to [Saved queries](#saved-queries) (Enterprise and Cloud only). |
| {{< figure src="/media/docs/grafana/panels-visualizations/save-to-query-icon.png" max-width="30px" max-height="30px" alt="Save query icon" >}} | Save query. Saves the query so it can be reused. Access saved queries by clicking **Replace**. For more information, refer to [Saved queries](#saved-queries) (Enterprise and Cloud only). |
| {{< figure src="/media/docs/grafana/panels-visualizations/create-recorded-query-icon.png" max-width="30px" max-height="30px" alt="Create recorded query icon" >}} | Create [recorded queries](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/recorded-queries/) so you can see trends over time by taking a snapshot of a data point on a set interval (Enterprise and Cloud only). |
| {{< figure src="/static/img/docs/queries/hide-query-icon-7-0.png" max-width="30px" max-height="30px" alt="Hide icon" >}} | Hides a query. Grafana does not send hidden queries to the data source. |
| {{< figure src="/static/img/docs/queries/remove-query-icon-7-0.png" max-width="30px" max-height="30px" alt="Remove icon">}} | Removes a query. Removing a query permanently deletes it, but sometimes you can recover deleted queries by reverting to previously saved versions of the panel. |
| {{< figure src="/static/img/docs/queries/duplicate-query-icon-7-0.png" max-width="30px" max-height="30px" alt="Duplicate icon" >}} | Copies a query. Duplicating queries is useful when working with multiple complex queries that are similar and you want to either experiment with different variants or do minor alterations. Click the **More query actions** menu to access this option. |
| {{< figure src="/static/img/docs/queries/query-editor-help-7-4.png" max-width="30px" max-height="30px" alt="Help icon" >}} | Toggles query editor help. If supported by the data source, click this icon to display information on how to use the query editor or provide quick access to common queries. Click the **More query actions** menu to access this option. |
<!-- prettier-ignore-end -->

## Query options

Click **Query options** in the footer of the editor pane to see settings for the selected data source.
Changes you make here affect only queries made in this panel.

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-query-options-v13.1.png" max-width="750px" alt="Data source query options" >}}

Grafana sets defaults that are shown in dark gray text.
Changes are displayed in white text.
To return a field to the default setting, delete the white text from the field.

### Max data points

If the data source supports it, this sets the maximum number of data points for each series returned.
If the query returns more data points than the max data points setting, then the data source reduces the number of points returned by aggregating them together by average, max, or another function.

You can limit the number of points to improve query performance or smooth the visualized line.
The default value is the width (or number of pixels) of the graph, because you can only visualize as many data points as the graph panel has room to display.

Because the default depends on the panel’s pixel width, the same dashboard can show a different visual representation of the data depending on the panel’s size on screen.
When you open a panel by clicking the **Expand** icon in the actions tooltip, or by pressing `v`, the panel expands to fill the window.
This doesn’t change the dashboard’s grid layout, but it gives the panel more pixels to render with.
With more pixels, Grafana can request more data points, which increases the resolution and reduces the step size between points.
As a result, the same query can return a more detailed series in view mode than in the dashboard grid.

To get a consistent visual representation in both views, set **Max data points** to a fixed value.
For example, if you set it to `100`, Grafana requests no more than 100 points, regardless of the panel’s pixel width.
This means the query resolution remains more consistent whether the panel is in the dashboard grid or in view mode.

{{< admonition type="note" >}}
**Max data points** defaults to the panel’s pixel width, so resizing a panel changes how many points the data source returns. This affects not only the visual resolution, but also any values calculated from that data, such as transformations, reducer calculations (the **Calculation** option in visualizations like Stat, Gauge, and Bar gauge), and expressions. If a panel’s computed value shifts with its size, set **Max data points** to a fixed value, or set **Min interval** to stabilize the resolution.
{{< /admonition >}}

With streaming data, Grafana uses the max data points value for the rolling buffer.
Streaming is a continuous flow of data, and buffering divides the stream into chunks.
For example, Loki streams data in its live tailing mode.

### Min interval

Sets a minimum limit for the automatically calculated interval, which is typically the minimum scrape interval.
If a data point is saved every 15 seconds, you don't benefit from having an interval lower than that.
You can also set this to a higher minimum than the scrape interval to retrieve queries that are more coarse-grained and well-functioning.

{{< admonition type="note" >}}
The **Min interval** corresponds to the min step in Prometheus. Changing the Prometheus interval can change the start and end of the query range because Prometheus aligns the range to the interval. Refer to [Min step](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/datasources/prometheus/query-editor/#min-step) for more details.
{{< /admonition >}}

### Interval

Sets a time span that you can use when aggregating or grouping data points by time.

Grafana automatically calculates an appropriate interval that you can use as a variable in templated queries.
The `$__interval` variable returns a formatted duration string, such as `2m` or `1d`. The `$__interval_ms` variable returns the interval in milliseconds.

Intervals are typically used in aggregation functions like sum or average.
For example, this is a Prometheus query that uses the interval variable: `rate(http_requests_total[$__interval])`.

This automatic interval is calculated based on the width of the graph.
As the user zooms out on a visualization, the interval grows, resulting in a more coarse-grained aggregation.
Likewise, if the user zooms in, the interval decreases, resulting in a more fine-grained aggregation.

For more information, refer to [Built-in variables](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/built-in-variables).

### Relative time

Overrides the relative time range for individual panels, which causes them to be different than what is selected in the dashboard time picker in the top-right corner of the dashboard.
You can use this to show metrics from different time periods or days on the same dashboard.

{{< admonition type="note">}}
Panel time overrides have no effect when the dashboard's time range is absolute.
{{< /admonition >}}

| Example          | Relative time field |
| ---------------- | ------------------- |
| Last 5 minutes   | `now-5m`            |
| The day so far   | `now/d`             |
| Last 5 days      | `now-5d/d`          |
| This week so far | `now/w`             |
| Last 2 years     | `now-2y/y`          |

{{< docs/play title="Time range override" url="https://play.grafana.org/d/000000041/" >}}

### Time shift

Overrides the time range for individual panels by shifting its start and end relative to the time picker.
For example, you can shift the time range for the panel to be two hours earlier than the dashboard time picker.

{{< admonition type="note">}}
Panel time overrides have no effect when the dashboard's time range is absolute.
{{< /admonition >}}

| Example              | Time shift field |
| -------------------- | ---------------- |
| Last entire week     | `1w/w`           |
| Two entire weeks ago | `2w/w`           |
| Last entire month    | `1M/M`           |
| This entire year     | `1d/y`           |
| Last entire year     | `1y/y`           |

{{< admonition type="caution">}}
Avoid using bare month offsets such as `1M` without a rounding suffix.
Because calendar months vary in length, a plain `1M` shift can produce inconsistent results.
For example, shifting from a 30-day month might truncate the end date unexpectedly.

Use `1M/M` instead to snap the shifted range to true calendar month boundaries.
The `/M` suffix rounds the start and end of the shifted range down to the beginning of the month, ensuring consistent behavior regardless of the current month's length.
{{< /admonition >}}

### Cache timeout

This option is visible only if it's available in the data source.
It overrides the default cache timeout if your time series store has a query cache.
Specify this value as a numeric value in seconds.
