---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-jira/
description: Configure the Jira integration to receive notifications when your alerts are firing
keywords:
  - grafana
  - alerting
  - Jira
  - integration
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: Jira
title: Configure Jira for Alerting
weight: 121
---

# Configure Jira for Alerting

Use the Jira integration in a contact point to create issues in your Jira instance when alerts fire. The integration supports both Jira Cloud and Jira Server/Data Center installations.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

Choose either basic authentication or a personal access token for your Jira REST API requests.

### Before you begin

Before you begin, ensure you have the following:

- A Jira instance (Cloud, Server, or Data Center)
- API access credentials for Jira
- Appropriate permissions to create issues in your target Jira project

### Integration fields

The following table lists the Jira fields in the contact point editor and their configuration names.

| Field                                                  | Configuration name    | Properties                                                                                                                      | Description                                                                                                                                                                                                                            |
| ------------------------------------------------------ | --------------------- | ------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **API URL of Jira instance, including version of API** | `api_url`             | Required, [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields) | Jira REST API URL, including version `2` or `3`, for example, `https://example.atlassian.net/rest/api/3`.                                                                                                                              |
| **HTTP Basic Authentication - Username**               | `user`                | Required*, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields)      | Required only for basic authentication. For Jira Cloud, use your email address.                                                                                                                                                        |
| **HTTP Basic Authentication - Password**               | `password`            | Required*, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields)      | Required only for basic authentication. For Jira Cloud, use an [API token](https://id.atlassian.com/manage-profile/security/api-tokens).                                                                                               |
| **Authorization Header - Personal Access Token**       | `api_token`           | Required*, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields)      | Required only for bearer authentication.                                                                                                                                                                                               |
| **Project Key**                                        | `project`             | Required                                                                                                                        | Use a literal project key. Grafana renders [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/) when it creates an issue but not when it searches for existing issues.      |
| **Issue Type**                                         | `issue_type`          | Required                                                                                                                        | Issue type available in the project, for example, `Bug` or `Task`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                           |
| **Summary**                                            | `summary`             |                                                                                                                                 | Issue title, up to 255 characters. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                                           |
| **Description**                                        | `description`         |                                                                                                                                 | Issue description, up to 32,767 characters. For API v3, you can supply Atlassian Document Format JSON. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).       |
| **Labels**                                             | `labels`              |                                                                                                                                 | Labels to add to the issue. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                                                  |
| **Priority**                                           | `priority`            |                                                                                                                                 | Priority name defined in Jira, for example, `High`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                                                          |
| **Resolve Transition**                                 | `resolve_transition`  |                                                                                                                                 | Workflow transition to a status in the `Done` category when the alert resolves. Leave empty to keep the issue open.                                                                                                                    |
| **Reopen Transition**                                  | `reopen_transition`   |                                                                                                                                 | Workflow transition out of the `Done` category when an alert fires again.                                                                                                                                                              |
| **Reopen Duration**                                    | `reopen_duration`     |                                                                                                                                 | Limit the search for previously resolved issues when an alert resolves, for example, `30m`. When the alert fires again, Grafana doesn't apply this time limit.                                                                         |
| **"Won't fix" Transition**                             | `wont_fix_resolution` |                                                                                                                                 | Resolution to exclude when searching for issues to reopen.                                                                                                                                                                             |
| **Custom field ID for deduplication**                  | `dedup_key_field`     |                                                                                                                                 | Numeric ID of a text field for the deduplication key. Otherwise, Grafana adds the key to the issue labels.                                                                                                                             |
| **Custom Field Data**                                  | `fields`              |                                                                                                                                 | Additional fields by ID, for example, `customfield_12345`. Refer to [Custom field data](#custom-field-data). Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). |

### Custom field data

Use a Jira field ID such as `customfield_12345` for each custom field.
Grafana parses JSON objects and arrays when it loads the contact point. It renders templates in string values, including strings inside objects and arrays.
Grafana doesn't parse the rendered text as JSON. To send a structured value, define its structure before rendering.

For example, set a select-list field to `{"value":"{{ .CommonLabels.environment }}"}` if your alerts share an `environment` label.
The rendered value must match an option in Jira.

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as [Prometheus Alertmanager v0.34.1](https://prometheus.io/docs/alerting/0.34/configuration/#jira_config) and [Grafana Mimir 3.2.7](https://grafana.com/docs/mimir/v3.2.x/references/architecture/components/alertmanager/), except as noted in [Limitations](#limitations).

### Integration fields

The following table lists the supported fields.

| Field                    | Configuration name    | Properties | Description                                                                                                                                                                                                                                                                                                                                                          |
| ------------------------ | --------------------- | ---------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **API URL**              | `api_url`             | Required   | Jira REST API base URL, including the API version.                                                                                                                                                                                                                                                                                                                   |
| **API type**             | `api_type`            |            | Search API selection: `cloud`, `datacenter`, or `auto` (default). In `auto` mode, Grafana uses Cloud search for `atlassian.net` hosts.                                                                                                                                                                                                                               |
| **Project Key**          | `project`             | Required   | Key of the Jira project that receives issues. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                                                                                       |
| **Issue Type**           | `issue_type`          | Required   | Issue type available in the project. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                                                                                                |
| **Summary**              | `summary`             |            | Issue title. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `jira.default.summary` template. Set `enable_update` to `false` to preserve the title after creation. Refer to [Legacy Jira summary and description](#legacy-jira-summary-and-description).   |
| **Description**          | `description`         |            | Issue body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `jira.default.description` template. Set `enable_update` to `false` to preserve the body after creation. Refer to [Legacy Jira summary and description](#legacy-jira-summary-and-description). |
| **Labels**               | `labels`              |            | Labels to attach to the issue in addition to the alert group identifier. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                                                                                            |
| **Priority**             | `priority`            |            | Jira priority name. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `jira.default.priority` template.                                                                                                                                                      |
| **Reopen transition**    | `reopen_transition`   |            | Transition to reopen a resolved issue if the alert fires again.                                                                                                                                                                                                                                                                                                      |
| **Resolve transition**   | `resolve_transition`  |            | Transition to a status in the `Done` category when the alert resolves.                                                                                                                                                                                                                                                                                               |
| **Won't fix resolution** | `wont_fix_resolution` |            | Resolution that prevents Grafana from reopening an issue.                                                                                                                                                                                                                                                                                                            |
| **Reopen duration**      | `reopen_duration`     |            | Time after resolution during which Grafana can reopen an issue, for example, `24h`.                                                                                                                                                                                                                                                                                  |
| **Fields**               | `custom_fields`       |            | Additional Jira fields. String values can contain [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/), including inside arrays and objects.                                                                                                                                                       |
| **HTTP Config**          | `http_config`         |            | HTTP client settings for authentication, proxies, and TLS. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client).                                                                                                                                                         |
| **Send resolved**        | `send_resolved`       |            | Send notifications when alerts resolve. Defaults to `true`.                                                                                                                                                                                                                                                                                                          |

#### Legacy Jira summary and description

Use these fields inside `summary` or `description`. Each setting also accepts a template string. The `enable_update` setting applies only to these two fields.

| Field             | Configuration name | Properties | Description                                                                                                                                                    |
| ----------------- | ------------------ | ---------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Template**      | `template`         |            | Issue summary or description. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |
| **Enable update** | `enable_update`    |            | Update this field on an existing issue. Defaults to `true`.                                                                                                    |

### Limitations

- **Default values**: In the Grafana JSON settings, `null` preserves the default template for `summary` or `description`. Alertmanager clears the template instead.

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Create a contact point

To create a contact point with a Jira integration, complete the following steps:

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration**, then select the **Contact points** tab.
2. Click **New contact point**.
3. Enter a name for the contact point.
4. From the **Integration** list, select **Jira**.
5. Set up the required [settings](#integration-fields) for your Jira configuration.
6. Click **Save contact point**.

For more details on contact points, including how to test them and enable notifications, refer to [Configure contact points](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/).
