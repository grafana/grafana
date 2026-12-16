---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/template-notifications/legacy-reference/
description: Find the defaults, data, functions, and supported Mimir versions for Legacy notification templates.
keywords:
  - grafana
  - alerting
  - notifications
  - templates
  - mimir
labels:
  products:
    - cloud
    - enterprise
    - oss
title: Legacy notification template reference
menuTitle: Legacy template reference
weight: 102
---

# Legacy notification template reference

Use this reference for templates of kind `mimir` in Grafana Alertmanager. Legacy integrations (`v0mimir1` and `v0mimir2`) render these templates. For kind `grafana`, refer to the [Grafana notification template reference](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).

Legacy templates come from an [imported](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/import-alertmanager-configuration/) or auto-synced Alertmanager configuration. They show a **Legacy** badge and remain supported. For more information, refer to [Template kinds](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/#template-kinds).

## Mimir compatibility

Grafana supports Legacy templates and integrations from Grafana Mimir through **3.0.x**. Mimir 3.1 and later may use newer versions of Prometheus Alertmanager. Those versions may provide functions, defaults, or integration settings that Grafana Alertmanager doesn't support.

This compatibility range doesn't guarantee identical output. For example, links depend on the notification data and URLs supplied at delivery time. Test templates with the integration and alert data you intend to use.

## Default templates

Legacy integrations use Alertmanager defaults, such as `slack.default.title` and `email.default.html`. The exact default depends on the integration and field. Legacy integrations don't use the Grafana defaults `default.title` and `default.message`.

## Notification data

In a notification template, dot (`.`) starts with data about the notification group. Common fields include:

| Name                | Type   | Description                                                                                                              |
| ------------------- | ------ | ------------------------------------------------------------------------------------------------------------------------ |
| `Receiver`          | string | The name of the contact point that sends the notification.                                                               |
| `Status`            | string | `firing` if any alert in the group is firing, or `resolved`.                                                             |
| `Alerts`            | list   | The alerts in this notification.                                                                                         |
| `Alerts.Firing`     | list   | The firing alerts in this notification.                                                                                  |
| `Alerts.Resolved`   | list   | The resolved alerts in this notification.                                                                                |
| `GroupLabels`       | map    | The labels that group these alerts.                                                                                      |
| `CommonLabels`      | map    | The labels common to all alerts in this notification.                                                                    |
| `CommonAnnotations` | map    | The annotations common to all alerts in this notification.                                                               |
| `ExternalURL`       | string | The external URL configured for the notification sender. In embedded Grafana Alertmanager, this is the Grafana base URL. |

Inside `range .Alerts`, dot refers to one alert. Each alert includes `Status`, `Labels`, `Annotations`, `StartsAt`, `EndsAt`, `GeneratorURL`, and `Fingerprint`. Label and annotation maps support `SortedPairs`, `Remove`, `Names`, and `Values`.

{{< admonition type="note" >}}
Template preview can include Grafana-only alert fields such as `DashboardURL`, `SilenceURL`, or `ValueString`. Legacy integrations don't include these fields during delivery.
{{< /admonition >}}

For example, this template prints the alert name and summary for each alert:

```go
{{ define "legacy.summary" }}
  {{ range .Alerts }}
    {{ index .Labels "alertname" }}: {{ index .Annotations "summary" }}
  {{ end }}
{{ end }}
```

## Functions

In addition to the [Go template functions](https://pkg.go.dev/text/template#hdr-Functions), Legacy templates support the following Alertmanager functions in Grafana:

| Name           | Arguments                   | Returns     | Description                                                |
| -------------- | --------------------------- | ----------- | ---------------------------------------------------------- |
| `title`        | text                        | `string`    | Capitalizes the first letter of each word.                 |
| `toUpper`      | text                        | `string`    | Converts text to uppercase.                                |
| `toLower`      | text                        | `string`    | Converts text to lowercase.                                |
| `trimSpace`    | text                        | `string`    | Removes leading and trailing whitespace.                   |
| `match`        | pattern, text               | `bool`      | Tests whether a regular expression matches the text.       |
| `reReplaceAll` | pattern, replacement, text  | `string`    | Replaces all matches of a regular expression.              |
| `join`         | separator, slice of strings | `string`    | Joins strings with the specified separator.                |
| `safeHtml`     | HTML text                   | `HTML`      | Marks the text as HTML that doesn't require auto-escaping. |
| `stringSlice`  | zero or more strings        | `[]string`  | Returns the arguments as a slice of strings.               |
| `toJson`       | value                       | `string`    | Encodes a value as JSON.                                   |
| `date`         | Go time format, timestamp   | `string`    | Formats a timestamp.                                       |
| `tz`           | time zone name, timestamp   | `time.Time` | Converts a timestamp to the specified time zone.           |

Legacy templates also support these Mimir helpers:

- `tenantID` takes no arguments. It returns the Grafana organization ID during notification delivery. In Mimir Alertmanager, it returns the Mimir tenant ID instead.
- `grafanaExploreURL` takes the Grafana base URL, data source UID, start time, end time, and PromQL query. It returns a Grafana Explore URL for the range query.
- `queryFromGeneratorURL` takes a Prometheus generator URL. It returns the PromQL query in `g0.expr`, or an error if the URL doesn't contain that parameter.

The Grafana function namespaces `coll`, `data`, `tmpl`, and `time` aren't available in Legacy templates. For differences between the two kinds, refer to [Template kinds](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/#template-kinds).
