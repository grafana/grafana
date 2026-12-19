---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-victorops/
description: Send alert events to VictorOps (Splunk On-Call) and route incidents to an escalation policy.
keywords:
  - grafana
  - alerting
  - VictorOps
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: VictorOps
title: Configure VictorOps for Alerting
weight: 162
---

# Configure VictorOps for Alerting

Send alert events to VictorOps (Splunk On-Call) and route incidents to an escalation policy.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

Enable the REST integration in VictorOps. Copy the endpoint URL and replace its routing key placeholder with the key for your escalation policy.

### Integration fields

The following table lists the VictorOps fields in the contact point editor and their configuration names.

| Field            | Configuration name | Properties                                                                                                                                                                                                                                       | Description                                                                                                                                                                                                                   |
| ---------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **URL**          | `url`              | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields), [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields) | Complete VictorOps REST endpoint, including the API key and routing key. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                            |
| **Message Type** | `messageType`      |                                                                                                                                                                                                                                                  | Event type for firing alerts. Defaults to `CRITICAL`. Grafana sends `RECOVERY` when alerts resolve. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). |
| **Title**        | `title`            |                                                                                                                                                                                                                                                  | Display name of the affected entity. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.title` template.             |
| **Description**  | `description`      |                                                                                                                                                                                                                                                  | State message. Grafana truncates the rendered text to 20,480 characters. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                            |

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as [Prometheus Alertmanager v0.34.1](https://prometheus.io/docs/alerting/0.34/configuration/#victorops_config) and [Grafana Mimir 3.2.7](https://grafana.com/docs/mimir/v3.2.x/references/architecture/components/alertmanager/), except as noted in [Limitations](#limitations).

### Integration fields

The following table lists the supported fields.

| Field                   | Configuration name    | Properties                                                                                                                | Description                                                                                                                                                                                                                                                                                                                    |
| ----------------------- | --------------------- | ------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **API key**             | `api_key`             | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | API key for the REST integration.                                                                                                                                                                                                                                                                                              |
| **API URL**             | `api_url`             | Required                                                                                                                  | Base URL of the VictorOps REST endpoint, without the API key or routing key.                                                                                                                                                                                                                                                   |
| **Routing key**         | `routing_key`         | Required                                                                                                                  | Routing key that determines which escalation policy receives the event. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                       |
| **Message type**        | `message_type`        |                                                                                                                           | Event type for firing alerts. Defaults to `CRITICAL`. Resolved alerts use `RECOVERY`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                         |
| **Entity display name** | `entity_display_name` |                                                                                                                           | Display name of the affected entity. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                                                          |
| **State message**       | `state_message`       |                                                                                                                           | Description of the alert state. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                                                               |
| **Monitoring tool**     | `monitoring_tool`     |                                                                                                                           | Name of the monitoring system that sent the event. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                                            |
| **Custom Fields**       | `custom_fields`       |                                                                                                                           | Additional event properties. Don't use `routing_key`, `message_type`, `state_message`, `entity_display_name`, `monitoring_tool`, `entity_id`, or `entity_state` in `custom_fields`. Values can contain [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |
| **HTTP Config**         | `http_config`         |                                                                                                                           | HTTP client settings for authentication, proxies, and TLS. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client).                                                                                                                   |
| **Send resolved**       | `send_resolved`       |                                                                                                                           | Send notifications when alerts resolve. Defaults to `true`.                                                                                                                                                                                                                                                                    |

### Limitations

- **HTTP errors**: Grafana reports HTTP 401, 403, and 429 as `clientError`. Alertmanager v0.34.1 reports 401 and 403 as `authError` and 429 as `rateLimited`.
- **Tracing**: Grafana doesn't include Alertmanager v0.34.1's HTTP client spans in notification traces.

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Create a contact point

In Grafana Alerting, configure the destination for VictorOps notifications.

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration** and select **Contact points**.
1. Click **New contact point**.
1. Enter a contact point name.
1. From the **Integration** list, select **VictorOps**.
1. Paste the complete endpoint into **URL**. Keep it secret because it contains the API key.
1. Review the [integration fields](#integration-fields) before you send a test notification.
1. If you use Grafana Alertmanager, click **Test**, then click **Send test notification**. Verify that the intended recipient receives the notification.
1. Click **Save contact point**.

To start sending alert notifications to the contact point, refer to [Enable notifications for a contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#enable-notifications-for-a-contact-point).
