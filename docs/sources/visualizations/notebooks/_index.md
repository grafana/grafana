---
labels:
  products:
    - cloud
    - enterprise
    - oss
title: Notebooks
weight: 85
description: Combine notes, queries, and visualizations in Grafana notebooks to investigate problems, document findings, and share supporting data with your team
---

# Notebooks

{{< docs/public-preview product="Notebooks" featureFlag="`dashboard.notebooks`" >}}

Notebooks combine notes, queries, and visualizations in a single document in Grafana.
They provide a way to investigate a problem, explain what you found, and share the supporting data with your team.
You can start a notebook yourself or [create one with Grafana Assistant](#create-notebooks-from-grafana-assistant-workspace).

Text blocks capture notes and context, and you can add panels and queries manually or [from Dashboards, Explore, and Logs Drilldown](#add-panels-from-dashboards-explore-and-logs-drilldown).
Every block is directly editable, including the queries and visualizations, and you can reorder or remove blocks as your investigation develops.

Notebooks facilitate troubleshooting, investigation handoffs, and post-incident reviews.

{{< figure src="/media/docs/grafana/dashboards/screenshot-notebook-v13.3.png" max-width="750px" alt="A notebook with an investigation into excessive series" >}}

## Manage notebooks

The **Notebooks** page lists all of the notebooks in your organization, along with the following details for each notebook:

- Title
- Author username
- Tags
- Creation date
- Date of last update

{{< figure src="/media/docs/grafana/dashboards/screenshot-notebooks-list-page-v13.3.png" max-width="750px" alt="Notebooks page" >}}

You can search the page by notebook title, and filter by tags or by notebooks you authored.

Each notebook row includes an **Edit** button and a menu where you can access the following actions:

- Copy a shareable link
- Export by copying the raw Markdown
- Export by downloading a .md file
- Export as a PDF, when a compatible image renderer is available
- Delete

You can also access all of these options inside a notebook in the toolbar:

{{< figure src="/media/docs/grafana/dashboards/screenshot-notebook-toolbar-v13.3.png" max-width="600px" alt="The toolbar in a notebook with the actions menu open" >}}

{{< admonition type="note">}}
Sharing a notebook link doesn't grant access to the notebook or its data sources.
Recipients need permission to view the notebook and query the data sources used by its panels.
{{< /admonition >}}

When you export a notebook as raw Markdown or in an .md file, panels render as JSON code blocks rather than as visualizations, like this:

```json
[
  {
    "refId": "A",
    "datasource": "grafanacloud-usage",
    "type": "prometheus",
    "query": {
      "expr": "grafanacloud_org_metrics_billable_series"
    }
  }
]
```

PDF exports retain the rendered visualizations.

## Add notebooks

By default, Viewers can read notebooks. Editors and Admins can create, edit, and delete them.

To create a notebook from the **Notebooks** page, follow these steps:

1. Click **+ New notebook**.

   You can also create a notebook by clicking **New notebook** in the drop-down menu at the top of every page in Grafana or by searching for **New notebook** in the command palette.

1. (Optional) Update the title of the notebook to something descriptive and searchable.
1. (Optional) Add tags to further define the subject of your notebook.
1. Start typing to create a text block or click one of the following buttons below the block:
   - **Heading**: Adds an H1 heading.
   - **Paragraph**: Adds a text block that you can format with Markdown.
   - **Code**: Adds a code block. Select a language, like Go, SQL, or plain text.
   - **Visualization**: Adds an empty visualization with its query editor below it. For more details on configuring visualizations in notebooks, refer to the [Visualization blocks](#visualization-blocks) section of this page. To start from a saved query instead, refer to [Add a visualization from a saved query](#add-a-visualization-from-a-saved-query).

   You can also type a forward slash (`/`) to open a list of block types from which to select.

1. Add as many blocks as you need.

   Each new block is automatically added after the previous one. To add a block above a previous one, click the plus icon at the top-left corner of the block:
   {{< figure src="/media/docs/grafana/dashboards/screenshot-notebook-add-block-above-v13.3.png" max-width="750px" alt="Adding a notebook block above the current block" >}}

1. Do the following as needed:
   - Use the drag-and-drop handles on the left side of each block to reorder them.
   - Click the **Block actions** menu at the top-right corner to access duplicate or delete options.

   {{< figure src="/media/docs/grafana/dashboards/screenshot-notebook-block-actions-v13.3.png" max-width="750px" alt="Notebook block with actions menu open" >}}

1. In the notebook toolbar, take the following actions, as needed:
   - Click the undo and redo icons at the top of the notebook to revert or reinstate changes.
   - Change the time range of the notebook.
   - Change the refresh rate of the notebook.

   {{< figure src="/media/docs/grafana/dashboards/screenshot-notebook-toolbar-simple-v13.3.png" max-width="650px" alt="Notebook toolbar" >}}

1. When you've finished making changes, click **View** in the toolbar to leave edit mode.

Notebooks automatically save your changes.
For more information, refer to the [Save status](#save-status) section of this page.

### Save status

Notebooks save your edits automatically, including changes made with [undo and redo](#undo-and-redo-changes).
The save status displays at the top of the notebook next to the undo and redo icons.
Possible saved statuses are:

- Unsaved changes
- Saving…
- Saved
- Save failed

If a save fails, check the error and use **Retry** when it's available before leaving the page.

## Edit notebooks

To edit a notebook, follow these steps:

1. Navigate to **Notebooks**.
1. Click **Edit** on the row of the notebook you want to update.
1. Make any needed changes.
1. When you've finished updating the notebook, click **View** to leave edit mode.

Notebooks automatically save your changes.

### Add checklists

Use checklists in text blocks to track steps or follow-up tasks.
While editing a notebook, type `[]` followed by Space at the start of a line to create a checkbox.
You can also select existing text and click **Checklist** in the formatting toolbar.

Click a checkbox to mark an item complete or incomplete.
Press Enter to add an unchecked item in the same checklist.
Press Enter on an empty item to leave the checklist.

Checklists also support Markdown task syntax, such as `- [ ] Review the logs` and `- [x] Confirm the time range`.
Checked states are saved automatically and preserved in Markdown exports.
Checkboxes are read-only in view mode.

### Undo and redo changes

You can also edit notebooks by undoing or redoing changes.
The undo and redo icons are in the toolbar at the top of a notebook.
When you hover your cursor over either of the buttons, a tooltip displays the change being reverted or reinstated.

You can't restore a deleted notebook using undo or redo.

## Comment on blocks

Comments let you discuss a specific block with your team, such as asking about a query or recording a decision next to the evidence for it.
Comments on a block form a thread, which displays in a box to the right of the block or as a bubble when comments are collapsed.
You can comment in both view and edit mode.

{{< admonition type="note" >}}
Notebook comments is an [experimental](https://grafana.com/docs/release-life-cycle/#experimental) feature that requires Grafana Enterprise or Grafana Cloud.
It's turned off by default.
In Grafana Enterprise, enable the `dashboard.notebookComments` [feature toggle](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#feature_toggles) to turn it on.
{{< /admonition >}}

Before you begin, ensure you have the following:

- **Comment permissions:** By default, Editors and Admins can read and write comments through the **Commenter** role.
  Viewers can't see comments unless an Admin [assigns them the Commenter role](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/roles-and-permissions/access-control/assign-rbac-roles/) or a [custom role](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/roles-and-permissions/access-control/create-custom-roles/) with the `notebooks.comments:read` action.
  Writing comments requires the `notebooks.comments:write` action.

Comment permissions are separate from notebook permissions.
Permission to view or edit a notebook doesn't grant permission to read or write its comments.

### Add a comment

To add a comment to a block, follow these steps:

1. Navigate to **Notebooks** and open a saved notebook.

   In a new notebook, **Add comment** is disabled until the notebook is saved for the first time.

1. Hover your cursor to the right of the block you want to comment on, and click **Add comment**.
1. Enter your comment.
1. Click **Submit**, or press Ctrl+Enter (Cmd+Enter on macOS).

To reply to a thread, click the block or its comment box, enter your reply, and click **Reply**.

When you click into a block, Grafana highlights the block and its thread.
Other threads with replies show only their first comment and the number of replies.
New comments from other users display automatically.

### Collapse and expand comments

You can collapse all comment threads into bubbles to keep them out of the way while you read the notebook.
Each bubble shows the number of comments on its block, including replies.

To collapse comments, hover your cursor over the comments next to the notebook and click **Collapse comments** on the line that appears between the notebook and the comments.
To show the threads again, click **Expand comments**.

Click a bubble to open its thread.
The thread returns to a bubble when you click elsewhere in the notebook.

Comments expand again when you reload the notebook.

When there isn't enough room to the right of the blocks, Grafana moves the notebook to the left, and narrows it if needed, to make room for the comments.
If the screen is too narrow for that, comments display only as bubbles next to their blocks.

### View all comments

The **Comments** pane lists every comment thread in the notebook, so you can search, sort, and follow up on them in one place.

To open the pane, click **Comments** in the sidebar on the right side of the notebook.
The button only displays when you have permission to read comments.
While the pane is open, threads don't display next to their blocks.

In the **Comments** pane, you can do the following:

- **Search:** Enter text in the search box to find threads by comment text or author name.
- **Filter by status:** Click the **Open** or **Resolved** tab.
- **Sort:** Click the **Sort comments** icon and select **Newest first**, **Oldest first**, or **Location in notebook**.
- **Go to a thread:** Click a thread to scroll the notebook to its block and highlight the block.
  You can reply to the thread from the pane.

If a block is deleted, its threads remain in the pane and are labeled **Block deleted**.

Clicking **Add comment** on a block closes the pane, so that the new comment has room to display next to the block.

### Edit, delete, and resolve comments

Use the controls on a comment to manage it:

- **Edit:** Click the **More actions** menu on the comment and select **Edit**.
  Only the author of a comment can edit it, and only while its thread is open.
- **Delete:** Click the **More actions** menu on the comment, select **Delete**, and confirm.
  Authors can delete their own comments while they still have permission to comment on the notebook.
  Admins can delete any comment.
  Deleting the first comment in a thread deletes the whole thread, including replies from other users.
- **Resolve:** Click **Resolve thread** on the first comment in a thread.
  Anyone who can write comments can resolve a thread.
  Resolved threads no longer display next to the block.
  You can find them in the **Resolved** tab of the **Comments** pane, along with who resolved them.
- **Reopen:** In the **Resolved** tab of the **Comments** pane, click **Reopen thread** on the first comment in a thread.
  Anyone who can write comments can reopen a thread.
  You can't reply to or edit comments in a resolved thread until it's reopened.

Comments aren't part of the notebook content, so they aren't included when you export a notebook as Markdown or PDF.

## Visualization blocks

Visualization blocks display query results within your notebook.
You can edit the block's title and queries, choose a suggested visualization, or give the panel its own time range.

In edit mode, hover your cursor over a visualization to display its controls:

{{< figure src="/media/docs/grafana/dashboards/screenshot-notebook-viz-block-v13.3.png" max-width="750px" alt="Notebook in edit mode with a panel title, visualization controls, a locked time range, and query controls below the chart" >}}

Visualization blocks have the following controls:

<!-- prettier-ignore-start -->
| Control                                | Description                                                                                                                                              |
| -------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Add title** or **Edit panel title**  | Click **Add title** to add a panel title or the edit icon to update one. Press Enter to save it.                                                         |
| **Lock panel time range**              | Set a time range for the panel independent of the notebook time range. The locked range displays above the panel and remains visible in view mode. For more information, refer to the [Panel time range](#panel-time-range) section of this page.                                                                                                                                               |
| **Edit query**                         | Click to open the query editor below the visualization. Expand a query row if it's collapsed. Click **Hide query editor** so that it no longer displays. |
| **Change visualization**               | Click to see a list of suggested visualization type suggestions. Suggestions are only provided after you've run the query.                               |
| **Open in Explore**                    | Click to open the panel's queries and time range in Explore in a new browser tab. This option is also available in view mode for panels that support Explore. Changes you make in Explore don't update the notebook.                                                                                                                                                               |
<!-- prettier-ignore-end -->

Title, query, and visualization editing aren't available for linked library panels in a notebook.

### Add a visualization from a saved query

You can create a visualization block from a [saved query](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/panels-visualizations/query-transform-data/#saved-queries) instead of writing the query yourself.
Grafana adds the query to the block and suggests a visualization type based on the query results.

{{< admonition type="note" >}}
Saved queries is only available on Grafana Enterprise and Grafana Cloud.
The **New from Saved Queries** option only displays when you have permission to read saved queries.
{{< /admonition >}}

To add a visualization from a saved query, follow these steps:

1. Navigate to **Notebooks**.
1. Open the notebook to which you want to add the visualization.
1. Click **Editing** in the mode selector drop-down.
1. Do one of the following:
   - To replace an empty text block, type `/`, hover over **Visualization**, and select **New from Saved Queries**.
   - To add the visualization above another block, click the plus icon at the block's top-left corner, hover over **Visualization**, and select **New from Saved Queries**.
   - To add it at the end of the notebook, click the **Visualization** drop-down and select **New from Saved Queries**.

1. In the [**Saved queries** dialog box](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/panels-visualizations/query-transform-data/#saved-queries-dialog-box), select the query you want to use.

   If you close the **Saved queries** dialog box without selecting a query, Grafana doesn't add a block.

1. Click **Select query**.
1. (Optional) Update the panel title.

   The block uses the saved query title as its panel title, but you can update this.

1. (Optional) To choose a different visualization type, hover over the panel header and click **Change visualization**.

   Grafana selects a visualization type based on the query results for the notebook's time range.

### Panel time range

Panels use the notebook's time range unless you set a separate range for a panel.
Use a panel time lock to keep its range independent when you change the notebook's time range.
The locked range displays above the panel and remains visible in view mode.

A relative range, such as **Last 30 minutes**, remains relative to the current time.
To preserve a specific investigation window, use an absolute start and end time.
Locking a time range doesn't save a snapshot of the query results.

To change the panel time range, return to edit mode and click the locked range.
Click **Remove time lock** to make the panel follow the notebook's time range again:

{{< figure src="/media/docs/grafana/dashboards/screenshot-notebook-panel-time-lock-v13.3.png" max-width="750px" alt="Panel time picker and the option to remove the time lock" >}}

## Add panels from Dashboards, Explore, and Logs Drilldown

You can bring a dashboard panel, an Explore query, or a Grafana Logs Drilldown panel into a notebook without recreating it.
This lets you collect evidence from different sources as you investigate, and then add your notes around it in the notebook.

Updating the added panel in the notebook doesn't change the panel in the source dashboard, the query in Explore, or the panel in Logs Drilldown.
Changes to the source dashboard panel also don't update the notebook.
If the panel is a library panel, the copy is a regular panel that isn't linked to the library panel, so later changes to the library panel don't update the notebook.

To add a panel to a notebook, you need permission to edit or create notebooks.
However, you don't need to be in edit mode or have permission to edit the dashboard.

### Add a panel from a dashboard

To add a panel from a dashboard to a notebook, follow these steps:

1. Navigate to the dashboard that contains the panel you want to add.
1. Hover your cursor over the panel to display the actions tooltip, and click the **More actions** menu icon.
1. Select **Add to notebook**.
1. In the **Add panel to notebook** dialog box, configure the options described in [Add panel to notebook options](#add-panel-to-notebook-options).
1. Click **Add to notebook**.

The notebook receives a copy of the panel, including its queries, visualization, and title.
Grafana adds the panel at the end of the notebook.

### Add a query from Explore

To add a query and its visualization from Explore to a notebook, follow these steps:

1. In Explore, build and run your query.
1. In the Explore toolbar, click **Add** and select **Add to notebook**.
1. In the **Add panel to notebook** dialog box, configure the options described in [Add panel to notebook options](#add-panel-to-notebook-options).
1. Click **Add to notebook**.

The notebook receives a panel with the queries from the Explore pane and a visualization based on the query results.
Grafana adds the panel at the end of the notebook.

### Add a panel from Logs Drilldown

You can add panels from [Grafana Logs Drilldown](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/explore/simplified-exploration/logs/), such as the log volume, logs, table, and label or field breakdown panels.

To add a panel from Logs Drilldown to a notebook, follow these steps:

1. In Logs Drilldown, navigate to the panel you want to add.
1. Hover your cursor over the panel and click the panel menu icon that appears in the top-right corner.
1. Select **Add to Notebook**.
1. In the **Add to Notebook** dialog box, configure the options described in [Add panel to notebook options](#add-panel-to-notebook-options).
1. Click **Add to notebook**.

The notebook receives a panel with the panel's LogQL query, visualization, and title.
Grafana adds the panel at the end of the notebook.

### Add panel to notebook options

The **Add panel to notebook** dialog box, called **Add to Notebook** in Logs Drilldown, has the following options:

<!-- prettier-ignore-start -->
| Option                                  | Description |
| --------------------------------------- | ----------- |
| Target notebook                         | Choose **New notebook** to create a notebook for the panel, or **Existing notebook** to add the panel to a notebook you already have. If you only have permission to create notebooks or only to edit them, the dialog box shows just the available option. |
| Notebook name                           | Available when you create a new notebook. Enter a unique name for the notebook. |
| Search by title                         | Available when you add the panel to an existing notebook. Enter all or part of a notebook title to find the notebook. Then select it in the list. |
| Filter by tags                          | Available when you add the panel to an existing notebook. Filter the list by tag, sort the list, or select **Created by me** to narrow the results. Then select the notebook in the list. |
| Text above the panel (optional)         | Enter text to add to the notebook as a text block before the panel. Use it to explain why you added the panel. |
| Lock time range                         | Select to keep the panel on the time range shown in the dashboard, Explore, or Logs Drilldown when you added it. Clear to have the panel follow the notebook time range. This option is selected by default when the source uses an absolute time range, such as after you zoom in on a graph. For more information, refer to the [Panel time range](#panel-time-range) section of this page. |
Convert to an absolute time range       | Displayed when the source uses a relative time range, such as **Last 1 hour**. The option is enabled when you've selected **Lock time range**; select it to lock the panel to the exact start and end times that the relative range covers when you add the panel, so it keeps showing that investigation window.
<!-- prettier-ignore-end -->

## Create notebooks from Grafana Assistant Workspace

In Grafana Assistant Workspace, you can turn investigation findings into a notebook to continue editing and share with your team.

While you investigate in Workspace, the canvas brings together the work as a collection of questions, panels, and findings.
The Assistant builds the canvas autonomously in **Investigation** mode or through your chat.

As you work, you can add the content of a message, such as text or a visualization, from your Assistant conversation to a notebook by clicking the **Add to notebook** icon.
To create a notebook from the entire canvas, ask Assistant to create one or click **Create notebook**:

{{< figure src="/media/docs/grafana/dashboards/screenshot-workspace-notebook-v13.3.png" max-width="750px" alt="Canvas with the option to create a notebook" >}}

## Notebooks and incidents

Notebooks can provide context for incident response, even if you started investigating before declaring an incident.
With [Grafana IRM](https://grafana.com/docs/grafana-cloud/observe-and-act/respond-to-incidents/), you can attach a notebook to an existing incident or declare an incident based on your notebook.

Both actions add a link to the notebook as incident context, not a copy of its contents or a snapshot of its data.
Users opening the link need permission to view the notebook and query its data sources.

{{< admonition type="note">}}
To connect notebooks and incidents, you need to have Grafana IRM enabled for your instance with its notebook integration available, as well as the appropriate permissions for both features.
If the integration isn't available, the notebook menu doesn't include the **IRM** option.
{{< /admonition >}}

### Attach notebooks to incidents

To attach a notebook to an existing incident, follow these steps:

1. Navigate to **Notebooks**.
1. Open the notebook you want to attach.
1. Click the **More actions** menu in the toolbar.
1. Select **IRM > Attach to incident**.
1. In the dialog box that opens, select the incident to which you want to attach the notebook.
1. (Optional) Update a caption to provide context. By default, the caption is the notebook title.
1. Click **Attach**.

The notebook link is added to the incident's context.

### Declare incidents from notebooks

To declare an incident from a notebook, follow these steps:

1. Navigate to **Notebooks**.
1. Open the notebook you want to use.
1. Click the **More actions** menu in the toolbar.
1. Select **IRM > Declare incident**.
1. In the dialog box that opens, review the incident title and update it if needed. By default, it's the notebook title.
1. Complete the fields required by your organization.
1. Click **Declare incident**.

   This opens the incident you've just created in **IRM > Incidents**.

1. Add any other needed context to the incident.

The notebook link is added to the incident's context.

Declaring an incident can trigger your configured incident response actions, such as notifying responders.
For details about incident fields and response workflows, refer to [Declare an incident in Grafana IRM](https://grafana.com/docs/grafana-cloud/observe-and-act/respond-to-incidents/manage-incidents/declare-incident/).
