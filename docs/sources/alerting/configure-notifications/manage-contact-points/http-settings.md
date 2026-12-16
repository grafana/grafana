---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/http-settings/
description: Configure authentication, TLS, and proxies for HTTP requests from Grafana (v1) integrations.
keywords:
  - grafana
  - alerting
  - contact points
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: HTTP settings (v1)
title: HTTP settings for Grafana (v1) integrations
weight: 180
---

# HTTP settings for Grafana (v1) integrations

Use HTTP settings to authenticate requests, verify server certificates, and route token requests through a proxy.

If you enable a feature, supply the fields marked **Required** in its table. For access requirements, refer to [Secure and protected fields](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-and-protected-fields).

For Legacy (v0) integrations, refer to [HTTP settings for Legacy (v0) integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/legacy-http-settings/).

## Grafana HTTP client

Choose how the integration authenticates requests to the notification service.

| Field      | Configuration name | Properties | Description                                                                                  |
| ---------- | ------------------ | ---------- | -------------------------------------------------------------------------------------------- |
| **OAuth2** | `oauth2`           |            | Obtain an access token using client credentials. Refer to [Grafana OAuth2](#grafana-oauth2). |

## Grafana OAuth2

Grafana exchanges the client ID and secret for an access token. It sends the token with each notification request.

| Field                   | Configuration name | Properties                                                                                                                      | Description                                                                                                |
| ----------------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| **Token URL**           | `token_url`        | Required, [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields) | Endpoint that issues access tokens.                                                                        |
| **Client ID**           | `client_id`        | Required                                                                                                                        | Client identifier from the authorization server.                                                           |
| **Client Secret**       | `client_secret`    | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields)       | Secret for the registered client.                                                                          |
| **Scopes**              | `scopes`           |                                                                                                                                 | Permissions to request with the token.                                                                     |
| **Endpoint Parameters** | `endpoint_params`  |                                                                                                                                 | Additional parameters to send to the token endpoint.                                                       |
| **TLS**                 | `tls_config`       |                                                                                                                                 | TLS settings for requests to the token endpoint. Refer to [Grafana TLS](#grafana-tls).                     |
| **Proxy Config**        | `proxy_config`     |                                                                                                                                 | Proxy settings for requests to the token endpoint. Refer to [Grafana OAuth2 proxy](#grafana-oauth2-proxy). |

## Grafana TLS

Use TLS settings to verify the server certificate and, if the server requires mutual TLS, present a client certificate.

| Field                                | Configuration name   | Properties                                                                                                      | Description                                                                             |
| ------------------------------------ | -------------------- | --------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------- |
| **Disable certificate verification** | `insecureSkipVerify` |                                                                                                                 | Skip server certificate and host name checks. Leave this disabled to verify the server. |
| **CA Certificate**                   | `caCertificate`      | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | PEM-encoded CA certificate used to verify the server.                                   |
| **Client Certificate**               | `clientCertificate`  | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | PEM-encoded client certificate for mutual TLS. Supply the matching client key.          |
| **Client Key**                       | `clientKey`          | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | PEM-encoded private key for the client certificate.                                     |

## Grafana OAuth2 proxy

Use a proxy for requests to the token endpoint. These settings don’t affect notification delivery requests.

| Field                      | Configuration name       | Properties                                                                                                            | Description                                                                                                                  |
| -------------------------- | ------------------------ | --------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| **Proxy URL**              | `proxy_url`              | [protected](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#protected-fields) | URL of the HTTP proxy.                                                                                                       |
| **Proxy from environment** | `proxy_from_environment` |                                                                                                                       | Read proxy settings from the environment. If enabled, leave `proxy_url` and `no_proxy` empty.                                |
| **No Proxy**               | `no_proxy`               |                                                                                                                       | Comma-separated list of addresses or domains that bypass the proxy. Requires `proxy_url`.                                    |
| **Proxy Connect Header**   | `proxy_connect_header`   |                                                                                                                       | Headers to send with a `CONNECT` request to the proxy. Set `proxy_url` or enable `proxy_from_environment` to use this field. |
