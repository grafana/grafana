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
title: Dashboard controls
description: Add and manage a dashboard controls
weight: 200
---

# Dashboard controls

In the **Dashboard controls** section of the sidebar, you can add variables, annotation queries, dashboard links, questions, and controls to filter and group data, without leaving the dashboard.

{{< figure src="/media/docs/grafana/dashboards/screenshot-dashboard-controls-v13.1.png" max-width="400px" alt="Dashboard controls in the Dashboard options sidebar view" >}}

When you add a filter, variable, annotation query, or link, the sidebar opens with the configuration options for the new control.

## Add filters and group by controls

<!-- vale Grafana.WordList = NO -->
<!-- vale Grafana.Spelling = NO -->

{{< admonition type="note" >}}
The **Filter and Group by** feature renames the **Ad hoc filters** variable and extends it by adding grouping for Prometheus and Loki data sources.
However, in the dashboard schema, it's still referred to as `"kind": "AdhocVariable"` under the `variables` schema property.
{{< /admonition >}}

<!-- vale Grafana.WordList = YES -->
<!-- vale Grafana.Spelling = YES -->

{{< shared-snippet path="/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/filter-group-by/index.md" id="add-filter-group-by" >}}

For more detailed information on the **Filter and Group by** option, refer to the full [Filter and group by controls documentation](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/filter-group-by/).

## Add variables

To add a variable, follow these steps:

{{< docs/list >}}

{{< shared-snippet path="/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/index.md" id="add-variable" >}}

1. Complete the variable configuration. For more detailed configuration information, click the one of the following links to complete the steps for adding your selected variable type:

{{< column-list >}}

- [Query](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-query-variable)
- [Custom](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-custom-variable)
- [Textbox](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-text-box-variable)
- [Constant](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-constant-variable)
- [Data source](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-data-source-variable)
- [Interval](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-an-interval-variable)
- [Switch](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-switch-variable)

{{< /column-list >}}

1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

{{< /docs/list >}}

For more detailed information on variables, refer to the full [Variables documentation](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/).

## Add annotation queries

To add an annotation query, follow these steps:

{{< shared-snippet path="/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/annotate-visualizations/index.md" id="add-annotation-query" >}}

For more detailed information about annotations, refer to the full [Annotations documentation](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/annotate-visualizations/).

## Add links

For more detailed information on dashboard links, refer to the full [Dashboard links documentation](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/manage-dashboard-links/).

### Add links to dashboards

To add a link to another dashboard at the top of your current dashboard, follow these steps:

{{< docs/list >}}

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. Click the **Add new element** icon (blue plus sign).
1. Click **Link**.

{{< shared-snippet path="/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/manage-dashboard-links/index.md" id="add-dashboard-link" >}}

1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

{{< /docs/list >}}

### Add a URL link to a dashboard

Add a link to a URL at the top of your current dashboard.
You can link to any available URL, including dashboards, panels, or external sites.
You can even control the time range to ensure the user is zoomed in on the right data in Grafana.

To add a URL link to your dashboard, follow these steps:

{{< docs/list >}}

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. Click the **Add new element** icon (blue plus sign).
1. Click **Link**.

{{< shared-snippet path="/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/manage-dashboard-links/index.md" id="url-dashboard-link" >}}

1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

{{< /docs/list >}}

## Add questions

{{< admonition type="note" >}}
Dashboard questions is an [experimental](https://grafana.com/docs/release-life-cycle/#experimental) feature.
It's disabled by default.
{{< /admonition >}}

Questions let you save the questions worth asking about a dashboard, a row, or a tab, such as "What changed since the previous period?"
A plugin then offers each question to viewers in the dashboard controls.
For example, Grafana Assistant shows each question as a button that viewers click to get an answer based on the panels the question is about.
To learn what viewers see, refer to [Ask questions about a dashboard](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/use-dashboards/#ask-questions-about-a-dashboard).

### Before you begin

To add questions, you need the following:

- The `grafana.dashboardQuestions` feature toggle enabled.
  For more information, refer to [Enable the feature toggle](#enable-the-feature-toggle).
- A plugin that offers questions to viewers, such as [Grafana Assistant](https://grafana.com/docs/grafana-cloud/machine-learning/assistant/introduction/).
- A dashboard that saves in the latest dashboard schema, which is the default when you edit dashboards with the sidebar.
  The earlier schema doesn't store questions.

If any of these is missing, the **Question** option and the **Questions** section don't appear.

#### Enable the feature toggle

The `grafana.dashboardQuestions` feature toggle is disabled by default.
While it's disabled, Grafana keeps questions that are already saved on a dashboard, but doesn't show them to viewers or let you edit them.

To enable it, add the following to your Grafana configuration file and restart Grafana:

```ini
[feature_toggles]
enable = grafana.dashboardQuestions
```

To set a feature toggle in other ways, such as environment variables, refer to the [`feature_toggles` section of Configure Grafana](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#feature_toggles).

### Add a question

To add a question, follow these steps:

{{< docs/list >}}

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. (Optional) To ask the question about a row or tab, select that row or tab.
1. Click the **Add new element** icon (blue plus sign).
1. Click **Question**.

   The question is added to the row or tab you selected, or to the dashboard if you didn't select one.
   To add a question to a row or tab later, open its settings and click **Add question** in the **Questions** section.

1. In the **Question** field, enter the question that viewers ask, for example, `What changed since the previous period?`
1. (Optional) In the **Title** field, enter a short label, for example, `What changed?`

   Viewers see the title instead of the question.
   If you leave it empty, viewers see the question.

1. (Optional) In **Source panels**, pick the panels to answer the question from.

   If you don't pick any panels, the question is answered from every panel in the dashboard, row, or tab that the question is saved on.
   Only panels with queries appear in the list.

1. (Optional) For a dashboard-level question, toggle on the **Show in controls menu** switch to show the question in the dashboard controls menu instead of above the dashboard.
1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.

{{< /docs/list >}}

While you edit the dashboard, each question appears as its own control.
Click a question to ask it and refine it based on the answer.
Hover your cursor over a question to display the actions tooltip, which has the following options: **Question settings**, **Duplicate**, and **Delete**.

### Where questions appear

Dashboard-level questions appear above the dashboard, next to the other dashboard controls, or in the dashboard controls menu.
Row and tab questions appear above the panels of that row or tab, and only while the row is expanded or the tab is selected.
Rows and tabs don't have a controls menu, so their questions always appear above their panels.

When you duplicate, copy, or paste a row or tab, its questions point at the new copies of the panels you picked.
In a repeated row or tab, questions only appear in the first repeat.

## Manage dashboard controls

After you add dashboard controls, you can manage them from the dashboard options.
You can also hover your cursor over a control on the dashboard to display the actions tooltip, and then click the settings icon, for example **Variable settings**, to open that control in the sidebar.
The tooltip also appears when keyboard focus moves onto the control.

In the dashboard options view, the sidebar includes collapsible sections for filters, variables, annotations, links, and [questions](#add-questions), including hidden controls that aren't otherwise visible on the dashboard:

{{< figure src="/media/docs/grafana/dashboards/screenshot-dashboard-controls-mgmt-v13.1.png" max-width="450px" alt="Dashboard controls in the Dashboard options sidebar view" >}}

To manage dashboard controls, follow these steps:

1. Click the **Dashboard options** icon in the sidebar.
1. In the sidebar, expand the appropriate collapsible section.
1. Do one or more of the following:
   - **Edit**: Click the **Edit** icon on the control to open it in the sidebar so you can make updates.
   - **Reorder**: Drag and drop controls to reorder them.
   - **Change display**: Drag and drop controls between sub-sections **Above dashboard**, **Controls menu**, and **Hidden** to update the control display option. Note that links and questions can't be hidden.
   - **Duplicate or delete**: Click the **Duplicate** or **Delete** icon on the control.

   To manage the questions on a row or tab, open its settings and expand the **Questions** section.
   You can reorder, edit, duplicate, and delete them there.

   {{< admonition type="tip" >}}
   To get back to controls management from configuration, click the **Dashboard options** icon.
   {{< /admonition >}}

1. Make any other changes as needed.
1. Click **Save**.
1. (Optional) Enter a description of the changes you've made.
1. Click **Save**.
1. Select **Viewing** in the dashboard mode drop-down list.
