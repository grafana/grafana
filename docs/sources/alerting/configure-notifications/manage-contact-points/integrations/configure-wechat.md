---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-wechat/
description: Review the settings of an imported WeChat receiver and learn how to replace it with WeCom.
keywords:
  - grafana
  - alerting
  - Legacy WeChat
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: Legacy WeChat
title: Configure Legacy WeChat for Alerting
weight: 167
---

# Configure Legacy WeChat for Alerting

Review the settings of an imported WeChat receiver and learn how to replace it with WeCom.

Grafana uses the Legacy WeChat integration (v0) for WeChat receivers that you import from Alertmanager.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Legacy WeChat integration (v0)

The Legacy integration follows the same configuration and notification behavior as [Prometheus Alertmanager v0.34.1](https://prometheus.io/docs/alerting/0.34/configuration/#wechat_config) and [Grafana Mimir 3.2.7](https://grafana.com/docs/mimir/v3.2.x/references/architecture/components/alertmanager/), except as noted in [Limitations](#limitations).

### Integration fields

The following table lists the supported fields. Use the user, department, or tag identifiers from the organization that owns the application. A group robot webhook URL can't replace the application credentials.

| Field             | Configuration name | Properties                                                                                                                | Description                                                                                                                                                                                                     |
| ----------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **API URL**       | `api_url`          | Required                                                                                                                  | Base URL for the WeChat API.                                                                                                                                                                                    |
| **API Secret**    | `api_secret`       | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Application secret used to obtain an access token. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                             |
| **Corp ID**       | `corp_id`          | Required                                                                                                                  | Organization identifier. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                       |
| **Message**       | `message`          |                                                                                                                           | Notification body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `wechat.default.message` template. |
| **Message type**  | `message_type`     |                                                                                                                           | Message format: `text` (default) or `markdown`.                                                                                                                                                                 |
| **Agent ID**      | `agent_id`         |                                                                                                                           | ID of the application that sends notifications. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                |
| **To User**       | `to_user`          |                                                                                                                           | User IDs that receive the message. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                             |
| **To Party**      | `to_party`         |                                                                                                                           | Department IDs that receive the message. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                       |
| **To Tag**        | `to_tag`           |                                                                                                                           | Tag IDs that identify recipient groups. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                        |
| **HTTP Config**   | `http_config`      |                                                                                                                           | HTTP client settings for authentication, proxies, and TLS. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client).    |
| **Send resolved** | `send_resolved`    |                                                                                                                           | Send notifications when alerts resolve. Defaults to `false`.                                                                                                                                                    |

### Limitations

- **HTTP errors**: Grafana reports HTTP 401, 403, and 429 as `clientError`. Alertmanager v0.34.1 reports 401 and 403 as `authError` and 429 as `rateLimited`.
- **Tracing**: Grafana doesn't include Alertmanager v0.34.1's HTTP client spans in notification traces.

### Replace WeChat with WeCom

Grafana doesn't support automatic migration from WeChat, but you can [create a WeCom contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/integrations/configure-wecom/#create-a-contact-point) manually if it meets your routing requirements.
