---
keywords:
  - variables
  - cross-dashboard
  - standard
labels:
  products:
    - cloud
    - enterprise
    - oss
title: Cross-dashboard variables
description: Add variables that you can use across dashboards, globally or by folder.
weight: 150
---

# Cross-dashboard variables

Unlike variables that are specific to the dashboard in which you build them, you can create _cross-dashboard variables_ for use across multiple dashboards.
These variables help ensure consistent naming across your organization and eliminate the need to re-create the same variables every time you add a new dashboard.

You can scope cross-dashboard variables in two ways:

- **Globally**: Available to all dashboards in the organization.
- **By folder**: Available only to the dashboards in the same folder as the variable.

The **Dashboards > Variables** page lists cross-dashboard variables, showing which ones are available globally or by folder.
In the following image, there are variables in "Core metrics" and "Grafana Cloud" folders and then a number of variables that aren't in any folders; these ones are global:

![Cross-dashboard variables page](/media/docs/grafana/dashboards/screenshot-cross-dash-variables-v13.3.png)

When you add cross-dashboard variables to a dashboard, only the ones that share the same scope as your dashboard are available for you to select.

For example, in the preceding image, there are two variables in the "Core metrics" folder.
The following image shows a dashboard in the "Core metrics" folder.
As a result, the variables in the "Core metrics" folder are available to that dashboard, as well as all the global variables:

![Available cross-dashboard variables in dashboard sidebar](/media/docs/grafana/dashboards/screenshot-cross-dash-variables-sidebar-v13.3.2.png)

Variables in other folders aren't available to that dashboard.

## Create cross-dashboard variables

You can create cross-dashboard variables in two places:

- **The Variables page**: Create a variable without leaving the list of cross-dashboard variables.
- **A dashboard**: Create a variable while you're editing a dashboard, so you can build its query with the dashboard's time range and data sources. The dashboard starts using the variable right away.

### Create cross-dashboard variables on the Variables page

<!-- prettier-ignore-start -->

To create cross-dashboard variables on the **Variables** page, follow these steps:

1. Navigate to **Dashboards > Variables**.
1. Click **+ New variable**.
1. Set the following general variable properties:

   | Option        | Description                                                                                                                            |
   | ------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
   | Folder        | Set the availability of the variable. To allow the variable to be used in all of the organization's dashboards, select **Dashboards**. |
   | Variable type | Choose a variable type.                                                                                                                |
   | Name          | Enter a name for the variable.                                                                                                         |
   | Label         | (Optional) Enter the display name for the variable drop-down list. If you leave this empty, then the variable name is used.            |
   | Description   | <p>(Optional) Enter a description of the variable. When you add a description, an info icon appears next to the variable name on the dashboard. Hover your cursor over the icon to display the description.</p><p>Descriptions support links. You can use Markdown-style links like `[link text](https://example.com)`, or paste bare URLs like `https://example.com`. Only `http` and `https` URLs render as clickable links—other protocols display as plain text.</p>  |
   | Display       | Choose where the variable displays:<ul><li>**Above dashboard**: The variable drop-down list displays above the dashboard with the variable **Name** or **Label** value. This is the default.</li><li>**Above dashboard, label hidden**: The variable drop-down list displays above the dashboard, but without showing the name of the variable.</li><li>**Controls menu**: The variable displays in the dashboard controls menu instead of above the dashboard. The dashboard controls menu appears as a button in the dashboard toolbar.</li><li>**Hidden**: No variable drop-down list displays on the dashboard.</li></ul>           |

1. Click one of the following links to complete the steps for adding your selected variable type:
   - [Query](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-query-variable)
   - [Custom](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-custom-variable)
   - [Textbox](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-text-box-variable)
   - [Constant](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-constant-variable)
   - [Data source](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-data-source-variable)
   - [Interval](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-an-interval-variable)
   - [Switch](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/add-template-variables/#add-a-switch-variable)

<!-- prettier-ignore-end -->

### Create cross-dashboard variables from a dashboard

When you add a new variable to a dashboard, you can set its scope to **Folder** or **Global** instead of keeping it on the dashboard.
Grafana creates the cross-dashboard variable from the settings you entered, replaces the dashboard's own copy with it, and adds it to the dashboard.

Before you begin, ensure you have the following:

- Permission to create variables (`variables:create`) and to save the dashboard.
- To create a global variable, the Admin role.
- To create a folder variable, permission to edit the dashboard's folder. The dashboard must already be saved in that folder, not in the root **Dashboards** folder.

If you don't meet any of these requirements, the **Scope** option doesn't appear, and options you can't use are hidden.

To create a cross-dashboard variable from a dashboard, follow these steps:

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. Click the **Add new element** icon in the toolbar and select **Variable**.

   You can also click the **Add** (plus sign) icon at the top of the dashboard and select **Variable**.

1. Choose a variable type from the list.
1. Under **Scope**, select one of the following options:
   - **Folder**: Dashboards in the same folder as this dashboard can use the variable.
   - **Global**: Any dashboard in the organization can use the variable.
1. Enter a **Name** for the variable and configure the rest of its options.

   The name must not already be used by a variable in the scope you chose.
   For a global variable, the name also must not be used by a variable in the dashboard's folder, because the dashboard would use the folder variable instead.

1. Click **Create folder variable** or **Create global variable**.

   Grafana creates the variable immediately, and the dashboard uses it in place of its own copy.
   To keep the dashboard on its own copy instead, click **Keep on this dashboard**.

1. Click **Save**.
1. Enter an optional description of your changes and click **Save**.

You must save the dashboard to keep using the new variable on it.
If you discard your dashboard changes, the cross-dashboard variable still exists, but it isn't added to this dashboard.

The **Scope** option is only available while you add a new variable.
It isn't available for existing dashboard variables or for variables that you add to rows or tabs.

If the new variable refers to a variable that exists only on this dashboard, such as a `$datasource` variable, it doesn't work on other dashboards unless they have a variable with the same name.

To provision cross-dashboard variables as code, refer to [Provision cross-dashboard variables using Terraform](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/terraform/grafana-resources/terraform-cross-dashboard-variables/).

## Add cross-dashboard variables to a dashboard

You can choose which existing cross-dashboard variables to add to dashboards you create.
Only variables that share the same scope as your dashboard are available for you to select.
To create a new cross-dashboard variable and add it to a dashboard in one step, refer to [Create cross-dashboard variables from a dashboard](#create-cross-dashboard-variables-from-a-dashboard).

To add cross-dashboard variables to a dashboard, follow these steps:

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. Click the **Add new element** icon in the sidebar and select **Variable**.

   You can also click the **Add** (plus sign) icon at the top of the dashboard and select **Variable**.

1. Select the **Global or folder variable** variable type.
1. Select the variables you want to add to the dashboard:

   ![Cross-dashboard variable selected and added above dashboard](/media/docs/grafana/dashboards/screenshot-cross-dash-variable-selected-v13.3.2.png)

   To add every global variable available, select **All global** and to add every folder variable available, select **All folder**.

1. Update variable values as needed.
1. Click **Save**.
1. Enter an optional description of your changes and click **Save**.

   To save the variable values you selected for this dashboard, select **Update default variable values** before you save.
   For more information, refer to [Save dashboard-specific values](#save-dashboard-specific-values).

1. Select **Viewing** in the dashboard mode drop-down list.

After you've added cross-dashboard variables to a dashboard, you can view its settings or remove it by way of the dashboard sidebar.
To edit the variable, go to **Dashboards > Variables**.

## Save dashboard-specific values

Different dashboards can use different values for the same cross-dashboard variable.
When you save a value on a dashboard, Grafana stores it with that dashboard.
The variable definition stays the same, and other dashboards that use the variable keep their own values.

To save dashboard-specific values for cross-dashboard variables, follow these steps:

1. Navigate to the dashboard you want to update.
1. Select **Editing** in the dashboard mode drop-down list.
1. Select the values you want for the cross-dashboard variables.
1. Click **Save**.
1. Select the **Update default variable values** checkbox.

   The **Changes** tab lists the saved values, along with the scope of each variable.

1. Enter an optional description of your changes and click **Save**.

When the dashboard loads, Grafana uses the first available value for each cross-dashboard variable in the following order:

1. The value in the URL, for example `var-env=prod`.
1. The value saved on the dashboard.
1. The default value in the variable definition.

Grafana only saves values that differ from the default value in the variable definition.
If you later change the default value in the variable definition, dashboards that don't have their own saved value use the new default.

A saved value applies only to the variable it was saved for.
Grafana ignores the saved value if the dashboard now uses a different variable with the same name.
For example, this happens when a folder variable with the same name now overrides the global variable, or when you move the dashboard to another folder.

You can save dashboard-specific values for query, custom, data source, interval, and text box variables.

When you save a copy of the dashboard with **Save as**, the copy keeps the values currently selected on the dashboard.

## Rename, move, or delete cross-dashboard variables

Dashboards select cross-dashboard variables by name, and Grafana doesn't update them when you change a variable.
If you rename or delete a variable, the dashboards that use it lose it.
If you move a global variable to a folder, only the dashboards in that folder can use it.

Before you confirm one of these changes, Grafana lists the following dashboards:

- Dashboards that use the variable.
- Dashboards that might use the variable, because they have **All global** or **All folder** selected, or use another variable that gets its data source from it.

Dashboards that you don't have access to are counted, but not listed.
If Grafana can't check which dashboards use the variable, you see a warning instead, and dashboards might still use it.

## Find and promote shared variables

{{< admonition type="note" >}}
This feature is available in [Grafana Enterprise](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/introduction/grafana-enterprise/) and [Grafana Cloud](https://grafana.com/docs/grafana-cloud/).
{{< /admonition >}}

If you already have many dashboards, the same variable is often defined separately in each one.
The shared variables tool scans your dashboards, finds variables that are defined identically in more than one dashboard, and recommends promoting them to cross-dashboard variables.
When you promote a variable, the tool creates a cross-dashboard variable and updates the selected dashboards to reference it instead of their own copies.

The tool remains useful after your initial migration.
As users in your organization create new dashboards or copy variables between them, you can run the tool again to find new duplicates.

You must have the Admin role to run the tool.

### How the tool groups variables

The tool groups dashboard variables only when they match exactly, not when they're similar.
For variables to be grouped, they must have the same name and the same definition.
For query variables, the query must be identical, including any static options defined with it.

The tool lists the 50 variable groups with the most impact, such as variables used in the largest number of dashboards.

If a matching cross-dashboard variable already exists, the tool doesn't create a duplicate.
Instead, it updates the remaining dashboards to reference the existing variable, and the group shows as partly promoted until all of its dashboards reference it.

By default, the tool will not modify the following dashboards:

- **Read-only dashboards:** Dashboards with the **Editable** setting set to **Read-only** in the dashboard settings.
- **Provisioned dashboards:** Dashboards managed by provisioning.

### Promote shared variables

To find and promote shared variables, follow these steps:

1. Navigate to **Dashboards > Variables**.
1. Click **Find shared variables**.

   The tool scans every dashboard in your organization and generates a list of variables for promotion. On instances with many dashboards, the scan can take a few minutes.

1. On the **Shared variables** page, select a variable to promote.
1. Review the recommended groups.
1. For the group you want to promote, choose where to create the cross-dashboard variable:
   - **Globally**: Available to all dashboards in the organization. Click **For all dashboards**.
   - **In a folder**: Available only to the dashboards in that folder. Click the name of the folder.
1. Select the dashboards that you want to update.
1. Click **Promote and update dashboards**.

   The button label includes the number of dashboards being updated.

1. Click **Promote** in the confirmation dialog box.
1. (Optional) To run the tool again, click **Rescan**.

### Revert a dashboard after a promotion

Promoting a variable saves a new version of each updated dashboard.
If a dashboard doesn't behave as expected after a promotion, restore its previous version from the dashboard version history.
For more information, refer to [Manage dashboard version history](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/build-dashboards/manage-version-history/).
