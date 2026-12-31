---
aliases:
  - ../../manage-notifications/template-notifications/reference/ # /docs/grafana/<GRAFANA_VERSION>/alerting/manage-notifications/template-notifications/reference/
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/template-notifications/reference/
description: Find the defaults, data, and functions available in Grafana notification templates.
keywords:
  - grafana
  - alerting
  - notifications
  - templates
labels:
  products:
    - cloud
    - enterprise
    - oss
title: Grafana notification template reference
menuTitle: Grafana template reference
weight: 102
---

# Grafana notification template reference

Use this reference for templates of kind `grafana`, which Grafana integrations (`v1`) use. For templates of kind `mimir`, refer to the [Legacy notification template reference](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).

Grafana provides `default.title` and `default.message` for notification content. You can customize that content with the [Go template language](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/language/).

## Notification data

In notification templates, dot (`.`) is initialized with the following data:

| Name                | Type              | Description                                                                                             |
| ------------------- | ----------------- | ------------------------------------------------------------------------------------------------------- |
| `Receiver`          | string            | The name of the contact point sending the notification                                                  |
| `Status`            | string            | The status is `firing` if at least one alert is firing, otherwise `resolved`.                           |
| `Alerts`            | [][Alert](#alert) | List of all firing and resolved alerts in this notification.                                            |
| `Alerts.Firing`     | [][Alert](#alert) | List of all firing alerts in this notification.                                                         |
| `Alerts.Resolved`   | [][Alert](#alert) | List of all resolved alerts in this notification.                                                       |
| `GroupLabels`       | [KV](#kv)         | The labels that group these alerts in this notification based on the `Group by` option.                 |
| `CommonLabels`      | [KV](#kv)         | The labels common to all alerts in this notification.                                                   |
| `CommonAnnotations` | [KV](#kv)         | The annotations common to all alerts in this notification.                                              |
| `ExternalURL`       | string            | A link to Grafana, or the Alertmanager that sent this notification if using an external Alertmanager.   |
| `GroupKey`          | string            | The key used to identify this alert group.                                                              |
| `TruncatedAlerts`   | integer           | The number of alerts, if any, that were truncated in the notification. Supported by Webhook and OnCall. |

It's important to remember that [a single notification can group multiple alerts](/docs/grafana/<GRAFANA_VERSION>/alerting/fundamentals/notifications/group-alert-notifications/) to reduce the number of alerts you receive. `Alerts` is an array that includes all the alerts in the notification.

Here's an example that prints all available notification data from dot (`.`):

```go
{{ define "custom_template" }}
  {{ .Receiver }}
  {{ .Status }}
  There are {{ len .Alerts }} alerts
  There are {{ len .Alerts.Firing }} firing alerts
  There are {{ len .Alerts.Resolved }} resolved alerts
  {{ .GroupLabels }}
  {{ .CommonLabels }}
  {{ .CommonAnnotations }}
  {{ .ExternalURL }}
{{ end }}
```

You can execute this template by passing the dot (`.`):

```go
{{ template "custom_template" . }}
```

## Alert

`Alert` contains data for an individual alert:

| Name           | Type          | Description                                                                                                                                                                                                                     |
| -------------- | ------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Status`       | string        | Firing or resolved.                                                                                                                                                                                                             |
| `Labels`       | [KV](#kv)     | The labels associated with this alert. This includes all [types of labels](/docs/grafana/<GRAFANA_VERSION>/alerting/fundamentals/alert-rules/annotation-label/#label-types), but only query labels used in the alert condition. |
| `Annotations`  | [KV](#kv)     | The annotations for this alert.                                                                                                                                                                                                 |
| `StartsAt`     | [Time](#time) | The time the alert fired                                                                                                                                                                                                        |
| `EndsAt`       | [Time](#time) | Only set if the end time of an alert is known. Otherwise set to a configurable timeout period from the time since the last alert was received.                                                                                  |
| `GeneratorURL` | string        | A link to Grafana, or the source of the alert if using an external alert generator.                                                                                                                                             |
| `Fingerprint`  | string        | A unique string that identifies the alert.                                                                                                                                                                                      |

Grafana integrations provide these additional properties. Some values are available only if the alert rule supplies the required data.

| Name           | Type      | Description                                                                                                                                          |
| -------------- | --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| `DashboardURL` | string    | A link to the Grafana Dashboard if the alert has a Dashboard UID annotation, with time range from `1h` before alert start to end (or now if firing). |
| `PanelURL`     | string    | A link to the panel if the alert has a Panel ID annotation, with time range from `1h` before alert start to end (or now if firing).                  |
| `SilenceURL`   | string    | A link to silence the alert.                                                                                                                         |
| `Values`       | [KV](#kv) | The values of expressions used to evaluate the alert condition. Only relevant values are included.                                                   |
| `ValueString`  | string    | A string that contains the labels and value of each reduced expression in the alert.                                                                 |
| `OrgID`        | integer   | The ID of the organization that owns the alert.                                                                                                      |

This example iterates over the list of firing and resolved alerts (`.Alerts`) in the notification and prints the data for each alert:

```go
{{ define "custom_template" }}
{{ range .Alerts }}
  {{ .Status }}
  {{ .Labels }}
  {{ .Annotations }}
  {{ .StartsAt }}
  {{ .EndsAt }}
  {{ .GeneratorURL }}
  {{ .Fingerprint }}

  {{/* Additional fields supplied by Grafana integrations */}}
  {{ .DashboardURL }}
  {{ .PanelURL }}
  {{ .SilenceURL }}
  {{ .Values }}
  {{ .ValueString }}
{{ end }}
{{ end }}
```

You can run this template by passing the dot (`.`):

```go
{{ template "custom_template" . }}
```

## Key-value maps {#kv}

`KV` is a set of key value pairs, where each key and value is a string.

Use dot notation to retrieve a value from a `KV` map. For example:

```go
{{ define "custom_template" }}
  {{ .CommonLabels.grafana_folder }}
{{ end }}
```

A `KV` map stores numbers and Boolean values as strings.

Additionally, KV provides methods to sort the pairs, remove keys, and iterate over just the keys or values:

| Method name | Description                                    | Arguments | Returns   |
| ----------- | ---------------------------------------------- | --------- | --------- |
| SortedPairs | Returns a sorted list of key/value pairs.      |           | Pairs     |
| Remove      | Returns a copy of the KV with the keys removed | []string  | [KV](#kv) |
| Names       | Return the names of the label names            |           | []string  |
| Values      | Return a list of the values                    |           | []string  |

Here's an example of using these methods:

```go
{{ define "custom_template" }}
  {{ .CommonLabels.SortedPairs }}
  {{ .CommonLabels.Names }}
  {{ .CommonLabels.Values }}
  {{ .CommonLabels.Remove (stringSlice "grafana_folder") }}
{{ end }}
```

## Time

Some template functions and properties return a `Time` object, which refers to the [type `Time`](https://pkg.go.dev/time#Time) in Go's time package.

When accessing a `Time` object, you can use various [`Time` functions](https://pkg.go.dev/time#Time) in your templates as follows.

```go
{{ define "custom_template" }}
  {{ range .Alerts }}
    {{ .StartsAt  }}
    {{ .StartsAt.Add 6000000000000  }}
    {{ .StartsAt.Add -6000000000000  }}
    {{ .StartsAt.AddDate 1 0 0  }}
    {{ .StartsAt.Year   }}/{{ .StartsAt.Month   }}/{{ .StartsAt.Day   }}
    {{ .StartsAt.Hour   }}:{{ .StartsAt.Minute   }}:{{ .StartsAt.Second   }}
    {{ .StartsAt.YearDay   }}-{{ .StartsAt.Weekday   }}
    {{ .StartsAt.Unix }} {{ .StartsAt.UnixMilli }}
  {{ end}}
{{ end }}
```

## Functions

Functions can perform actions in templates such as transforming or formatting data.

Grafana templates support [Go template functions](https://pkg.go.dev/text/template#hdr-Functions) such as `index`, `and`, `printf`, and `len`.

Grafana templates also support these Alertmanager functions:

| Name           | Arguments                   | Returns       | Description                                                                                                                                                                                                |
| -------------- | --------------------------- | ------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `title`        | string                      | string        | Capitalizes the first character of each word.                                                                                                                                                              |
| `toUpper`      | string                      | string        | Returns all text in uppercase.                                                                                                                                                                             |
| `toLower`      | string                      | string        | Returns all text in lowercase.                                                                                                                                                                             |
| `trimSpace`    | string                      | string        | Removes leading and trailing white spaces.                                                                                                                                                                 |
| `match`        | pattern, text               | boolean       | Matches the text against a regular expression pattern.                                                                                                                                                     |
| `reReplaceAll` | pattern, replacement, text  | string        | Replaces text matching the regular expression.                                                                                                                                                             |
| `join`         | Separator, slice of strings | string        | Joins strings with the specified separator.                                                                                                                                                                |
| `safeHtml`     | string                      | string        | Marks string as HTML not requiring auto-escaping.                                                                                                                                                          |
| `stringSlice`  | Zero or more strings        | []string      | Returns the arguments as a slice of strings.                                                                                                                                                               |
| `toJson`       | any                         | string        | Encodes a value as JSON.                                                                                                                                                                                   |
| `date`         | string, [Time](#time)       | string        | Format a time in the specified format. For format options, refer to [Go's time format documentation](https://pkg.go.dev/time#pkg-constants).                                                               |
| `tz`           | string, [Time](#time)       | [Time](#time) | Returns the time in the specified time zone, such as `Europe/Paris`. For available time zones, refer to the [list of time zone identifiers](https://en.wikipedia.org/wiki/List_of_tz_database_time_zones). |

Here's an example using some functions to format text:

```go
{{ define "custom_template" }}
  {{ title "hello, world!" }}
  {{ toUpper "Hello, world!" }}
  {{ toLower "Hello, world!" }}
  {{ trimSpace "Hello, world!" }}
  {{ match "a.*" "abc" }}
  {{ reReplaceAll "localhost:(.*)" "example.com:$1" "localhost:8080" }}
  {{ join "-" (stringSlice "a" "b" "c") }}
  {{ safeHtml "<b>Text</b>"}}
  {{ stringSlice "a" "b" "c" }}
{{ end }}
```

`date` and `tz` can format times. For example, to print the time an alert fired in the format `15:04:05 MST`:

```go
{{ define "custom_template" }}
  {{ range .Alerts }}
    {{ .StartsAt | date "15:04:05 MST" }}
  {{ end}}
{{ end }}
```

You can then use `tz` to change the timezone from UTC to local time, such as `Europe/Paris`.

```go
{{ define "custom_template" }}
  {{ range .Alerts }}
    {{ .StartsAt | tz "Europe/Paris" }}
    {{ .StartsAt | tz "Europe/Paris" | date "15:04:05 MST" }}
  {{ end}}
{{ end }}
```

```template-output
2024-10-30 21:01:45.227 +0100 CET
21:01:45 CET
```

## Mimir helper functions

Grafana templates also support the following Mimir helpers. These helpers run in Grafana Alertmanager and use its notification data.

- `tenantID` takes no arguments. It returns the Grafana organization ID during notification delivery. In Mimir Alertmanager, it returns the Mimir tenant ID instead.
- `grafanaExploreURL` takes the Grafana base URL, data source UID, start time, end time, and PromQL query. It returns a Grafana Explore URL for the range query.
- `queryFromGeneratorURL` takes a Prometheus generator URL. It returns the PromQL query in `g0.expr`, or an error if the URL doesn't contain that parameter.

For examples, refer to [Mimir Alertmanager templating](https://grafana.com/docs/mimir/latest/references/architecture/components/alertmanager/#templating).

## Additional Grafana functions {#namespaced-functions}

{{< admonition type="note" >}}

These additional functions are not yet [generally available](https://grafana.com/docs/release-life-cycle/#general-availability) in Grafana Cloud.

{{< /admonition >}}

Grafana templates support the following additional functions.

### Collection functions

| Name          | Arguments                   | Returns | Description                                                                                                        |
| ------------- | --------------------------- | ------- | ------------------------------------------------------------------------------------------------------------------ |
| `coll.Dict`   | Alternating keys and values | map     | Creates a map and converts its keys to strings. If you omit the final value, the last key maps to an empty string. |
| `coll.Slice`  | Zero or more values         | []any   | Creates a slice from the arguments. Use `range` to iterate over the slice.                                         |
| `coll.Append` | value any, list []any       | []any   | Creates a new list by appending a value to the end of an existing list. Does not modify the original list.         |

Example using collection functions:

```go
{{ define "collection.example" }}
{{- /* Create a dictionary of alert metadata */ -}}
{{- $metadata := coll.Dict
    "severity" "critical"
    "team" "infrastructure"
    "environment" "production"
-}}

{{- /* Create a slice of affected services */ -}}
{{- $services := coll.Slice "database" "cache" "api" -}}

{{- /* Append a new service to the list */ -}}
{{- $services = coll.Append "web" $services -}}

{{- /* Use the collections in a template */ -}}
Affected Services: {{ range $services }}{{ . }},{{ end }}

Alert Metadata:
{{- range $k, $v := $metadata }}
  {{ $k }}: {{ $v }}
{{- end }}
{{ end }}
```

Output:

```
Affected Services: database,cache,api,web,

Alert Metadata:
  environment: production
  severity: critical
  team: infrastructure
```

### Data functions

| Name                | Arguments              | Returns | Description                                                                                                                           |
| ------------------- | ---------------------- | ------- | ------------------------------------------------------------------------------------------------------------------------------------- |
| `data.JSON`         | JSON string            | any     | Parses a JSON object or array for use in the template.                                                                                |
| `data.ToJSON`       | obj any                | string  | Serializes any object (maps, arrays, etc.) into a JSON string. Useful for creating webhook payloads.                                  |
| `data.ToJSONPretty` | indent string, obj any | string  | Creates an indented JSON string representation of an object. The first argument specifies the indentation string, such as two spaces. |

Example using data functions:

```go
{{ define "data.example" }}
{{- /* First, let's create some alert data as a JSON string */ -}}
{{ $jsonString := `{
  "service": {
    "name": "payment-api",
    "environment": "production",
    "thresholds": {
      "error_rate": 5,
      "latency_ms": 100
    }
  }
}` }}

{{- /* Parse the JSON string into an object we can work with */ -}}
{{ $config := $jsonString | data.JSON }}

{{- /* Create a new alert payload */ -}}
{{ $payload := coll.Dict
    "service" $config.service.name
    "environment" $config.service.environment
    "status" .Status
    "errorThreshold" $config.service.thresholds.error_rate
}}

{{- /* Output the payload in different JSON formats */ -}}
Compact JSON: {{ $payload | data.ToJSON }}

Pretty JSON with 2-space indent:
{{ $payload | data.ToJSONPretty "  " }}
{{ end }}
```

Output:

```
Compact JSON: {"environment":"production","errorThreshold":5,"service":"payment-api","status":"resolved"}

Pretty JSON with 2-space indent:
{
  "environment": "production",
  "errorThreshold": 5,
  "service": "payment-api",
  "status": "resolved"
}
```

### Template functions

| Name          | Arguments                    | Returns | Description                                                                                                                                  |
| ------------- | ---------------------------- | ------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| `tmpl.Exec`   | name string, [context any]   | string  | Executes a named template and returns the result as a string. Similar to the `template` action but allows for post-processing of the result. |
| `tmpl.Inline` | template string, context any | string  | Renders a string as a template.                                                                                                              |

```go
{{ define "template.example" -}}
{{ coll.Dict
    "info" (tmpl.Exec `info` . | data.JSON)
    "severity" (tmpl.Inline `{{ print "critical" | toUpper }}` . )
    | data.ToJSONPretty " "}}
{{- end }}

{{- /* Define a sub-template */ -}}
{{ define "info" -}}
{{coll.Dict
    "team" "infrastructure"
    "environment" "production" | data.ToJSON }}
{{- end }}
```

Output:

```json
{
  "info": {
    "environment": "production",
    "team": "infrastructure"
  },
  "severity": "CRITICAL"
}
```

### Time functions

| Name       | Arguments | Returns | Description                                                                                                  |
| ---------- | --------- | ------- | ------------------------------------------------------------------------------------------------------------ |
| `time.Now` |           | Time    | Returns the current local time as a `time.Time` value. Use Go time formatting functions to format the value. |

Example using time functions:

```go
{{ define "time.example" }}
{{- /* Get current time in different formats */ -}}
Current Time (UTC): {{ (time.Now).UTC.Format "2006-01-02 15:04:05 MST" }}
Current Time (Local): {{ (time.Now).Format "Monday, January 2, 2006 at 15:04:05" }}

{{- /* Compare each alert's start time with the current time. */ -}}
{{ range .Alerts }}
Alert started: {{ (time.Now).Sub .StartsAt }} ago
{{- end }}
{{ end }}
```

Example output for a notification that contains one alert:

```text
Current Time (UTC): 2025-03-08 18:14:27 UTC
Current Time (Local): Saturday, March 8, 2025 at 14:14:27
Alert started: 25h49m32.78574723s ago
```

## Differences with annotation and label templates

In the alert rule, you can also template annotations and labels to include additional information. For example, you might add a `summary` annotation that displays the query value triggering the alert.

Annotation and label templates add relevant information to individual alert instances, while notification templates inform about a group of alert instances.

Since both types of templates operate in distinct contexts, the [functions and variables available in annotation and label templates](/docs/grafana/<GRAFANA_VERSION>/alerting/alerting-rules/templates/reference/) differ from those used in notification templates.
