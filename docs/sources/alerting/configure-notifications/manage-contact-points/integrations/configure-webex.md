---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-webex/
description: Send alert notifications to a Webex space through a bot.
keywords:
  - grafana
  - alerting
  - Cisco Webex Teams
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: Cisco Webex Teams
title: Configure Cisco Webex Teams for Alerting
weight: 103
---

# Configure Cisco Webex Teams for Alerting

Send alert notifications to a Webex space through a bot.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

Create a [Webex bot](https://developer.webex.com/docs/bots) and add it to the destination space. Copy the bot access token and the [room ID](https://developer.webex.com/docs/api/v1/rooms/list-rooms).

### Integration fields

The following table lists the Cisco Webex Teams fields in the contact point editor and their configuration names.

| Field                     | Configuration name | Properties                                                                                                                | Description                                                                                                                                                                                                       |
| ------------------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Cisco Webex API URL**   | `api_url`          | [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields)     | Endpoint for posting messages. Defaults to `https://webexapis.com/v1/messages`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).         |
| **Room ID**               | `room_id`          | Required                                                                                                                  | ID of the Webex space that receives messages.                                                                                                                                                                     |
| **Bot Token**             | `bot_token`        | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Access token for the bot that posts messages.                                                                                                                                                                     |
| **Notification Template** | `message`          |                                                                                                                           | Message body with Markdown support. Grafana truncates the rendered text to 4,096 bytes. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). |

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as Prometheus Alertmanager v0.27 and [Grafana Mimir 3.0.x](https://grafana.com/docs/mimir/v3.0.x/references/architecture/components/alertmanager/).
For the versions that Grafana can import, refer to [Import Alertmanager configuration to Grafana-managed notifications](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/import-alertmanager-configuration/#limitations).

### Integration fields

The following table lists the supported fields.

| Field             | Configuration name | Properties | Description                                                                                                                                                                                                                                                             |
| ----------------- | ------------------ | ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **API URL**       | `api_url`          | Required   | Webex API endpoint for posting messages.                                                                                                                                                                                                                                |
| **Room ID**       | `room_id`          | Required   | ID of the destination Webex space.                                                                                                                                                                                                                                      |
| **Message**       | `message`          |            | Message body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `webex.default.message` template. Grafana truncates the rendered Legacy message to 7,439 bytes. |
| **HTTP Config**   | `http_config`      | Required   | Set `authorization.credentials` to the bot token for bearer authentication. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client).                                           |
| **Send resolved** | `send_resolved`    |            | Send notifications when alerts resolve. Defaults to `true`.                                                                                                                                                                                                             |

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Create a contact point

In Grafana Alerting, configure the destination for Cisco Webex Teams notifications.

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration** and select **Contact points**.
1. Click **New contact point**.
1. Enter a contact point name.
1. From the **Integration** list, select **Cisco Webex Teams**.
1. Enter the destination **Room ID** and the **Bot Token**.
1. Review the [integration fields](#integration-fields) before you send a test notification.
1. If you use Grafana Alertmanager, click **Test**, then click **Send test notification**. Verify that the intended recipient receives the notification.
1. Click **Save contact point**.

To start sending alert notifications to the contact point, refer to [Enable notifications for a contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#enable-notifications-for-a-contact-point).
