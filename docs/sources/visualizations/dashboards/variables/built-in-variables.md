---
aliases:
  - ../../../variables/global-variables/ # /docs/grafana/next/variables/global-variables/
  - ../../../variables/variable-types/global-variables/ # /docs/grafana/next/variables/variable-types/global-variables/
  - ../../../visualizations/dashboards/variables/global-variables/ # /docs/grafana/next/visualizations/dashboards/variables/global-variables/
keywords:
  - variables
  - standard
  - built-in
labels:
  products:
    - cloud
    - enterprise
    - oss
title: Built-in variables
description: Use Grafana built-in variables to reference dashboard metadata, time ranges, intervals, and user context in queries, links, and panel titles.
weight: 200
---

# Built-in variables

Grafana has built-in variables that you can use in expressions in the query editor.
These variables are globally-scoped so you can use them in any dashboard.
This page lists them in alphabetical order and defines them.
Most variables are useful in queries, dashboard links, panel links, and data links&mdash;but some, like `$__url_time_range`, are only intended for use in links, not query editors.

## `$__dashboard`

This variable is the name of the current dashboard.

## `$__from` and `$__to`

Grafana has built-in time range variables: `$__from` and `$__to`.
They're always interpolated as epoch milliseconds by default, but you can control date formatting.

<!-- prettier-ignore-start -->

| Syntax                   | Example result           | Description                                 |
| ------------------------ | ------------------------ | ------------------------------------------- |
| `${__from}`              | 1594671549254            | Unix millisecond epoch                      |
| `${__from:date}`         | 2020-07-13T20:19:09.254Z | No arguments, defaults to ISO 8601/RFC 3339 |
| `${__from:date:iso}`     | 2020-07-13T20:19:09.254Z | ISO 8601/RFC 3339                           |
| `${__from:date:seconds}` | 1594671549               | Unix seconds epoch                          |
| `${__from:date:YYYY-MM}` | 2020-07                  | Any custom [date format](https://momentjs.com/docs/#/displaying/) that doesn't include the `:` character. Uses browser time. Use `:date` or `:date:iso` for UTC                                                                                 |

<!-- prettier-ignore-end -->

The syntax above also works with `${__to}`.

You can use this variable in URLs, as well. For example, you can send a user to a dashboard that shows a time range from six hours ago until the current time: `https://play.grafana.org/d/000000016/time-series-graphs?orgId=1&from=now-6h&to=now`

## `$__interval`

You can use the `$__interval` variable as a parameter to group by time for InfluxDB, MySQL, Postgres, and MSSQL; as a Date histogram interval for Elasticsearch; or as a _summarize_ function parameter for Graphite.

Grafana automatically calculates an interval that you can use to group by time in queries. When there are more data points than a graph can show, grouping by a larger interval makes queries more efficient. Grouping by 1 day is more efficient than grouping by 10s when you look at 3 months of data. The graph looks the same, and the query is faster. Grafana calculates `$__interval` from the time range and the graph width in pixels.

Approximate Calculation: `(to - from) / resolution`

For example, when the time range is 1 hour and the graph is full screen, then the interval might be calculated to `2m` - points are grouped in 2 minute intervals. If the time range is 6 months and the graph is full screen, then the interval might be `1d` (1 day) - points are grouped by day.

In the InfluxDB data source, the legacy variable `$interval` is the same variable. You should use `$__interval` instead.

The InfluxDB and Elasticsearch data sources have `Group by time interval` fields that are used to hard code the interval or set the minimum limit for the `$__interval` variable by using the `>` syntax, for example `>10m`.

## `$__interval_ms`

This variable is the `$__interval` variable in milliseconds, not a time interval formatted string. For example, if the `$__interval` is `20m` then the `$__interval_ms` is `1200000`.

## `$__name`

This variable is only available in the **Singlestat** panel and you can use it in the prefix or suffix fields on the Options tab. Grafana replaces the variable with the series name or alias.

{{< admonition type="note" >}}
The **Singlestat** panel is no longer available from Grafana 8.0.
{{< /admonition >}}

## `$__namespace`

This variable is the Kubernetes namespace that Grafana uses internally to identify the current organization. In Grafana Cloud, the value might be `stacks-123`. In self-managed Grafana, it's `default` for the default organization and `org-<id>` for other organizations. Use the variable in API URLs that require an organization namespace, such as `/apis/<group>/<version>/namespaces/${__namespace}/<resource>`.

{{< admonition type="note" >}}
This variable is only interpolated in dashboards. In Explore, alert rule query editors, and other views outside a dashboard, it's left as written.
{{< /admonition >}}

## `$__org`

This variable is the ID of the current organization.
`${__org.name}` is the name of the current organization.

## `$__user`

`${__user.id}` is the ID of the current user.
`${__user.login}` is the login handle of the current user.
`${__user.email}` is the email for the current user.

## `$__range`

Currently only supported for Prometheus and Loki data sources. This variable represents the range for the current dashboard. It's calculated by `to - from`. It has a millisecond and a second representation called `$__range_ms` and `$__range_s`.

## `$__rate_interval`

Currently only supported for Prometheus data sources. Use the `$__rate_interval` variable in the rate function. Refer to [Prometheus query variables](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/datasources/prometheus/template-variables/#use-__rate_interval) for details.

## `$__rate_interval_ms`

This variable is the `$__rate_interval` variable in milliseconds, not a time-interval-formatted string. For example, if the `$__rate_interval` is `20m` then the `$__rate_interval_ms` is `1200000`.

## `$__theme`

The `$__theme` variable returns a value from the current Grafana theme, like a color, font, or border radius.
Use it to style content so it matches the rest of Grafana in both light and dark themes, without fixed color values.

Add the path to a theme value after the variable name, using the `${__theme.<PATH>}` syntax.
The following table lists common paths and their values in the dark theme:

<!-- prettier-ignore-start -->

| Syntax                                           | Example result                    |
| ------------------------------------------------ | --------------------------------- |
| `${__theme.colors.mode}`                         | `dark`                            |
| `${__theme.colors.text.primary}`                 | `rgb(204, 204, 220)`              |
| `${__theme.colors.text.secondary}`               | `rgba(204, 204, 220, 0.65)`       |
| `${__theme.colors.background.secondary}`         | `#22252b`                         |
| `${__theme.colors.border.weak}`                  | `rgba(204, 204, 220, 0.12)`       |
| `${__theme.colors.success.text}`                 | `#6ccf8e`                         |
| `${__theme.typography.fontFamilyMonospace}`      | `'Roboto Mono', monospace`        |
| `${__theme.typography.size.sm}`                  | `12px`                            |
| `${__theme.typography.fontWeightMedium}`         | `500`                             |
| `${__theme.shape.radius.default}`                | `6px`                             |
| `${__theme.shadows.z1}`                          | `0px 1px 2px rgba(1, 4, 9, 0.75)` |
| `${__theme.visualization.hues.0.shades.2.color}` | `#F2495C`                         |

<!-- prettier-ignore-end -->

The semantic colors `primary`, `secondary`, `info`, `success`, `warning`, and `error` each have the shades `main`, `shade`, `text`, `border`, `transparent`, `borderTransparent`, and `contrastText`. For example, `${__theme.colors.warning.border}`.

The following HTML in a [text visualization](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/visualizations/panels-visualizations/visualizations/text/) shows a status badge in the theme's success colors:

```html
<span
  style="padding: 2px 8px; color: ${__theme.colors.success.text}; border: 1px solid ${__theme.colors.success.border}; border-radius: ${__theme.shape.radius.pill}"
>
  Healthy
</span>
```

Keep the following in mind when you use `$__theme`:

- **Values follow the current theme:** The variable returns values from the theme that's active when Grafana interpolates it. For example, the text visualization updates as soon as a user switches between light and dark themes. Other places pick up the new values the next time they're interpolated, like when the dashboard refreshes.
- **Only single values resolve:** A path must end at a single value, like a color or a size. A path to a group of values, like `${__theme.colors}`, a missing path, like `${__theme.colors.nope}`, or `${__theme}` without a path remains literal text, so you can spot a typo.
- **Units are part of the value:** Most sizes include their unit, like `12px`. A few return only a number, like `${__theme.typography.fontSize}`, which returns `14`. You can add the unit yourself: `${__theme.typography.fontSize}px`.
- **Use `typography.size` for pixel font sizes:** The theme's text styles, like headings and body text, set their font sizes in `rem`, a unit relative to the page's base font size. For a font size in pixels, use `${__theme.typography.size.sm}`, or `xs`, `md`, or `lg`.
- **Use hues for visualization colors:** Use `${__theme.visualization.hues.<HUE>.shades.<SHADE>.color}`, where `<HUE>` is `0` to `5` (red, orange, yellow, green, blue, purple) and `<SHADE>` is `0` (lightest) to `4` (darkest). For example, `${__theme.visualization.hues.2.shades.3.color}` returns `#F2CC0C`.
- **Spacing isn't available:** Use `${__theme.spacing.gridSize}`, which always returns `8`, and multiply it. For example, `calc(${__theme.spacing.gridSize}px * 2)` returns `16px`.

## `$timeFilter` or `$__timeFilter`

The `$timeFilter` variable returns the active time range selection as an expression. For example, the time range interval `Last 7 days` expression is `time > now() - 7d`.

It's used in several places, including:

- The `WHERE` clause for the InfluxDB data source. Grafana adds it automatically to InfluxDB queries when in Query Editor mode. You can add it manually in Text Editor mode: `WHERE $timeFilter`.
- Log Analytics queries in the Azure Monitor data source.
- SQL queries in MySQL, Postgres, and MSSQL.
- The `$__timeFilter` variable is used in the MySQL data source.

## `$__timezone`

The `$__timezone` variable returns the active time zone selection, either `utc` or an entry from the IANA time zone database, such as `America/New_York`.

If the active time zone selection is _Browser Time_, Grafana tries to determine your browser time zone.

## `$__url`

The `$__url` variable returns the current page URL and its parts.
It's intended for use in links and text visualizations, not in query editors.

<!-- prettier-ignore-start -->

| Syntax                                        | Description                                                                   | Example result                                   |
| --------------------------------------------- | ----------------------------------------------------------------------------- | ------------------------------------------------ |
| `${__url}`                                    | Current path and query parameters, including the Grafana sub-path             | `/grafana/d/abc?from=now-1h&to=now`              |
| `${__url.path}`                               | Current path without query parameters, including the Grafana sub-path         | `/grafana/d/abc`                                 |
| `${__url.params}`                             | Current query parameters                                                      | `?from=now-1h&to=now`                            |
| `${__url.params:exclude:from,to}`             | Current query parameters without the listed ones                              | `?var-host=web01`                                |
| `${__url.params:include:var-host}`            | Only the listed query parameters                                              | `?var-host=web01`                                |
| `${__url.protocol}`                           | Protocol of the browser location, without the colon                           | `https`                                          |
| `${__url.hostname}`                           | Hostname of the browser location                                              | `grafana.example.com`                            |
| `${__url.port}`                               | Port of the browser location, empty on the default port                       | `3000`                                           |
| `${__url.host}`                               | Hostname and port of the browser location                                     | `grafana.example.com:3000`                       |
| `${__url.origin}`                             | Protocol, hostname, and port of the browser location                          | `https://grafana.example.com:3000`               |
| `${__url.subPath}`                            | Sub-path Grafana is served from, empty when it's served from the root          | `/grafana`                                       |

<!-- prettier-ignore-end -->

The location fields come from the browser address bar, not from the [`root_url`](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#root_url) setting, so they resolve to whatever address you reached Grafana through, like an IP address or an internal hostname.
Use them to link to services that run next to Grafana without hard-coding a hostname:

```text
${__url.protocol}://${__url.hostname}:9090/graph
```

To build an absolute link to another dashboard that also works when Grafana is served from a sub-path, combine `origin` and `subPath`:

```text
${__url.origin}${__url.subPath}/d/other-dashboard
```

## `$__url_time_range`

The `$__url_time_range` variable returns the current dashboard time range as URL query parameters.
It's intended for use in data links and panel links, not in query editors.

The variable expands to a string like `from=1607687293000&to=1607687293100`, where the values are Unix millisecond timestamps matching the current time range selection.

You must include the `?` or `&` separator yourself when constructing URLs:

<!-- prettier-ignore-start -->

| Usage | Example result |
| ----- | -------------- |
| `https://example.com/d/abc?${__url_time_range}`         | `https://example.com/d/abc?from=1594671549254&to=1594672349254`         |
| `https://example.com/d/abc?orgId=1&${__url_time_range}` | `https://example.com/d/abc?orgId=1&from=1594671549254&to=1594672349254` |

<!-- prettier-ignore-end -->

To link to another dashboard while preserving the current time range, follow this pattern:

```text
https://your-grafana/d/other-dashboard?${__url_time_range}
```

To also pass a variable value from the current dashboard, follow this pattern:

```text
https://your-grafana/d/other-dashboard?{__url_time_range}&var-host= {host}
```

{{< admonition type="note" >}}
`$__url_time_range` always uses Unix millisecond epoch timestamps.
To include only the start or end of the time range with specific formatting, use [`$__from` and `$__to` variables](#__from-and-__to) instead.
{{< /admonition >}}
