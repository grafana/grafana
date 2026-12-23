---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-wecom/
description: Send alert notifications to a WeCom group chat or to specific users.
keywords:
  - grafana
  - alerting
  - WeCom
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: WeCom
title: Configure WeCom for Alerting
weight: 168
---

# Configure WeCom for Alerting

Send alert notifications to a WeCom group chat or to specific users.
For imported `wechat_configs` receivers, refer to [Configure Legacy WeChat for Alerting](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/integrations/configure-wechat/).

## Grafana integration (v1)

Choose a group robot webhook to notify a group chat or an application to notify specific users.

### Integration fields

The following table lists the WeCom fields in the contact point editor and their configuration names.

| Field            | Configuration name | Properties                                                                                                                                                                                                                                        | Description                                                                                                                                                                                       |
| ---------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Webhook URL**  | `url`              | Required*, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields), [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields) | Required only for a group robot. Leave this field empty to send through an application instead.                                                                                                   |
| **Agent ID**     | `agent_id`         | Required*                                                                                                                                                                                                                                         | Required only for an application. ID of the WeCom application that sends notifications.                                                                                                           |
| **Corp ID**      | `corp_id`          | Required*                                                                                                                                                                                                                                         | Required only for an application. Organization ID in WeCom.                                                                                                                                       |
| **Secret**       | `secret`           | Required*, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields)                                                                                                                        | Required only for an application. Application secret used to obtain an access token.                                                                                                              |
| **Message Type** | `msgtype`          |                                                                                                                                                                                                                                                   | Message format: `markdown` (default) or `text`.                                                                                                                                                   |
| **Message**      | `message`          |                                                                                                                                                                                                                                                   | Notification body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.message` template. |
| **Title**        | `title`            |                                                                                                                                                                                                                                                   | Notification title. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.title` template.  |
| **To User**      | `touser`           |                                                                                                                                                                                                                                                   | User IDs for application messages. Defaults to `@all`, which targets all users in the application's scope.                                                                                        |
| **Endpoint URL** | `endpointUrl`      | [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields)                                                                                                                             | Base URL for the WeCom API.                                                                                                                                                                       |

## Create a contact point

In Grafana Alerting, configure the destination for WeCom notifications.

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration** and select **Contact points**.
1. Click **New contact point**.
1. Enter a contact point name.
1. From the **Integration** list, select **WeCom**.
1. For a group robot, enter the **Webhook URL**. For an application, leave the URL empty and enter **Agent ID**, **Corp ID**, and **Secret**. Set **To User** before testing to avoid notifying everyone.
1. Review the [integration fields](#integration-fields) before you send a test notification.
1. If you use Grafana Alertmanager, click **Test**, then click **Send test notification**. Verify that the intended recipient receives the notification.
1. Click **Save contact point**.

To start sending alert notifications to the contact point, refer to [Enable notifications for a contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#enable-notifications-for-a-contact-point).
