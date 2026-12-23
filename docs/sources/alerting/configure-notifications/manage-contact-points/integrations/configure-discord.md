---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-discord/
description: Configure the Discord integration to receive notifications when your alerts are firing
keywords:
  - grafana
  - alerting
  - Discord
  - integration
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: Discord
title: Configure Discord for Alerting
weight: 105
---

# Configure Discord for Alerting

Use Grafana Alerting to send notifications to a Discord channel when alerts fire or resolve.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for Discord receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

The Grafana integration sends notifications through a Discord webhook.
Before you begin, [create a webhook in Discord](https://support.discord.com/hc/en-us/articles/228383668-Intro-to-Webhooks) for the channel that should receive alerts.
Copy the webhook URL. Keep it secret because anyone with the URL can post to the channel.

### Integration fields

Discord displays the notification title in a formatted block called an embed.
By default, Grafana places the message above the embed so that mentions can notify users.

| Field                              | Configuration name      | Properties                                                                                                                                                                                                                                       | Description                                                                                                                                                                                                                                                                          |
| ---------------------------------- | ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **Webhook URL**                    | `url`                   | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields), [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields) | Discord webhook URL for the destination channel. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                                                                           |
| **Title**                          | `title`                 |                                                                                                                                                                                                                                                  | Embed title. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.title` template. Grafana truncates the rendered title to 256 characters.                                    |
| **Message Content**                | `message`               |                                                                                                                                                                                                                                                  | Notification text. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.message` template. Grafana truncates the rendered message to 2,000 characters, even inside the embed. |
| **Avatar URL**                     | `avatar_url`            |                                                                                                                                                                                                                                                  | Image URL that overrides the webhook avatar for this notification. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                                                         |
| **Use Discord's Webhook Username** | `use_discord_username`  |                                                                                                                                                                                                                                                  | Enable this option to use the name you configured for the webhook in Discord. Otherwise, the sender is `Grafana`.                                                                                                                                                                    |
| **Show Message in Embed**          | `use_embed_description` |                                                                                                                                                                                                                                                  | Enable this option to move the message inside the embed. Mentions inside the embed don't trigger Discord notifications.                                                                                                                                                              |

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as [Prometheus Alertmanager v0.34.1](https://prometheus.io/docs/alerting/0.34/configuration/#discord_config) and [Grafana Mimir 3.2.7](https://grafana.com/docs/mimir/v3.2.x/references/architecture/components/alertmanager/), except as noted in [Limitations](#limitations).

### Integration fields

The following table lists the supported fields.
In v0, `content` appears above the embed and `message` appears inside it.

| Field               | Configuration name | Properties                                                                                                                | Description                                                                                                                                                                                                                                                                                  |
| ------------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Webhook URL**     | `webhook_url`      | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Discord webhook URL for the destination channel.                                                                                                                                                                                                                                             |
| **Content**         | `content`          |                                                                                                                           | Text above the embed. Put mentions here to notify users. Mentions in the embed don't notify users. Grafana truncates the rendered text to 2,000 characters. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |
| **Title**           | `title`            |                                                                                                                           | Embed title. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `discord.default.title` template. Grafana truncates the rendered title to 256 characters.                             |
| **Message Content** | `message`          |                                                                                                                           | Text inside the embed. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `discord.default.message` template. Grafana truncates the rendered text to 4,096 characters.                |
| **Username**        | `username`         |                                                                                                                           | Sender name to use instead of the name configured for the webhook in Discord.                                                                                                                                                                                                                |
| **Avatar URL**      | `avatar_url`       |                                                                                                                           | Image URL to use instead of the webhook avatar.                                                                                                                                                                                                                                              |
| **HTTP Config**     | `http_config`      |                                                                                                                           | HTTP client settings for authentication, proxies, and TLS. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client).                                                                                 |
| **Send resolved**   | `send_resolved`    |                                                                                                                           | Send notifications when alerts resolve. Defaults to `true`.                                                                                                                                                                                                                                  |

### Limitations

- **HTTP errors**: Grafana reports HTTP 401, 403, and 429 as `clientError`. Alertmanager v0.34.1 reports 401 and 403 as `authError` and 429 as `rateLimited`.
- **Tracing**: Grafana doesn't include Alertmanager v0.34.1's HTTP client spans in notification traces.

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Create a contact point

In Grafana Alerting, create a contact point for the Discord channel.

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration**, then select the **Contact points** tab.
1. Click **New contact point**.
1. Enter a contact point name.
1. From the **Integration** list, select **Discord**.
1. Paste the URL into **Webhook URL**.
1. Optional: Customize the [integration fields](#integration-fields) to change the message or sender.
1. If you use Grafana Alertmanager, click **Test**, then click **Send test notification**.
   Verify that the notification appears in the intended Discord channel.

1. Click **Save contact point**.

To start sending alert notifications to the contact point, refer to [Enable notifications for a contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#enable-notifications-for-a-contact-point).
