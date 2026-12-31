---
description: Configure Grafana to send emails through your own SMTP server.
keywords:
  - grafana
  - smtp
  - email
  - configuration
labels:
  products:
    - enterprise
    - oss
menuTitle: Configure SMTP
title: Configure SMTP settings
weight: 1100
---

# Configure SMTP settings

Configure an SMTP server so Grafana can send emails, such as alert notifications, user invites, and password resets. In Grafana Enterprise, SMTP is also required for sending reports.

## Before you begin

- Get the host, port, and credentials for your SMTP server.
- Make sure you can edit the Grafana [configuration file](/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/). The file is typically named `grafana.ini` or `custom.ini` and located in the `conf` directory of your Grafana installation.

## Configure SMTP

1. Open the Grafana configuration file.
1. In the `[smtp]` section, set `enabled` to `true` and configure the other [SMTP settings](#smtp-settings) for your server. For example:

   ```ini
   [smtp]
   enabled = true
   host = smtp.example.com:587
   user = grafana@example.com
   password = """your-password"""
   from_address = grafana@example.com
   from_name = Grafana
   ```

   {{< admonition type="tip" >}}
   To keep the password out of the configuration file, set it with the `GF_SMTP_PASSWORD` environment variable, or use [variable expansion](/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#variable-expansion) to read it from an environment variable (`$__env{SMTP_PASSWORD}`) or a file (`$__file{/etc/secrets/smtp_password}`). For more information, refer to [Override configuration with environment variables](/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#override-configuration-with-environment-variables).
   {{< /admonition >}}

1. Save your changes and restart Grafana.
1. Send a test email. For example, create an [email contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/integrations/configure-email/) and click **Test**.

## SMTP settings

| Option            | Description                                                                                                                                                         | Default                   |
| ----------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------- |
| `enabled`         | Turns email sending on or off.                                                                                                                                      | `false`                   |
| `host`            | The address of your SMTP server in the format `hostname:port`. Use port 465 for implicit TLS.                                                                       | `localhost:25`            |
| `user`            | The username used to authenticate with your SMTP server.                                                                                                            | Empty                     |
| `password`        | The password used to authenticate with your SMTP server. If the password contains `#` or `;`, wrap it in triple quotes. For example, `"""#password;"""`.            | Empty                     |
| `from_address`    | The email address that appears as the sender.                                                                                                                       | `admin@grafana.localhost` |
| `from_name`       | The name that appears as the sender.                                                                                                                                | `Grafana`                 |
| `startTLS_policy` | The STARTTLS behavior: `OpportunisticStartTLS`, `MandatoryStartTLS`, `NoStartTLS`, or empty.                                                                        | Empty                     |
| `skip_verify`     | Set to `true` to skip verification of the SMTP server's TLS certificate. Use this only for testing, because it exposes the connection to man-in-the-middle attacks. | `false`                   |

For the full list of options, including client certificates, the EHLO identity, trace propagation, and custom headers, refer to [SMTP configuration options](/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#smtp).

To customize the emails Grafana sends, such as enabling a welcome email on sign-up or changing the email templates and content types, use the `[emails]` section. For details, refer to [Emails configuration options](/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#emails).
