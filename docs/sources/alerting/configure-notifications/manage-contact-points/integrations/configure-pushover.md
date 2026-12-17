---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-pushover/
description: Send push notifications to phones and other devices when alerts fire or resolve.
keywords:
  - grafana
  - alerting
  - Pushover
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: Pushover
title: Configure Pushover for Alerting
weight: 152
---

# Configure Pushover for Alerting

Send push notifications to phones and other devices when alerts fire or resolve.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

You need an application API token and the user or group key for the recipient. Obtain them from [Pushover](https://pushover.net/).

### Integration fields

The following table lists the Pushover fields in the contact point editor and their configuration names.

| Field                                         | Configuration name | Properties                                                                                                                | Description                                                                                                                                                                                                                                                   |
| --------------------------------------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **API Token**                                 | `apiToken`         | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | API token for the Pushover application.                                                                                                                                                                                                                       |
| **User key(s)**                               | `userKey`          | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | User or group key that identifies the recipient. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                                                    |
| **Device(s) (optional)**                      | `device`           |                                                                                                                           | Name of the device to notify. Leave empty to notify all devices for the recipient. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                  |
| **Alerting priority**                         | `priority`         |                                                                                                                           | Priority for firing alerts. Use `2` for emergency notifications.                                                                                                                                                                                              |
| **OK priority**                               | `okPriority`       |                                                                                                                           | Priority for resolved alerts.                                                                                                                                                                                                                                 |
| **Retry (Only used for Emergency Priority)**  | `retry`            | Required*                                                                                                                 | Required only for priority `2`. Seconds between retries until the recipient acknowledges the notification, for example, `30`.                                                                                                                                 |
| **Expire (Only used for Emergency Priority)** | `expire`           | Required*                                                                                                                 | Required only for priority `2`. Seconds before Pushover stops retrying, for example, `3600`.                                                                                                                                                                  |
| **Alerting sound**                            | `sound`            |                                                                                                                           | Sound for firing alerts. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                                                                            |
| **OK sound**                                  | `okSound`          |                                                                                                                           | Sound for resolved alerts. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                                                                          |
| **Upload image**                              | `uploadImage`      |                                                                                                                           | Attach a screenshot when one is available.                                                                                                                                                                                                                    |
| **Title**                                     | `title`            |                                                                                                                           | Notification title. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.title` template.                                                              |
| **Message**                                   | `message`          |                                                                                                                           | Notification body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.message` template. Grafana truncates the rendered message to 1,024 characters. |

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as [Prometheus Alertmanager v0.34.1](https://prometheus.io/docs/alerting/0.34/configuration/#pushover_config) and [Grafana Mimir 3.2.7](https://grafana.com/docs/mimir/v3.2.x/references/architecture/components/alertmanager/), except as noted in [Limitations](#limitations).

### Integration fields

The following table lists the supported fields.

| Field             | Configuration name | Properties                                                                                                                | Description                                                                                                                                                                                                                                                                   |
| ----------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **User key**      | `user_key`         | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Recipient user or group key. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                 |
| **Token**         | `token`            | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | API token for the Pushover application. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                      |
| **Title**         | `title`            |                                                                                                                           | Notification title. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `pushover.default.title` template.                                                              |
| **Message**       | `message`          |                                                                                                                           | Notification body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `pushover.default.message` template. Grafana truncates the rendered message to 1,024 characters. |
| **URL**           | `url`              |                                                                                                                           | Supplementary link in the notification, not the Pushover API endpoint. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                       |
| **URL Title**     | `url_title`        |                                                                                                                           | Text to display for the supplementary link. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                  |
| **Device**        | `device`           |                                                                                                                           | Target device name. Leave empty to notify all devices for the recipient. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                     |
| **Sound**         | `sound`            |                                                                                                                           | Notification sound. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                          |
| **Priority**      | `priority`         |                                                                                                                           | Priority from `-2` to `2`. Defaults to `2` for firing alerts and `0` for resolved alerts. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                    |
| **Retry**         | `retry`            |                                                                                                                           | Interval between emergency notifications. Defaults to `1m`.                                                                                                                                                                                                                   |
| **Expire**        | `expire`           |                                                                                                                           | Time before Pushover stops retrying an emergency notification. Defaults to `1h`.                                                                                                                                                                                              |
| **TTL**           | `ttl`              |                                                                                                                           | Time before Pushover removes the notification from the device.                                                                                                                                                                                                                |
| **HTML**          | `html`             |                                                                                                                           | Render the message as HTML. You can't enable both `html` and `monospace`.                                                                                                                                                                                                     |
| **Monospace**     | `monospace`        |                                                                                                                           | Display the message in a fixed-width font.                                                                                                                                                                                                                                    |
| **HTTP Config**   | `http_config`      |                                                                                                                           | HTTP client settings for authentication, proxies, and TLS. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client).                                                                  |
| **Send resolved** | `send_resolved`    |                                                                                                                           | Send notifications when alerts resolve. Defaults to `true`.                                                                                                                                                                                                                   |

### Limitations

- **HTTP errors**: Grafana reports HTTP 401, 403, and 429 as `clientError`. Alertmanager v0.34.1 reports 401 and 403 as `authError` and 429 as `rateLimited`.
- **Tracing**: Grafana doesn't include Alertmanager v0.34.1's HTTP client spans in notification traces.

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Create a contact point

In Grafana Alerting, configure the destination for Pushover notifications.

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration** and select **Contact points**.
1. Click **New contact point**.
1. Enter a contact point name.
1. From the **Integration** list, select **Pushover**.
1. Enter the **API Token** and the recipient key in **User key(s)**.
1. Review the [integration fields](#integration-fields) before you send a test notification.
1. If you use Grafana Alertmanager, click **Test**, then click **Send test notification**. Verify that the intended recipient receives the notification.
1. Click **Save contact point**.

To start sending alert notifications to the contact point, refer to [Enable notifications for a contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#enable-notifications-for-a-contact-point).
