---
aliases:
  - ../manage-notifications/template-notifications/ # /docs/grafana/<GRAFANA_VERSION>/alerting/manage-notifications/template-notifications/
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/template-notifications/
description: Customize your notifications using notification templates
keywords:
  - grafana
  - alerting
  - notifications
  - templates
labels:
  products:
    - cloud
    - enterprise
    - oss
title: Template notifications
weight: 450
---

# Template notifications

You can use notification templates to change the title, message, and format of notifications.

Legacy templates come from an imported or auto-synced Alertmanager configuration. They show a **Legacy** badge and remain supported. Templates without the badge are Grafana templates. For more information, refer to [Import Alertmanager configuration to Grafana-managed notifications](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/import-alertmanager-configuration/).

Grafana integrations provide `default.title` for notification titles and `default.message` for notification messages. Both defaults display common alert details. Legacy integrations use Alertmanager defaults instead.

You can also create a notification template to customize the content and format of your notification messages. For example:

- Personalize the subject of an email or the title of a message.
- Modify text within notifications, like selecting or omitting certain labels, annotations, and links.
- Format text with bold and italic styles, and add or remove line breaks.

Notification templates have these limits:

- **Appearance:** You can't change an email layout with HTML or CSS, add custom blocks in Slack, or add Adaptive Cards in Microsoft Teams.
- **Data and delivery:** You can't change the data that a template receives. A template can't change webhook headers or adjust the number, size, or placement of images.

Here's an [example](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/examples/) that displays the summary and description annotations for each alert in the notification:

```go
{{ define "custom.alerts" -}}
{{ len .Alerts }} alert(s)
{{ range .Alerts -}}
  {{ template "alert.summary_and_description" . -}}
{{ end -}}
{{ end -}}
{{ define "alert.summary_and_description" }}
  Summary: {{.Annotations.summary}}
  Status: {{ .Status }}
  Description: {{.Annotations.description}}
{{ end -}}
```

The notification message would look like this:

```
2 alert(s)

  Summary: The database server db1 has exceeded 75% of available disk space.
  Status: firing
  Description: This alert fires when a database server is at risk of running out of disk space. You should take measures to increase the maximum available disk space as soon as possible to avoid possible corruption.

  Summary: The web server web1 has been responding to 5% of HTTP requests with 5xx errors for the last 5 minutes.
  Status: resolved
  Description: This alert fires when a web server responds with more 5xx errors than expected. This could be an issue with the web server or a backend service.
```

{{< admonition type="note" >}}
Information you add to a notification template appears only in the notification message.

[Use annotations or labels](/docs/grafana/<GRAFANA_VERSION>/alerting/alerting-rules/templates/) to add information directly to the alert, ensuring it's also visible in the alert state and alert history within Grafana. You can then print the new alert annotation or label in notification templates.
{{< /admonition >}}

## Select a notification template for a contact point

Set the template in the settings of each integration that sends the notification. You can reuse a template across contact points if their integrations use the same [template kind](#template-kinds) and supply the data it expects.

{{< figure src="/media/docs/alerting/how-notification-templates-works.png" max-width="1200px" caption="A flow of the alert notification process, from querying the alert rule to sending the alert notification message." >}}

## Template kinds

Grafana Alertmanager supports two kinds of notification template groups: **Grafana** (`grafana` in the API) and **Legacy** (`mimir` in the API). The Legacy kind preserves Mimir Alertmanager template behavior for compatible integrations.

Each kind has its own namespace for named template definitions. The namespaces don't intersect. A Grafana integration (`v1`) can call only Grafana templates. A Legacy integration (`v0mimir1` or `v0mimir2`) can call only Legacy templates. If both kinds define `team.message`, each integration uses the definition from its own namespace. The integration version determines which namespace to use, not where the alert rule runs.

Both kinds use Go templates and share standard Alertmanager data. Grafana integrations supply extra fields such as dashboard links and evaluation values. For the data, defaults, and functions for each kind, refer to the [Grafana template reference](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/) or the [Legacy template reference](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). For supported Mimir versions, refer to [Mimir compatibility](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/#mimir-compatibility).

{{< admonition type="note" >}}
You can't change the kind of an existing template group. To use a Legacy template with a Grafana integration, manually re-create the template in a Grafana template group.
{{< /admonition >}}

## Grafana Cloud AI-generated templates

In Grafana Cloud, you can use the built-in AI tool to generate templates in the [alerting template language](/docs/grafana-cloud/alerting-and-irm/alerting/configure-notifications/template-notifications/language/).

To generate a template:

1. Go to **Alerting** > **Contact points**.
1. Select the **Notification templates** tab.
1. Click **+ New notification template**.
1. Name your template.
1. In the **Template group** section, click **Generate with AI**.
1. Enter a prompt, or select and edit an example prompt.
1. Click **Save**.

## More information

For further details on how to write notification templates, refer to:

- [Select, create, and preview a notification template](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/manage-notification-templates/)
- [Grafana notification template reference](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/)
- [Legacy notification template reference](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/)
- [Notification template examples](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/examples/)

{{< admonition type="tip" >}}
For a practical example of templating, refer to the [Getting Started with Templating tutorial](https://grafana.com/tutorials/alerting-get-started-pt4/).
{{< /admonition  >}}
