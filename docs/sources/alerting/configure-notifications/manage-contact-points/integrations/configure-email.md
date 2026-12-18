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

Grafana bases the Legacy email integration on Prometheus Alertmanager v0.34.1.
For the versions that Grafana can import, refer to [Import Alertmanager configuration to Grafana-managed notifications](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/import-alertmanager-configuration/#limitations).

### Integration fields

The following table lists the supported fields. The Legacy integration uses its own SMTP server, sender address, and credentials. It doesn't use the `[smtp]` settings in `grafana.ini`.

| Field                  | Configuration name   | Properties                                                                                                      | Description                                                                                                                                                                                                                         |
| ---------------------- | -------------------- | --------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **To**                 | `to`                 | Required                                                                                                        | Recipient addresses, separated by commas. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                          |
| **From**               | `from`               | Required                                                                                                        | Sender address. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                                                    |
| **SMTP host**          | `smarthost`          | Required                                                                                                        | SMTP server and port, for example, `smtp.example.com:587`.                                                                                                                                                                          |
| **Hello**              | `hello`              |                                                                                                                 | Hostname to send in the SMTP greeting.                                                                                                                                                                                              |
| **Username**           | `auth_username`      |                                                                                                                 | Username for SMTP authentication.                                                                                                                                                                                                   |
| **Password**           | `auth_password`      | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Password for SMTP authentication.                                                                                                                                                                                                   |
| **Secret**             | `auth_secret`        | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Shared secret for CRAM-MD5 authentication.                                                                                                                                                                                          |
| **Identity**           | `auth_identity`      |                                                                                                                 | Identity for PLAIN authentication.                                                                                                                                                                                                  |
| **Require TLS**        | `require_tls`        |                                                                                                                 | Require STARTTLS when the connection doesn't start with TLS.                                                                                                                                                                        |
| **Force implicit TLS** | `force_implicit_tls` |                                                                                                                 | Choose **Auto** (default), **On**, or **Off**. Refer to [Email connection modes](#email-connection-modes).                                                                                                                          |
| **Email HTML body**    | `html`               |                                                                                                                 | HTML body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `email.default.html` template.                                 |
| **Email text body**    | `text`               |                                                                                                                 | Plain-text body. Supply both `text` and `html` for a multipart message. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                            |
| **Headers**            | `headers`            |                                                                                                                 | Additional email headers. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value for `Subject` is the `email.default.subject` template. |
| **TLS config**         | `tls_config`         |                                                                                                                 | TLS settings for the SMTP connection, such as the server name and allowed TLS versions. Refer to [TLS](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#tls).           |
| **Send resolved**      | `send_resolved`      |                                                                                                                 | Send notifications when alerts resolve. Defaults to `false`.                                                                                                                                                                        |
| **Email threading**    | `threading`          |                                                                                                                 | Optionally group notifications in email threads. Refer to [Email threading](#email-threading).                                                                                                                                      |

Use exactly one sender address in **From**. Grafana checks sender and recipient addresses after it renders their templates when sending a notification.

### Email connection modes

Implicit TLS encrypts the connection from the start. In the contact point editor, **Force implicit TLS** accepts these options:

- **Auto** (`auto`): Use implicit TLS only on port 465. This is the default when you don't select a mode.
- **On** (`on`): Use implicit TLS on any port, regardless of **Require TLS**.
- **Off** (`off`): Don't use implicit TLS, even on port 465.

When Grafana doesn't use implicit TLS, enable **Require TLS** to upgrade the connection with STARTTLS. If you require STARTTLS and the server doesn't advertise it, the notification fails. In direct Grafana settings, leaving `require_tls` unset doesn't require STARTTLS. Imported YAML uses the defaults described in [Email settings in imported Alertmanager configurations](#email-settings-in-imported-alertmanager-configurations).

### Email delivery errors

If the SMTP server rejects the completed message, Grafana reports a delivery failure and includes the SMTP status code when available. It omits the server's reply text for this error. If Grafana can't select an authentication mechanism and recognizes at least one of the advertised mechanisms, the error doesn't list the names of unrecognized mechanisms.

### Email threading

Threading is off by default. To use it, select **Enable threading** (`threading.enabled`) and choose a **Thread by date** (`threading.thread_by_date`) option:

- **No date grouping** (`none`): Use one thread per alert group.
- **Daily** (`daily`): Use one thread per alert group per calendar day, based on the Grafana server's local date.

Grafana adds `References` and `In-Reply-To` headers so email clients that support threading can group the messages. You can't set either header in **Headers** when threading is enabled. Header names are case-insensitive.

### Email settings in imported Alertmanager configurations

In Alertmanager YAML, `force_implicit_tls` is a boolean, not a Grafana mode string. A receiver value of `true` maps to **On**, and `false` maps to **Off**. If you omit the value or set it to `null`, the receiver inherits `global.smtp_force_implicit_tls`. If neither specifies a value, Grafana uses **Auto**.

An omitted or `null` receiver `tls_config` inherits `global.smtp_tls_config`. An explicit `tls_config: {}` overrides the global TLS settings rather than merging with them. If the receiver omits `require_tls`, it inherits `global.smtp_require_tls`, which defaults to `true`. The receiver can also inherit its sender address and SMTP host from `global.smtp_from` and `global.smtp_smarthost`.

Grafana supports inline SMTP passwords, authentication secrets, and TLS material. It rejects imports that use effective `auth_password_file` or `auth_secret_file` settings, including values inherited from global settings. Use inline `auth_password` or `auth_secret` instead. For TLS, use inline `ca`, `cert`, and `key` rather than the unsupported `ca_file`, `cert_file`, and `key_file` fields.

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
