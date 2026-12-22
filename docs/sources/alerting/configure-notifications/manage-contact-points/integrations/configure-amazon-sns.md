---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/integrations/configure-amazon-sns/
description: Configure the Grafana Alerting - Amazon SNS integration to receive alert notifications when your alerts are firing.
keywords:
  - grafana
  - alerting
  - Amazon SNS
  - integration
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: Amazon SNS
title: Configure Amazon SNS for Alerting
weight: 102
---

# Configure Amazon SNS for Alerting

Use Amazon Simple Notification Service (SNS) to send alerts to topic subscribers, a phone number, or a mobile application.

This integration has two versions.
Use the Grafana integration (v1) for new contact points.
Grafana uses the [Legacy integration (v0)](#legacy-integration-v0) for receivers that you import from Alertmanager.
The contact point editor marks it with a **Legacy** badge.
A receiver is the Alertmanager equivalent of a contact point.

For more information about integration versions, refer to [Supported contact point integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#supported-contact-point-integrations).

## Grafana integration (v1)

Choose a destination and configure AWS credentials that allow Grafana to publish to it.

### Before you begin

Before you begin, ensure you have the following:

- **Destination**: Obtain the topic ARN, phone number, or mobile endpoint ARN.
- **Permissions**: Use an AWS Identity and Access Management (IAM) user or role that can publish to the destination.

For a minimal setup, refer to [Example using an access key](#example-using-an-access-key).

### Integration fields

Choose one destination: a topic ARN, a phone number, or a target ARN.

Grafana validates topic and target ARNs before it renders templates. The template itself must have a valid ARN format.

| Field                      | Configuration name | Properties | Description                                                                                                                                                                                                 |
| -------------------------- | ------------------ | ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **The Amazon SNS API URL** | `api_url`          |            | Use a literal URL for the SNS endpoint, for example, `https://sns.us-east-2.amazonaws.com`. By default, the AWS SDK selects the endpoint.                                                                   |
| **SigV4 Authentication**   | `sigv4`            |            | AWS Signature Version 4 settings. Refer to [SigV4 credentials](#sigv4-credentials).                                                                                                                         |
| **SNS topic ARN**          | `topic_arn`        |            | ARN of the SNS topic that distributes notifications to subscribers. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).               |
| **Phone number**           | `phone_number`     |            | SMS destination in E.164 format, for example, `+12025550123`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                     |
| **Target ARN**             | `target_arn`       |            | ARN of a mobile platform endpoint for push notifications. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                         |
| **Subject**                | `subject`          |            | Subject for email subscribers. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.title` template. |
| **Message**                | `message`          |            | Notification body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/). The default value is the `default.message` template.           |
| **Attributes**             | `attributes`       |            | Additional SNS message attributes. Both names and values support [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/reference/).                           |

#### SigV4 credentials

Use these fields inside `sigv4`.

| Field          | Configuration name | Properties                                                                                                      | Description                                       |
| -------------- | ------------------ | --------------------------------------------------------------------------------------------------------------- | ------------------------------------------------- |
| **Region**     | `region`           |                                                                                                                 | AWS region for the SNS request.                   |
| **Access Key** | `access_key`       | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | AWS access key ID. Supply both keys or omit both. |
| **Secret Key** | `secret_key`       | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Secret access key that matches the access key ID. |
| **Profile**    | `profile`          |                                                                                                                 | Named AWS credentials profile.                    |
| **Role ARN**   | `role_arn`         |                                                                                                                 | Amazon Resource Name of the IAM role to assume.   |

Omit both keys to use the default AWS credential chain.

For FIFO topics, set the notification group interval above five minutes to avoid the default SNS deduplication window.

## Legacy integration (v0)

The Legacy integration follows the same configuration and notification behavior as Prometheus Alertmanager v0.27 and [Grafana Mimir 3.0.x](https://grafana.com/docs/mimir/v3.0.x/references/architecture/components/alertmanager/).
For the versions that Grafana can import, refer to [Import Alertmanager configuration to Grafana-managed notifications](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/import-alertmanager-configuration/#limitations).

### Integration fields

The following table lists the supported fields.
Choose one destination: a topic ARN, a phone number, or a target ARN.

| Field                    | Configuration name | Properties | Description                                                                                                                                                                                                                                      |
| ------------------------ | ------------------ | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **API URL**              | `api_url`          |            | SNS endpoint, for example, `https://sns.us-east-2.amazonaws.com`. By default, the AWS SDK selects the endpoint. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). |
| **SigV4 authentication** | `sigv4`            |            | AWS Signature Version 4 settings. Refer to [Legacy SNS signature](#legacy-sns-signature).                                                                                                                                                        |
| **SNS topic ARN**        | `topic_arn`        |            | ARN of the SNS topic that distributes notifications to subscribers. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                             |
| **Phone number**         | `phone_number`     |            | SMS destination in E.164 format, for example, `+12025550123`. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                   |
| **Target ARN**           | `target_arn`       |            | ARN of a mobile platform endpoint for push notifications. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                       |
| **Subject**              | `subject`          |            | Subject for email subscribers. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `sns.default.subject` template.                         |
| **Message**              | `message`          |            | Notification body. Supports [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/). The default value is the `sns.default.message` template.                                     |
| **Attributes**           | `attributes`       |            | Additional SNS message attributes. Both names and values support [templates](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/template-notifications/legacy-reference/).                                                         |
| **HTTP Config**          | `http_config`      |            | HTTP client settings for authentication, proxies, and TLS. Refer to [HTTP client](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/#http-client).                                     |
| **Send resolved**        | `send_resolved`    |            | Send notifications when alerts resolve. Defaults to `true`.                                                                                                                                                                                      |

#### Legacy SNS signature

Use these fields inside `sigv4`.

| Field          | Configuration name | Properties                                                                                                      | Description                                       |
| -------------- | ------------------ | --------------------------------------------------------------------------------------------------------------- | ------------------------------------------------- |
| **Region**     | `region`           |                                                                                                                 | AWS region for the SNS request.                   |
| **Access key** | `access_key`       |                                                                                                                 | AWS access key ID. Supply both keys or omit both. |
| **Secret key** | `secret_key`       | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Secret access key that matches the access key ID. |
| **Profile**    | `profile`          |                                                                                                                 | Named AWS credentials profile.                    |
| **Role ARN**   | `role_arn`         |                                                                                                                 | Amazon Resource Name of the IAM role to assume.   |

### Migrate from v0 to v1

Grafana doesn't support automatic migration, so we recommend that you [re-create the integration manually](#create-a-contact-point) using Grafana (v1).

## Example using an access key

This example uses an IAM access key to publish notifications to an SNS topic. If you already have a destination and credentials, skip to [Create a contact point](#create-a-contact-point).

### Create an SNS topic and email subscription

1. **Navigate to SNS in AWS Console**:
   - Go to the [Amazon SNS Console](https://console.aws.amazon.com/sns/v3/home).

2. **Create a new topic**:
   - On the **Topics** page, choose **"Create topic"**.
   - Select **"Standard"** as the type.
   - Enter a **Name** for your topic, e.g., `My-Topic`.
   - **Encryption**: Leave disabled for this minimal setup.
   - Click **"Create topic"**.

3. (Optional) **Add an email subscriber to help test**:
   - Within your newly created topic, click on **"Create subscription"**.
   - **Protocol**: Choose `Email`.
   - **Endpoint**: Enter your email address to receive test notifications.
   - Click **"Create subscription"**.
   - **Confirm Subscription**: Check your email and confirm the subscription by clicking the provided link.

### Create an IAM policy, user, and access key

1. **Navigate to IAM in AWS Console**:
   - Go to the [IAM Console](https://console.aws.amazon.com/iam/home).

2. **Create a new policy**:
   - On the **Policies** page, choose **"Create policy"**.
   - Switch to the **"JSON"** tab and paste the following policy, replacing `Resource` with your SNS topic ARN:

     ```json
     {
       "Version": "2012-10-17",
       "Statement": [
         {
           "Effect": "Allow",
           "Action": ["sns:Publish", "sns:GetTopicAttributes"],
           "Resource": "arn:aws:sns:<region>:<account_id>:<topic_name>"
         }
       ]
     }
     ```

   - Click **"Next"**, name it (e.g., `SNSPublishPolicy`), and click **"Create policy"**.

3. **Create a new IAM user and assign the policy**
   - In the IAM Console, on the **Users** page, choose **"Create user"**.
   - Enter a **User name**, e.g., `alerting-sns-user`.
   - Click **"Next"**.
   - In **Set permissions**, select **"Attach policies directly"**.
   - Search for the policy you created earlier (`SNSPublishPolicy`) and select it.
   - Click **"Next"** , and click **"Create user"**.

4. **Create an Access Key**:
   - Within your newly created user, click on **"Create access key"**.
   - Select an appropriate use-case, e.g., `Application running outside AWS`.
   - Click **"Next"** , and click **"Create access key"**.
   - **Save Credentials**: Note the **Access key ID** and **Secret access key** that are required in the next step.

## Create a contact point

1. Navigate to **Alerts & IRM** > **Alerting** > **Notification configuration**, then select the **Contact points** tab.
1. Click **New contact point**.
1. Enter a name for the contact point.
1. From the **Integration** list, select **AWS SNS**.
1. Configure the [integration fields](#integration-fields) for your destination. For the access key example, use these settings:
   - **SNS topic ARN**: Enter the ARN of the topic you created.
   - **SigV4 Authentication**: Enter the topic's AWS region in **Region**, the access key ID in **Access Key**, and the secret access key in **Secret Key**.
   - **The Amazon SNS API URL**: Leave this field empty to use the default endpoint, or enter `https://sns.<REGION>.amazonaws.com` for your region.
1. [Test the contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#test-a-contact-point). If you added an email subscription, check your inbox for the test notification.
1. Click **Save contact point**.

To start sending alerts, [enable notifications for the contact point](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#enable-notifications-for-a-contact-point).

### Additional resources

For more information about subscriptions and permissions, refer to these resources:

- [Configure contact points](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/)
- [Amazon SNS Documentation](https://docs.aws.amazon.com/sns/index.html)
- [Amazon IAM Documentation](https://docs.aws.amazon.com/iam/index.html)
