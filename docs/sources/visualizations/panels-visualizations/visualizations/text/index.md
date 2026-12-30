---
aliases:
  - ../../../features/panels/text/ # /docs/grafana/next/features/panels/text/
  - ../../../panels-visualizations/visualizations/text/ # /docs/grafana/next/panels-visualizations/visualizations/text/
  - ../../../panels/visualizations/text-panel/ # /docs/grafana/next/panels/visualizations/text-panel/
  - ../../../reference/alertlist/ # /docs/grafana/next/reference/alertlist/
  - ../../../visualizations/text-panel/ # /docs/grafana/next/visualizations/text-panel/
keywords:
  - grafana
  - text
  - documentation
  - panel
labels:
  products:
    - cloud
    - enterprise
    - oss
description: Configure options for Grafana's text visualization
title: Text
weight: 100
---

# Text

{{< admonition type="note" >}}
The new text panel is currently in public preview.
Grafana Labs offers limited support, and breaking changes might occur prior to the feature being made generally available.

To use this feature, enable the `grafana.newTextPanel` feature toggle in your Grafana configuration file or contact Support.

For information about the generally available experience, refer to the [latest OSS documentation](https://grafana.com/docs/grafana/latest/visualizations/panels-visualizations/visualizations/text/).
{{< /admonition >}}

Text visualizations let you include text, HTML, code blocks, or Mermaid diagrams in your dashboards.
You can use them to add contextual information and descriptions or to embed complex HTML.
With text visualizations, you can build things like lightweight data-driven tables, cards, lists, and status summaries.

The following images show different uses of the text visualization.

Here, text visualizations use Markdown and HTML modes:

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-text-markdown-html-v13.3.png" max-width="750px" alt="Text visualizations in Markdown and HTML mode" >}}

In this example, one text visualization is in TypeScript mode and the other is using Handlebars templating:

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-text-code-handlebars-v13.3.png" max-width="750px" alt="Text visualizations in TypeScript mode and using Handlebars templating" >}}

Finally, this image shows one text visualization using per row render mode and another using pagination:

{{< figure src="/media/docs/grafana/panels-visualizations/screenshot-text-render-pagination-v13.3.png" max-width="750px" alt="Text visualizations using per row render mode and pagination" >}}

{{< docs/play title="Text Panel" url="https://play.grafana.org/d/adl33bxy1ih34b/" >}}

Use a text visualization when you need to:

- Add important links or useful annotations.
- Provide instructions or guidance on how to interpret different panels, configure settings, or take specific actions based on the displayed data.
- Announce any scheduled maintenance or downtime that might impact your dashboards.

## Text visualization editor

The editor is where you enter and preview the content of a text visualization.
It's where you set text modes, like Markdown, HTML, or a specific coding language.
Additionally, it provides formatting options and syntax highlighting, as well as variable and diagram support.

To learn more, click the following links:

- [Editor views](#views)
- [Formatting toolbar](#toolbar)
- [Modes](#modes)

### Views

The editor provides three views:

- **Preview**: See only the preview block.
- **Split**: See the authoring and preview blocks at the same time.
- **Write**: See only the authoring block.

### Toolbar

The toolbar provides formatting options for common Markdown and HTML operations, like bold or italic text and lists.
You can also insert:

- Tables
- Mermaid diagrams
- Dashboard variables

Dashboard variables autocomplete as you enter them, and they're interpolated in the content.

The options displayed in the formatting toolbar depend on whether you select Markdown or HTML.

### Modes

The visualization mode determines how embedded content appears.
Choose from:

- **Markdown**: Formats the content as [Markdown](https://en.wikipedia.org/wiki/Markdown).
- **HTML**: Renders the content as [sanitized](https://github.com/grafana/grafana/blob/main/packages/grafana-data/src/text/sanitize.ts) HTML. If you require more direct control over the output, you can set the [`disable_sanitize_html`](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#disable_sanitize_html) flag which enables you to directly enter HTML.
- **Code**: Renders content inside a read-only code editor. [Variables](/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/variable-syntax/) in the content are expanded for display. The code options are: Go, HTML, JSON, Markdown, Plain text, SQL, TypeScript, XML, YAML.

The editor provides syntax highlighting in the authoring block.

{{< admonition type="note" >}}
When a text visualization has query data, an iframe only loads after you allow its source.
For more information, refer to the [Security and external documentation](#security-and-external-content).

To embed Grafana pages in an iframe, also set [`allow_embedding`](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#allow_embedding) to `true` in your Grafana configuration file or environment variables.
This setting controls whether browsers can show Grafana in a frame. Other websites control this with their own settings.
{{< /admonition >}}

## Render query results as text with Handlebars templates

Use `${__value}`, `${__field}`, `${__series}`, and `${__data}` macros to reference query results in the visualization content, and [Handlebars templating](https://handlebarsjs.com/guide/) for more control.
Choose what data to display, repeat content for each row with `{{#each}}`, and add if/then logic with `{{#if}}` helpers.

![Text visualization with Handlebars support](/media/docs/grafana/panels-visualizations/screenshot-text-handlebars-v13.3.png)

### Use field display values in templates

In a Handlebars template, each row holds the raw value of every field under the field's name, and the formatted value under `fmt`.
Use the `display` helper to read the rest of what Grafana resolves for a value: the value mapping text, the unit, and the color that the value mappings and thresholds give it.
The helper uses the field configuration of the panel, including field overrides, so you don't repeat those rules in the template.

The helper takes a field name and an optional property:

- **`{{display "<FIELD_NAME>"}}`**: Shows the formatted value, the same as `{{fmt.<FIELD_NAME>}}`.
- **`{{display "<FIELD_NAME>" "<PROPERTY>"}}`**: Shows one property of the display value.
- **`{{#display "<FIELD_NAME>"}}...{{/display}}`**: Renders the block with the display value as its context, so you can read several properties at once.

Replace _`<FIELD_NAME>`_ with the name of a field, as you use it to read the raw value, and _`<PROPERTY>`_ with one of the following properties:

| Property  | Description                                                                                                                                                                                      |
| --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `text`    | The formatted value without its unit. When a value mapping matches, it's the text of that mapping.                                                                                               |
| `prefix`  | The part of the unit shown before the value, such as `$`.                                                                                                                                        |
| `suffix`  | The part of the unit shown after the value, such as `%`.                                                                                                                                         |
| `numeric` | The value as a number. Use it in comparisons.                                                                                                                                                    |
| `color`   | The color of the value mapping that matched. Without one, it's the color of the threshold the value falls in.                                                                                    |
| `percent` | The position of the value from 0 to 1, between the lowest and highest values across all numeric fields. If the query results set a minimum or maximum for the field, that limit applies instead. |
| `icon`    | The icon of the value mapping that matched.                                                                                                                                                      |

For example, the following template shows one line for each service.
The status uses the text and color of its value mapping, and the CPU value uses its unit and threshold color:

```html
{{#each data}}
<div>
  <strong>{{service}}</strong>
  <span style="color: {{display 'status' 'color'}}">{{display 'status' 'text'}}</span>
  {{#display 'cpu'}}
  <span style="color: {{color}}">{{text}}<small>{{suffix}}</small></span>
  {{/display}}
</div>
{{/each}}
```

The helper reads the row that the template is in.
That's each row inside `{{#each data}}`, or the current row when you set **Render mode** to **Per row**.
To read another row, or to read a row inside a block that changes the context, pass it in the `row` argument, for example `{{display "cpu" "color" row=data.[0]}}`.

Raw values stay available for comparisons, for example `{{#if (gt cpu 80)}}`.
Grafana escapes display values like any other value, and sanitizes the rendered content.
The editor suggests field names and properties as you type the helper.

## Style content with theme colors

Use the [`$__theme` variable](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/dashboards/variables/built-in-variables/#__theme) in inline styles to match the current Grafana theme.
The content updates when a user switches between light and dark themes.

For example, the following HTML shows a card with the theme's background, border, and secondary text colors:

```html
<div
  style="padding: 12px; background: ${__theme.colors.background.secondary}; border: 1px solid ${__theme.colors.border.weak}; border-radius: ${__theme.shape.radius.default}"
>
  <strong>checkout</strong>
  <div style="color: ${__theme.colors.text.secondary}; font-size: ${__theme.typography.size.sm}">182 ms</div>
</div>
```

The variable works in Markdown and HTML modes, and in the output of Handlebars templates.
For example, use `{{#if}}` to choose a success or error color for each row.

## Style content with custom CSS

In HTML mode, you can write a stylesheet for the visualization instead of repeating inline `style` attributes.
Use CSS classes to keep the content short and to style repeated markup, such as the rows of a **Per row** render, in one place.

To add CSS to a text visualization, complete the following steps:

1. Set the mode to **HTML**.
1. In the editor, switch from the template file to the **CSS** file.
1. Enter your CSS.
1. Add matching `class` attributes to the HTML content.

The preview applies your CSS as you type, and the saved visualization applies it in the same way.

For example, the following HTML uses two classes:

```html
<div class="status-card">
  <strong>checkout</strong>
  <span class="status-card__value">182 ms</span>
</div>
```

The following CSS styles those classes with the colors of the current Grafana theme:

```css
.status-card {
  display: flex;
  gap: 8px;
  padding: 12px;
  background: ${__theme.colors.background.secondary};
  border: 1px solid ${__theme.colors.border.weak};
  border-radius: ${__theme.shape.radius.default};
}

.status-card__value {
  color: ${__theme.colors.text.secondary};
}
```

Grafana saves the stylesheet in the `css` option of the panel.

### CSS behavior

Keep the following in mind when you write CSS for a text visualization:

- **HTML mode only**: Grafana ignores the stylesheet in Markdown and Code modes.
- **Isolated frame**: Grafana applies the stylesheet inside the [protected frame](#security-and-external-content) that renders the content. Your CSS styles the panel content and can't change the rest of the dashboard. Adding CSS also renders the content in the frame when the visualization has no query data.
- **Theme variables**: Use `${__theme.<PATH>}` to read a value from the current Grafana theme, such as `${__theme.colors.text.primary}`. Grafana replaces the variable before it applies the CSS, and updates it when a user switches themes. The editor suggests available paths as you type. If a path doesn't resolve to a value, Grafana leaves it unchanged.
- **Dashboard variables**: Dashboard variables stay literal in the stylesheet. To use a variable or a query value in a style, put it in an inline `style` attribute in the HTML content.
- **External resources**: Stylesheets that load fonts, images, or other CSS from a URL follow the same [blocking and approval rules](#review-blocked-resources) as other content in the frame.
- **Size limit**: Grafana applies only the first 100,000 characters of CSS. The limit includes the characters that theme variables add, and the editor shows a warning when you go over it.

## Content size limits

To keep dashboards responsive, a text visualization renders at most 100,000 characters and 1,000 rows of query data.
The character limit applies to Markdown and HTML modes, after Grafana replaces variables and runs Handlebars templates.
When content goes over a limit, Grafana cuts off the rest and shows a **Content truncated** notice in the panel footer.
To show more rows, set **Render mode** to **Per row** and use [pagination](#page-size).

The character limit includes base64-encoded `data:` images, so a large embedded image can push the content over the limit and fail to display.
To show a larger image, either:

- **Compress it**: Convert it to JPEG or WebP, or reduce its dimensions.
- **Host it**: Reference the image by URL. When the visualization has query data, you must [allow the image source](#review-blocked-resources) before it loads.

## Security and external content

When a text visualization has query data, Grafana renders its content in an isolated frame.
This protects the dashboard and your Grafana session from the content of the panel.

### What the frame blocks

Inside the frame, the content can't:

- Run scripts, including inline scripts and event handlers.
- Read your Grafana session, cookies, or the rest of the dashboard.
- Call the Grafana API or send requests to other services.
- Submit forms or embed plugins with `<object>` or `<embed>`.
- Load images, stylesheets, fonts, audio, video, or iframes from a URL, unless you allow its source.

Grafana always sanitizes HTML in the frame, even when [`disable_sanitize_html`](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#disable_sanitize_html) is enabled.
Inline styles, `data:` images, and Mermaid diagrams still work.
By default, links open in a new tab.

### Review blocked resources

In most cases, when a panel tries to load content from a URL, Grafana blocks it and shows a banner at the top of the dashboard and in the panel editor.
To load the content, complete the following steps:

1. In the banner, click **Review**.
1. Review each source and the full list of URLs that it requests.
1. Select the sources that you trust.
1. Click **Allow** or **Always allow**.

You can't allow a source that requests too many URLs to list, because you can't review all of them.

### Allow and Always allow

The two options differ in where the approval applies and how long it lasts:

- **Allow**: Loads content from the source in the text visualizations listed in the review. The approval only applies to the current dashboard and ends when you close the browser tab.
- **Always allow**: Loads content from the source in any text visualization. The approval applies to any dashboard and lasts for 30 days.

Approvals apply only to you, in the current organization and browser.
They're stored in your browser, not in Grafana, and they aren't shared with other users.

### What an approval allows

When you allow a source, you allow its whole website, for example `https://example.com`, not only the URLs listed in the review.
The panel can then load images, stylesheets, fonts, audio, video, and iframes from that website.

Before you allow a source, consider the following risks:

- **Data in URLs**: Panel content can put dashboard variables and query results into URLs. The website receives that data with each request.
- **Viewer information**: The website receives your IP address, your browser details, and the time of each request. The requests don't include the address of your Grafana instance or the dashboard, unless the panel content puts it in a URL.
- **Content changes**: The website can change what it serves after you allow it. An approval doesn't lock the content that you reviewed.
- **Embedded pages**: An iframe from the website can show any content in the panel, and it can load content from other websites. However, it can't run scripts, submit forms, or read your Grafana session or the dashboard.

Only allow websites that you trust with the data on the dashboard.

## Configuration options

{{< docs/shared lookup="visualizations/config-options-intro.md" source="grafana" version="<GRAFANA_VERSION>" >}}

### Panel options

{{< docs/shared lookup="visualizations/panel-options-2.md" source="grafana" version="<GRAFANA_VERSION>" >}}

### Data options

Use the following options to control how data is rendered in the text visualization.

#### Render mode

Select a render mode to control how your template is applied:

- **Once**: Render the whole result.
- **Per row**: Each row in the data gets its own repeated block of content.

You can also select which data frame to display.

![Text visualization with Render mode set to per row](/media/docs/grafana/panels-visualizations/screenshot-text-render-mode-2-v13.3.png)

#### Page size

When a query returns many rows, pagination lets you move through the full result instead of showing only a limited number of rows.
Grafana automatically adjusts the number of rows on each page to fit the panel or you can set a range from 1-1000 rows.

This option only displays when you set **Render mode** to **Per row** and when there are 100 rows or more.

### Value mappings

{{< docs/shared lookup="visualizations/value-mappings-options.md" source="grafana" version="<GRAFANA_VERSION>" >}}

### Thresholds

{{< docs/shared lookup="visualizations/thresholds-options-2.md" source="grafana" version="<GRAFANA_VERSION>" >}}

### Field overrides

{{< docs/shared lookup="visualizations/overrides-options.md" source="grafana" version="<GRAFANA_VERSION>" >}}

<!-- Show line numbers: Displays line numbers in the panel preview when you choose **Code** as your text mode. -->
