---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-opsgenie/
description: Configure the Opsgenie integration to receive notifications when your alerts are firing
keywords:
  - grafana
  - alerting
  - Opsgenie
  - integration
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: Opsgenie
title: Configure Opsgenie for Alerting
weight: 145
---

# Configure Opsgenie for Alerting

Use the Grafana Alerting - Opsgenie integration to receive alert notifications in your Opsgenie alert dashboard when your Grafana alert rules are triggered and resolved.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

Connect Grafana to the Opsgenie Alert API for your region.

### Before you begin

Create an API key to enable Grafana to send alert notifications to Opsgenie alert dashboard.

To create an API key in Opsgenie, complete the following steps.

1. Follow the steps in the [API integration guide](https://support.atlassian.com/opsgenie/docs/create-a-default-api-integration/).

   Make sure you turn on the integration.

1. Copy the API key.

### Integration fields

The following table lists the Opsgenie fields in the contact point editor and their configuration names.

| Field                         | Configuration name | Properties                                                                                                                      | Description                                                                                                                                                                                                                                                                                |
| ----------------------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **API Key**                   | `apiKey`           | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields)       | API key for the Opsgenie integration.                                                                                                                                                                                                                                                      |
| **Alert API URL**             | `apiUrl`           | Required, [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields) | Regional endpoint, including `/v2/alerts`. Grafana renders URL [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/) when it creates alerts but not when it closes them. Use a fixed URL to prevent close requests from failing. |
| **Message**                   | `message`          |                                                                                                                                 | Short alert message, up to 130 characters. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                                                                                       |
| **Description**               | `description`      |                                                                                                                                 | Detailed incident description. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                                                                                                   |
| **Auto close incidents**      | `autoClose`        |                                                                                                                                 | Close the Opsgenie alert when Grafana sends a resolved notification.                                                                                                                                                                                                                       |
| **Override priority**         | `overridePriority` |                                                                                                                                 | Set the alert priority from the `og_priority` label.                                                                                                                                                                                                                                       |
| **Send notification tags as** | `sendTagsAs`       |                                                                                                                                 | Send common labels as tags, extra properties, or both.                                                                                                                                                                                                                                     |
| **Responders**                | `responders`       |                                                                                                                                 | Teams or users to notify. A team-specific API key overrides this setting. Refer to [Grafana Opsgenie responders](#grafana-opsgenie-responders). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                  |

#### Grafana Opsgenie responders

Use one object per responder in `responders[]`. Identify the responder by ID, name, or username. For `teams`, specify a comma-separated list of team names in `name`, for example, `Platform,Operations`.

| Field        | Configuration name | Properties | Description                                                                                                                                                                                     |
| ------------ | ------------------ | ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Type**     | `type`             | Required   | Responder type: `team`, `teams`, `user`, `escalation`, or `schedule`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). |
| **Name**     | `name`             |            | Responder name. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                       |
| **ID**       | `id`               |            | Responder identifier. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                 |
| **Username** | `username`         |            | Username of the responder. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                            |

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as Prometheus Alertmanager v0.27 and [Grafana Mimir 3.0.x](https://grafana.com/docs/mimir/v3.0.x/references/architecture/components/alertmanager/). Grafana follows [Prometheus Alertmanager v0.34.1](https://prometheus.io/docs/alerting/0.34/configuration/#opsgenie_config) for responder validation.
For the versions that Grafana can import, refer to [Import Alertmanager configuration to Grafana-managed notifications](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/import-alertmanager-configuration/#limitations).

### Integration fields

The following table lists the supported fields.

| Field             | Configuration name | Properties                                                                                                                | Description                                                                                                                                                                                                              |
| ----------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **API key**       | `api_key`          | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | API key for the Opsgenie integration. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                   |
| **API URL**       | `api_url`          | Required                                                                                                                  | Regional API base URL, for example, `https://api.opsgenie.com/`. Omit `/v2/alerts`. Grafana appends this path to the base URL.                                                                                           |
| **Message**       | `message`          |                                                                                                                           | Short alert message. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `opsgenie.default.message` template.      |
| **Description**   | `description`      |                                                                                                                           | Incident description. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `opsgenie.default.description` template. |
| **Source**        | `source`           |                                                                                                                           | Origin of the alert. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `opsgenie.default.source` template.       |
| **Details**       | `details`          |                                                                                                                           | Additional key-value pairs. Values can contain [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                   |
| **Entity**        | `entity`           |                                                                                                                           | Affected resource, for example, a server. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                               |
| **Actions**       | `actions`          |                                                                                                                           | Comma-separated list of custom actions for the alert. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                   |
| **Tags**          | `tags`             |                                                                                                                           | Comma-separated list of alert tags. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                     |
| **Note**          | `note`             |                                                                                                                           | Note to add to the alert. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                               |
| **Priority**      | `priority`         |                                                                                                                           | Opsgenie priority from `P1` (highest) to `P5` (lowest). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                 |
| **Update Alerts** | `update_alerts`    |                                                                                                                           | Update the message and description of an existing alert.                                                                                                                                                                 |
| **Responders**    | `responders`       |                                                                                                                           | List of responders. Refer to [Legacy Opsgenie responders](#legacy-opsgenie-responders). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |
| **HTTP Config**   | `http_config`      |                                                                                                                           | HTTP client settings for authentication, proxies, and TLS. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client).             |
| **Send resolved** | `send_resolved`    |                                                                                                                           | Send notifications when alerts resolve. Defaults to `true`.                                                                                                                                                              |

#### Legacy Opsgenie responders

Use one object per responder in `responders[]`. Identify the responder by ID, name, or username. For `teams`, specify a comma-separated list of team names in `name`, for example, `Platform,Operations`.

| Field        | Configuration name | Properties | Description                                                                                                                                                                                            |
| ------------ | ------------------ | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **Type**     | `type`             | Required   | Responder type: `team`, `teams`, `user`, `escalation`, or `schedule`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |
| **ID**       | `id`               |            | Responder identifier. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                 |
| **Name**     | `name`             |            | Responder name. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                       |
| **Username** | `username`         |            | Username of the responder. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                            |

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Create a contact point

To create your Opsgenie integration in Grafana Alerting, complete the following steps.

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration**, then select the **Contact points** tab.
1. Click **New contact point**.
1. Enter a contact point name.
1. From the **Integration** list, select **Opsgenie**.
1. In the **API Key** field, paste in your API key.
1. In **Alert API URL**, enter the endpoint for your Opsgenie region, for example, `https://api.opsgenie.com/v2/alerts`.
1. Click **Test**, then click **Send test notification**. Verify that the notification reaches the intended destination.
1. Click **Save contact point**.

To start sending alert notifications to the contact point, refer to [Enable notifications for a contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#enable-notifications-for-a-contact-point).
