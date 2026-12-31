---
aliases:
  - ../../../fundamentals/contact-points/notifiers/webhook-notifier/ # /docs/grafana/<GRAFANA_VERSION>/alerting/fundamentals/contact-points/notifiers/webhook-notifier/
  - ../../../fundamentals/contact-points/webhook-notifier/ # /docs/grafana/<GRAFANA_VERSION>/alerting/fundamentals/contact-points/webhook-notifier/
  - ../../../manage-notifications/manage-contact-points/webhook-notifier/ # /docs/grafana/<GRAFANA_VERSION>/alerting/manage-notifications/manage-contact-points/webhook-notifier/
  - alerting/manage-notifications/manage-contact-points/webhook-notifier/
  - ../../../alerting-rules/manage-contact-points/integrations/webhook-notifier/ # /docs/grafana/<GRAFANA_VERSION>/alerting/alerting-rules/manage-contact-points/integrations/webhook-notifier/

canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/webhook-notifier/
description: Configure the webhook notifier integration for Alerting
keywords:
  - grafana
  - alerting
  - guide
  - contact point
  - templating
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: Webhook
title: Configure the webhook notifier for Alerting
weight: 165
---

# Configure the webhook notifier for Alerting

Send alert notifications from Grafana Alerting to an HTTP endpoint.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

By default, Grafana sends a JSON request with alert details. You can customize the request body and configure authentication for your endpoint.

### Integration fields

The following table lists the webhook fields in the contact point editor and their configuration names.

| Field                                    | Configuration name          | Properties                                                                                                                      | Description                                                                                                                                                                                                                          |
| ---------------------------------------- | --------------------------- | ------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **URL**                                  | `url`                       | Required, [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields) | Destination URL. Don't include credentials in this field. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                  |
| **HTTP Method**                          | `httpMethod`                |                                                                                                                                 | HTTP method: `POST` or `PUT`.                                                                                                                                                                                                        |
| **HTTP Basic Authentication - Username** | `username`                  |                                                                                                                                 | Username for HTTP basic authentication.                                                                                                                                                                                              |
| **HTTP Basic Authentication - Password** | `password`                  | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields)                 | Password for HTTP basic authentication.                                                                                                                                                                                              |
| **Authorization Header - Scheme**        | `authorization_scheme`      |                                                                                                                                 | Authorization header scheme. Defaults to `Bearer`.                                                                                                                                                                                   |
| **Authorization Header - Credentials**   | `authorization_credentials` | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields)                 | Credentials for the `Authorization` header.                                                                                                                                                                                          |
| **Extra Headers**                        | `headers`                   |                                                                                                                                 | Additional request headers. Override `Content-Type` if the payload isn't JSON.                                                                                                                                                       |
| **Max Alerts**                           | `maxAlerts`                 |                                                                                                                                 | Maximum number of alerts per notification. Use `0` for no limit.                                                                                                                                                                     |
| **Title**                                | `title`                     |                                                                                                                                 | Value of `title` in the [default payload](#body). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                          |
| **Message**                              | `message`                   |                                                                                                                                 | Value of `message` in the [default payload](#body). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                        |
| **Custom Payload**                       | `payload`                   |                                                                                                                                 | Replaces the entire request body. Refer to [Custom payload fields](#custom-payload-fields). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                |
| **TLS**                                  | `tlsConfig`                 |                                                                                                                                 | TLS options, including the CA certificate, client certificate, and client key. Refer to [Grafana TLS](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/http-settings/#grafana-tls).            |
| **HMAC Signature**                       | `hmacConfig`                |                                                                                                                                 | Shared secret and headers for an [HMAC signature](#hmac-signature).                                                                                                                                                                  |
| **HTTP Config**                          | `http_config`               |                                                                                                                                 | HTTP client settings for [OAuth2 authentication](#oauth2-authentication). Refer to [Grafana HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/http-settings/#grafana-http-client). |

{{< admonition type="caution" >}}

Grafana stores the v1 URL in plain text. Anyone who can read the contact point can read the URL. Don't include tokens or passwords in it.

To authenticate to your webhook endpoint, use the authorization fields in the [integration fields](#integration-fields) instead, such as Basic Authentication or the Authorization request header. These fields are stored securely and are masked on read.

{{< /admonition >}}

{{< admonition type="note" >}}

You can configure either HTTP Basic Authentication or the Authorization request header, but not both.

{{< /admonition >}}

#### Custom payload fields

Use these fields inside `payload`.

| Field                 | Configuration name | Properties | Description                                                                                                                                         |
| --------------------- | ------------------ | ---------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Payload Template**  | `template`         | Required   | Defines the request body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). |
| **Payload Variables** | `vars`             |            | Key-value pairs available to the template as `.Vars`.                                                                                               |

#### HMAC signature

You can secure your webhook notifications using HMAC signatures to verify the authenticity and integrity of the requests. When enabled, Grafana signs the webhook payload with a shared secret using HMAC-SHA256.

Use these fields inside `hmacConfig`.

| Field                | Configuration name | Properties                                                                                                                | Description                                                                                         |
| -------------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------- |
| **Secret**           | `secret`           | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Shared key for signing the request body.                                                            |
| **Header**           | `header`           |                                                                                                                           | Header that carries the HMAC signature. Defaults to `X-Grafana-Alerting-Signature`.                 |
| **Timestamp header** | `timestampHeader`  |                                                                                                                           | Header that carries the Unix timestamp. Setting this field includes the timestamp in the signature. |

When HMAC signing is configured, Grafana generates a signature using HMAC-SHA256 with your secret key. If a timestamp header is specified, a Unix timestamp is included in the signature calculation. The signature is calculated as:

```
HMAC(timestamp + ":" + body)
```

The timestamp is sent in the specified header. If no timestamp header is specified, the signature is calculated just from the request body. The signature is sent as a hex-encoded string in the specified signature header.

##### Validate a request

To validate incoming webhook requests from Grafana, follow these steps:

1. Extract the signature from the header (default is `X-Grafana-Alerting-Signature`).
2. If you configured a timestamp header, extract the timestamp value and verify it's recent to prevent replay attacks.
3. Calculate the expected signature:
   - Create an HMAC-SHA256 hash using your shared secret
   - If using timestamps, include the timestamp followed by a colon (`:`) before the request body
   - Hash the raw request body
   - Convert the result to a hexadecimal string
4. Compare the calculated signature with the one in the request header.

#### OAuth2 authentication

You can authenticate webhook requests using OAuth2 client credentials. When configured, Grafana requests an access token from the token URL using the client ID and secret, then includes the token as a bearer token in the `Authorization` header of the webhook request.

{{< admonition type="note" >}}

If you configure OAuth2 authentication, it takes precedence over HTTP Basic Authentication and the Authorization request header for the webhook request.

{{< /admonition >}}

For the token, TLS, and proxy settings, refer to [Grafana OAuth2](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/http-settings/#grafana-oauth2).

#### Optional notification settings

Use this setting to control resolved notifications.

| Option                   | Description                                                         |
| ------------------------ | ------------------------------------------------------------------- |
| Disable resolved message | Enable this option to prevent notifications when an alert resolves. |

### Default JSON payload

The following example shows the payload of a webhook notification containing information about two firing alerts:

```json
{
  "receiver": "My Super Webhook",
  "status": "firing",
  "orgId": 1,
  "alerts": [
    {
      "status": "firing",
      "labels": {
        "alertname": "High memory usage",
        "team": "blue",
        "zone": "us-1"
      },
      "annotations": {
        "description": "The system has high memory usage",
        "runbook_url": "https://myrunbook.com/runbook/1234",
        "summary": "This alert was triggered for zone us-1"
      },
      "startsAt": "2021-10-12T09:51:03.157076+02:00",
      "endsAt": "0001-01-01T00:00:00Z",
      "generatorURL": "https://play.grafana.org/alerting/1afz29v7z/edit",
      "fingerprint": "c6eadffa33fcdf37",
      "silenceURL": "https://play.grafana.org/alerting/silence/new?alertmanager=grafana&matchers=alertname%3DT2%2Cteam%3Dblue%2Czone%3Dus-1",
      "dashboardURL": "",
      "panelURL": "",
      "values": {
        "B": 44.23943737541908,
        "C": 1
      }
    },
    {
      "status": "firing",
      "labels": {
        "alertname": "High CPU usage",
        "team": "blue",
        "zone": "eu-1"
      },
      "annotations": {
        "description": "The system has high CPU usage",
        "runbook_url": "https://myrunbook.com/runbook/1234",
        "summary": "This alert was triggered for zone eu-1"
      },
      "startsAt": "2021-10-12T09:56:03.157076+02:00",
      "endsAt": "0001-01-01T00:00:00Z",
      "generatorURL": "https://play.grafana.org/alerting/d1rdpdv7k/edit",
      "fingerprint": "bc97ff14869b13e3",
      "silenceURL": "https://play.grafana.org/alerting/silence/new?alertmanager=grafana&matchers=alertname%3DT1%2Cteam%3Dblue%2Czone%3Deu-1",
      "dashboardURL": "",
      "panelURL": "",
      "values": {
        "B": 44.23943737541908,
        "C": 1
      }
    }
  ],
  "groupLabels": {},
  "commonLabels": {
    "team": "blue"
  },
  "commonAnnotations": {},
  "externalURL": "https://play.grafana.org/",
  "version": "1",
  "groupKey": "{}:{}",
  "truncatedAlerts": 0,
  "title": "[FIRING:2]  (blue)",
  "state": "alerting",
  "message": "**Firing**\n\nLabels:\n - alertname = T2\n - team = blue\n - zone = us-1\nAnnotations:\n - description = This is the alert rule checking the second system\n - runbook_url = https://myrunbook.com\n - summary = This is my summary\nSource: https://play.grafana.org/alerting/1afz29v7z/edit\nSilence: https://play.grafana.org/alerting/silence/new?alertmanager=grafana&matchers=alertname%3DT2%2Cteam%3Dblue%2Czone%3Dus-1\n\nLabels:\n - alertname = T1\n - team = blue\n - zone = eu-1\nAnnotations:\nSource: https://play.grafana.org/alerting/d1rdpdv7k/edit\nSilence: https://play.grafana.org/alerting/silence/new?alertmanager=grafana&matchers=alertname%3DT1%2Cteam%3Dblue%2Czone%3Deu-1\n"
}
```

#### Body

The JSON payload of webhook notifications includes the following key-value pairs:

| Key                 | Type                      | Description                                                                      |
| ------------------- | ------------------------- | -------------------------------------------------------------------------------- |
| `receiver`          | string                    | Name of the contact point.                                                       |
| `status`            | string                    | Current status of the alert, `firing` or `resolved`.                             |
| `orgId`             | number                    | ID of the organization related to the payload.                                   |
| `alerts`            | array of [alerts](#alert) | Alerts that are triggering.                                                      |
| `groupLabels`       | object                    | Labels that are used for grouping, map of string keys to string values.          |
| `commonLabels`      | object                    | Labels that all alarms have in common, map of string keys to string values.      |
| `commonAnnotations` | object                    | Annotations that all alarms have in common, map of string keys to string values. |
| `externalURL`       | string                    | External URL to the Grafana instance sending this webhook.                       |
| `version`           | string                    | Version of the payload structure.                                                |
| `groupKey`          | string                    | Key that is used for grouping.                                                   |
| `truncatedAlerts`   | number                    | Number of alerts that were truncated.                                            |
| `state`             | string                    | State of the alert group (either `alerting` or `ok`).                            |

The following key-value pairs are also included in the JSON payload and can be configured in the [webhook settings using notification templates](#integration-fields).

| Key       | Type   | Description                                                                                           |
| --------- | ------ | ----------------------------------------------------------------------------------------------------- |
| `title`   | string | Custom title. Configurable in [webhook settings using notification templates](#integration-fields).   |
| `message` | string | Custom message. Configurable in [webhook settings using notification templates](#integration-fields). |

#### Alert

The Alert object represents an alert included in the notification group, as provided by the [`alerts` field](#body).

{{< docs/shared lookup="alerts/table-for-json-alert-object.md" source="grafana" version="<GRAFANA_VERSION>" >}}

### Custom payload

The `Custom Payload` option allows you to completely customize the webhook payload using [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/). This gives you full control over the structure and content of the webhook request.

For detailed information about how to create and manage notification templates, refer to [notification templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/).

{{< admonition type="note" >}}

- When using Custom Payload, the [`Title` and `Message` fields](#integration-fields) are ignored as the entire payload structure is determined by your template.
- Custom Payload is not yet [generally available](https://grafana.com/docs/release-life-cycle/#general-availability) in Grafana Cloud.

{{< /admonition >}}

For the template and variable settings, refer to [Custom payload fields](#custom-payload-fields).

Example of a custom payload template that includes variables:

```
{
  "alert_name": "{{ .CommonLabels.alertname }}",
  "status": "{{ .Status }}",
  "environment": "{{ .Vars.environment }}",
  "custom_field": "{{ .Vars.custom_field }}"
}
```

#### JSON template functions

When creating custom payloads, several template functions are available to help generate valid JSON structures. These include functions for creating dictionaries (`coll.Dict`), arrays (`coll.Slice`, `coll.Append`), and converting between JSON strings and objects (`data.ToJSON`, `data.JSON`).

For detailed information about these and other template functions, refer to [notification template functions](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/#namespaced-functions).

Example using JSON helper functions:

{{< docs/shared lookup="alerts/example-custom-json-payload.md" source="grafana" version="<GRAFANA_VERSION>" >}}

#### Example: Send alerts to Mezon

[Mezon](https://mezon.ai) is a team chat platform. Its channel webhooks accept a JSON body with a `content` field.

{{< admonition type="caution" >}}

The Mezon webhook URL contains a token, and Grafana stores the v1 **URL** field in plain text. Anyone who can read the contact point, including users with the Viewer role, can read the URL and post to that channel. Create a webhook that you use only for alerts, and replace it if the URL is exposed.

{{< /admonition >}}

To send alerts to a Mezon channel, complete the following steps:

1. [Create a contact point](#create-a-contact-point) with the webhook integration, and enter your Mezon channel webhook URL in **URL**.
1. Expand **Optional Webhook settings** and set **Max Alerts** to `10` or lower. Mezon doesn't post messages larger than 4,000 bytes, and ten long summaries can still exceed that limit, so keep alert summaries short.
1. In **Custom Payload**, edit the **Payload Template**, select **Enter custom payload template**, and paste the following template:

```
{{- $text := printf "%s (%d)" (toUpper .Status) (len .Alerts) -}}
{{- range .Alerts -}}
  {{- $text = printf "%s\n- [%s] %s" $text .Status .Labels.alertname -}}
  {{- with or .Annotations.summary .Annotations.description }}{{ $text = printf "%s: %s" $text . }}{{ end -}}
{{- end -}}
{{- $more := data.ToJSON .TruncatedAlerts -}}
{{- if and (ne $more "0") (ne $more "null") }}{{ $text = printf "%s\n... and %s more" $text $more }}{{ end -}}
{{- coll.Dict "content" $text | data.ToJSON -}}
```

The template lists the state, name, and summary or description of each alert, and the number of alerts that **Max Alerts** leaves out. `data.ToJSON` keeps quotes and line breaks in your summaries valid JSON.

A notification for two firing alerts looks like this in Mezon:

```text
FIRING (2)
- [firing] HighCPU: CPU usage is above 90%
- [firing] DiskFull: Disk usage is above 95%
```

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as Prometheus Alertmanager v0.27 and [Grafana Mimir 3.0.x](https://grafana.com/docs/mimir/v3.0.x/references/architecture/components/alertmanager/), except as noted in [Limitations](#limitations).
For the versions that Grafana can import, refer to [Import Alertmanager configuration to Grafana-managed notifications](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/import-alertmanager-configuration/#limitations).

### Integration fields

The following table lists the supported fields.

| Field             | Configuration name | Properties                                                                                                                | Description                                                                                                                                                                                                  |
| ----------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **URL**           | `url`              | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Endpoint that receives the Alertmanager version `4` JSON payload in an HTTP `POST` request. The payload doesn't include Grafana-specific fields such as `orgId`.                                             |
| **Max alerts**    | `max_alerts`       |                                                                                                                           | Maximum number of alerts in the request. The default, `0`, includes all alerts. The payload reports the number omitted in `truncatedAlerts`.                                                                 |
| **Timeout**       | `timeout`          |                                                                                                                           | Maximum request duration, for example, `10s`. The default, `0s`, adds no timeout.                                                                                                                            |
| **HTTP Config**   | `http_config`      |                                                                                                                           | HTTP client settings for authentication, proxies, and TLS. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client). |
| **Send resolved** | `send_resolved`    |                                                                                                                           | Send notifications when alerts resolve. Defaults to `true`.                                                                                                                                                  |

### Limitations

- **Timeout**: Grafana and Grafana Mimir 3.0.x support `timeout` for webhook requests. Prometheus Alertmanager v0.27 doesn't support this setting.

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Create a contact point

To create a contact point with webhook integration, complete the following steps.

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration**, then select the **Contact points** tab.
1. Click **New contact point**.
1. Enter a name for the contact point.
1. From the **Integration** list, select **Webhook**.
1. In the **URL** field, copy in your Webhook URL.
1. (Optional) Configure [additional settings](#integration-fields).
1. Click **Save contact point**.

For more details on contact points, including how to test them and enable notifications, refer to [Configure contact points](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/).
