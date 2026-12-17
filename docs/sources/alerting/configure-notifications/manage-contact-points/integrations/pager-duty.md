---
aliases:
  - ../../../alerting-rules/manage-contact-points/integrations/pager-duty/ # /docs/grafana/<GRAFANA_VERSION>/alerting/alerting-rules/manage-contact-points/integrations/pager-duty/
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/pager-duty/
description: Configure the PagerDuty integration for Alerting
keywords:
  - grafana
  - alerting
  - pagerduty
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: PagerDuty
title: Configure PagerDuty for Alerting
weight: 150
---

# Configure PagerDuty for Alerting

Use Grafana Alerting to trigger PagerDuty incidents when alerts fire and resolve them when alerts return to normal.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for PagerDuty receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

The Grafana integration sends events to PagerDuty Events API v2.
Before you begin, you need a [PagerDuty](https://www.pagerduty.com/) account and a service with an Events API v2 integration.
If you already have an integration key for that service, skip to [Create a contact point](#create-a-contact-point).

### Create a service

In PagerDuty, a service represents a component, microservice, or infrastructure element that a team oversees, manages, and monitors.

1. Refer to the [PagerDuty services and integrations guide](https://support.pagerduty.com/docs/services-and-integrations#create-a-service).

1. Follow steps 1 to 5 under **Create a Service**.

{{< admonition type="note" >}}
In step 5, choose **Create a service without an integration**.
{{< /admonition >}}

### Obtain a PagerDuty integration key

Use the integration key to send events to the correct PagerDuty service.

1. In PagerDuty, open the service and click **Integrations**.
1. Click **+ Add an integration**.
1. Select **Events API V2**.
1. Click **Add**.
1. Click the drop-down arrow to display the integration details.
1. Copy the **Integration Key**.

### Integration fields

The table lists the PagerDuty fields in the contact point editor and their configuration names.

| Field               | Configuration name | Properties                                                                                                                | Description                                                                                                                                                                                                                                           |
| ------------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Integration Key** | `integrationKey`   | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | PagerDuty Events API v2 key for the service that receives the events.                                                                                                                                                                                 |
| **Severity**        | `severity`         |                                                                                                                           | Event severity: `critical`, `error`, `warning`, or `info`. Grafana uses `critical` for missing or unrecognized values. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).      |
| **Class**           | `class`            |                                                                                                                           | Type of event, for example, `disk_full`. Defaults to `default`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                             |
| **Component**       | `component`        |                                                                                                                           | Affected part of the system, for example, `database`. Defaults to `Grafana`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                |
| **Group**           | `group`            |                                                                                                                           | Logical group of related components, for example, `checkout`. Defaults to `default`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                        |
| **Summary**         | `summary`          |                                                                                                                           | Incident title. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.title` template. Grafana truncates the rendered text to 1,024 characters. |
| **Source**          | `source`           |                                                                                                                           | Identifier of the affected system. Defaults to the Grafana server's hostname or, if unavailable, the **Client** value. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).      |
| **Client**          | `client`           |                                                                                                                           | Name of the application that sent the event. Defaults to `Grafana`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                         |
| **Client URL**      | `client_url`       |                                                                                                                           | Link from the incident to the sending application. Defaults to the Grafana external URL. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                    |
| **Details**         | `details`          |                                                                                                                           | Additional incident information as string key-value pairs. You can override a default entry by using the same key. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).          |
| **URL**             | `url`              | [Protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields)     | PagerDuty endpoint that receives events. Defaults to `https://events.pagerduty.com/v2/enqueue`.                                                                                                                                                       |

By default, **Details** includes the lists of firing and resolved alerts (`firing` and `resolved`) and their counts (`num_firing` and `num_resolved`).

You can use [Grafana notification templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/) to customize event fields.
For example, if all alerts in a group share the `instance` label, set **Source** to `{{ .CommonLabels.instance }}`.
PagerDuty then identifies the affected instance instead of the Grafana server.

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as [Prometheus Alertmanager v0.34.1](https://prometheus.io/docs/alerting/0.34/configuration/#pagerduty_config) and [Grafana Mimir 3.2.7](https://grafana.com/docs/mimir/v3.2.x/references/architecture/components/alertmanager/), except as noted in [Limitations](#limitations).

### Integration fields

The following tables list the supported fields.
The Grafana integration version (v0 or v1) is separate from the PagerDuty Events API version.
Use `routing_key` for Events API v2 or `service_key` for Events API v1. If you supply both, Grafana uses Events API v1.

| Field             | Configuration name | Properties                                                                                                                 | Description                                                                                                                                                                                                                                                                                                                                                                                                                |
| ----------------- | ------------------ | -------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Routing key**   | `routing_key`      | Required*, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Required only for Events API v2. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                                                                                                                                                          |
| **Service key**   | `service_key`      | Required*, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Required only for the PagerDuty Prometheus integration (Events API v1). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                                                                                                                   |
| **URL**           | `url`              | Required                                                                                                                   | Endpoint for Events API v2. With `service_key`, Grafana uses the fixed PagerDuty Events API v1 endpoint instead.                                                                                                                                                                                                                                                                                                           |
| **Description**   | `description`      |                                                                                                                            | Incident description for Events API v1 or event summary for Events API v2. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `pagerduty.default.description` template. Grafana truncates the rendered text to 1,024 characters.                                                                                    |
| **Client**        | `client`           |                                                                                                                            | Name of the application that sent the event. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `pagerduty.default.client` template.                                                                                                                                                                                |
| **Client URL**    | `client_url`       |                                                                                                                            | Link to the sending application. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `pagerduty.default.clientURL` template.                                                                                                                                                                                         |
| **Details**       | `details`          |                                                                                                                            | Additional incident information. Defaults to `firing`, `resolved`, `num_firing`, and `num_resolved`. Events API v2 supports nested objects and arrays. Use string keys for nested objects. If the event exceeds 512,000 bytes, Grafana replaces the custom details with an error message. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |
| **HTTP Config**   | `http_config`      |                                                                                                                            | HTTP client settings for authentication, proxies, and TLS. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client).                                                                                                                                                                                                               |
| **Timeout**       | `timeout`          |                                                                                                                            | Maximum request duration, for example, `10s` or `1s500ms`. The default, `0s`, adds no timeout. A longer timeout doesn't extend `group_interval`.                                                                                                                                                                                                                                                                           |
| **Send resolved** | `send_resolved`    |                                                                                                                            | Send notifications when alerts resolve. Defaults to `true`.                                                                                                                                                                                                                                                                                                                                                                |

The following fields apply only to Events API v2 (`routing_key`).

| Field         | Configuration name | Properties | Description                                                                                                                                                                                                                               |
| ------------- | ------------------ | ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Source**    | `source`           |            | System that generated the event, such as a hostname. Defaults to `client`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                               |
| **Severity**  | `severity`         |            | Event severity: `critical`, `error`, `warning`, or `info`. Defaults to `error`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                          |
| **Class**     | `class`            |            | Type of event, for example, `disk_full`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                 |
| **Component** | `component`        |            | Affected part of the system, for example, `database`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                    |
| **Group**     | `group`            |            | Group of related sources, for example, a cluster name. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                   |
| **Images**    | `images`           |            | List of images. Refer to [Legacy PagerDuty images](#legacy-pagerduty-images). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                            |
| **Links**     | `links`            |            | List of related resources, such as runbooks. Refer to [Legacy PagerDuty links](#legacy-pagerduty-links). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |

#### Legacy PagerDuty images

Grafana skips entries in `images[]` that lack `src`.

| Field      | Configuration name | Properties | Description                                                                                                                                                                    |
| ---------- | ------------------ | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **URL**    | `href`             |            | Destination URL when a user follows the link. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |
| **Source** | `src`              |            | URL of the image to display. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                  |
| **Alt**    | `alt`              |            | Alternative text for the image. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).               |

#### Legacy PagerDuty links

Grafana skips entries in `links[]` that lack `href`.

| Field    | Configuration name | Properties | Description                                                                                                                                                                    |
| -------- | ------------------ | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **URL**  | `href`             |            | Destination URL when a user follows the link. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |
| **Text** | `text`             |            | Label for the link. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                           |

### Limitations

- **Timeout**: Unlike Alertmanager, Grafana accepts only unsigned whole numbers in units of milliseconds or larger. For example, use `1s500ms` instead of `1.5s`.
- **Nested details**: The contact point editor can't edit nested values in `details`. Use the notification API or supply them during import.
- **HTTP errors**: For Events API v2, Grafana reports HTTP 401, 403, and 429 as `clientError`. Alertmanager v0.34.1 reports 401 and 403 as `authError` and 429 as `rateLimited`.
- **Tracing**: Grafana doesn't include Alertmanager v0.34.1's HTTP client spans in notification traces.

{{< admonition type="caution" >}}
When you save a Grafana-managed contact point in the UI, Grafana removes properties with `null` or empty string (`""`) values from `details`.
This applies even if you edit an unrelated field or originally supplied the details through the API or an import.
Grafana removes these properties at every level, including inside objects in arrays.
It keeps `null` and `""` when they're array elements themselves.
{{< /admonition >}}

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Create a contact point

In Grafana Alerting, create a contact point for the PagerDuty service.

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration**, then select the **Contact points** tab.
1. Click **New contact point**.
1. Enter a contact point name.
1. From the Integration list, select **PagerDuty**.
1. Paste your integration key into **Integration Key**.
1. Optional: Customize the [integration fields](#integration-fields) to identify the affected system and describe the incident.
1. If you use Grafana Alertmanager, click **Test**, then click **Send test notification**.
   Verify that the incident appears in the service's **Activity** tab in PagerDuty.

1. Click **Save contact point**.

To start sending alert notifications to the contact point, refer to [Enable notifications for a contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#enable-notifications-for-a-contact-point).
