---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-email/
description: Configure email integration to send email notifications when your alerts are firing
keywords:
  - grafana
  - alerting
  - email
  - integration
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: Email
title: Configure email for alert notifications
weight: 110
---

# Configure email for alert notifications

Use the email integration to send alert notifications to one or more addresses.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

Grafana sends email through the SMTP server configured for your Grafana instance.

You can customize the [subject and main section of the email body](#optional-settings-using-templates). By default, the subject and body are generated from the alert data included in the notification.

### Before you begin

In Grafana OSS, you must [configure SMTP settings](/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/configure-smtp/) before you can enable email notifications.

In Grafana Cloud, SMTP configuration is not required. To send email through your own SMTP server, refer to [Configure SMTP settings in Grafana Cloud](/docs/grafana-cloud/security-and-account-management/configure-smtp-settings/).

### Integration fields

The following table lists the email fields in the contact point editor and their configuration names.

| Field            | Configuration name | Properties | Description                                                                                                                                                                                              |
| ---------------- | ------------------ | ---------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Single email** | `singleEmail`      |            | Send one email to all recipients instead of a separate email to each address.                                                                                                                            |
| **Addresses**    | `addresses`        | Required   | Recipient addresses. Separate addresses with commas, semicolons, or line breaks. Addresses are case-sensitive.                                                                                           |
| **Message**      | `message`          |            | Main section of the email body. A custom message replaces the default message. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). |
| **Subject**      | `subject`          |            | Subject line. A custom subject replaces the default subject. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                   |

#### Optional settings

Enable **Single email** to send one message to all recipients. Select **Disable resolved message** to send only firing notifications.

#### Optional settings using templates

Use **Subject** and **Message** to customize email notifications.

{{<admonition type="note">}}
You can customize the email subject and main section of the email body, but you can't edit HTML or CSS for visual changes.

In Grafana OSS and Enterprise, you can edit the full email template. However, this is not officially supported because it's an internal API that may change without prior notice.
{{</admonition>}}

{{< figure src="/media/docs/alerting/custom-email-message5.png" caption="Email notification with custom message." max-width="750px" >}}

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as [Prometheus Alertmanager v0.34.1](https://prometheus.io/docs/alerting/0.34/configuration/#email_config) and [Grafana Mimir 3.2.7](https://grafana.com/docs/mimir/v3.2.x/references/architecture/components/alertmanager/).
For the versions that Grafana can import, refer to [Import Alertmanager configuration to Grafana-managed notifications](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/import-alertmanager-configuration/#limitations).

### Integration fields

The following table lists the supported fields. The Legacy integration uses its own SMTP server, sender address, and credentials. It doesn't use the `[smtp]` settings in `grafana.ini`.

| Field                  | Configuration name   | Properties                                                                                                      | Description                                                                                                                                                                                                                         |
| ---------------------- | -------------------- | --------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **To**                 | `to`                 | Required                                                                                                        | Recipient addresses, separated by commas. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                          |
| **From**               | `from`               | Required                                                                                                        | Exactly one sender address. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                        |
| **SMTP host**          | `smarthost`          | Required                                                                                                        | SMTP server and port, for example, `smtp.example.com:587`.                                                                                                                                                                          |
| **Hello**              | `hello`              |                                                                                                                 | Hostname to send in the SMTP greeting.                                                                                                                                                                                              |
| **Username**           | `auth_username`      |                                                                                                                 | Username for SMTP authentication.                                                                                                                                                                                                   |
| **Password**           | `auth_password`      | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Password for SMTP authentication.                                                                                                                                                                                                   |
| **Secret**             | `auth_secret`        | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Shared secret for CRAM-MD5 authentication.                                                                                                                                                                                          |
| **Identity**           | `auth_identity`      |                                                                                                                 | Identity for PLAIN authentication.                                                                                                                                                                                                  |
| **Require TLS**        | `require_tls`        |                                                                                                                 | Require STARTTLS when the connection doesn't use implicit TLS.                                                                                                                                                                      |
| **Force implicit TLS** | `force_implicit_tls` |                                                                                                                 | **Auto** (`auto`, default) uses implicit TLS only on port 465. **On** (`on`) always uses implicit TLS. **Off** (`off`) never uses it.                                                                                               |
| **Email HTML body**    | `html`               |                                                                                                                 | HTML body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `email.default.html` template.                                 |
| **Email text body**    | `text`               |                                                                                                                 | Plain-text body. Supply both `text` and `html` for a multipart message. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                            |
| **Headers**            | `headers`            |                                                                                                                 | Additional email headers. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value for `Subject` is the `email.default.subject` template. |
| **TLS config**         | `tls_config`         |                                                                                                                 | TLS settings for the SMTP connection, such as the server name and allowed TLS versions. Refer to [TLS](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#tls).           |
| **Send resolved**      | `send_resolved`      |                                                                                                                 | Send notifications when alerts resolve. Defaults to `false`.                                                                                                                                                                        |
| **Email threading**    | `threading`          |                                                                                                                 | When you enable threading, set `threading.thread_by_date` to `none` or `daily`.                                                                                                                                                     |

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Create a contact point

To create a contact point with an email integration, complete the following steps.

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration**, then select the **Contact points** tab.
1. Click **New contact point**.
1. Enter a name for the contact point.
1. From the **Integration** list, select **Email**.
1. Set up the required [settings](#integration-fields) for your Email configuration.
1. Click **Save contact point**.

For more details on contact points, including how to test them and enable notifications, refer to [Configure contact points](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/).
