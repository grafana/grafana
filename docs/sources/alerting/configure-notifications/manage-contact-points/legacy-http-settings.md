---
canonical: https://grafana.com/docs/grafana/latest/alerting/configure-notifications/manage-contact-points/legacy-http-settings/
description: Configure authentication, TLS, and proxies for HTTP requests from Legacy (v0) integrations.
keywords:
  - grafana
  - alerting
  - contact points
labels:
  products:
    - cloud
    - enterprise
    - oss
menuTitle: HTTP settings (v0)
title: HTTP settings for Legacy (v0) integrations
weight: 181
---

# HTTP settings for Legacy (v0) integrations

Use HTTP settings to authenticate requests, verify server certificates, and route requests through a proxy.

If you enable a feature, supply the fields marked **Required** in its table. For access requirements, refer to [Secure and protected fields](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-and-protected-fields).

For Grafana (v1) integrations, refer to [HTTP settings for Grafana (v1) integrations](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/http-settings/).

## HTTP client

Choose only one authentication method: basic authentication, authorization, or OAuth2.

| Field                        | Configuration name       | Properties | Description                                                                                                                  |
| ---------------------------- | ------------------------ | ---------- | ---------------------------------------------------------------------------------------------------------------------------- |
| **Basic auth**               | `basic_auth`             |            | Send a username and password. Refer to [Basic authentication](#basic-authentication).                                        |
| **Authorization**            | `authorization`          |            | Send credentials in the Authorization header. Refer to [Authorization](#authorization).                                      |
| **Follow redirects**         | `follow_redirects`       |            | Follow HTTP redirects.                                                                                                       |
| **Enable HTTP2**             | `enable_http2`           |            | Allow HTTP/2 connections.                                                                                                    |
| **HTTP Headers**             | `http_headers`           |            | Additional headers to include in requests.                                                                                   |
| **Proxy URL**                | `proxy_url`              |            | URL of the HTTP proxy.                                                                                                       |
| **No Proxy**                 | `no_proxy`               |            | Comma-separated list of addresses or domains that bypass the proxy. Requires `proxy_url`.                                    |
| **Proxy From Environment**   | `proxy_from_environment` |            | Read proxy settings from the environment. If enabled, leave `proxy_url` and `no_proxy` empty.                                |
| **Proxy Header Environment** | `proxy_connect_header`   |            | Headers to send with a `CONNECT` request to the proxy. Set `proxy_url` or enable `proxy_from_environment` to use this field. |
| **TLS config**               | `tls_config`             |            | TLS settings for this connection. Refer to [TLS](#tls).                                                                      |
| **OAuth2**                   | `oauth2`                 |            | Obtain an access token using client credentials. Refer to [OAuth2](#oauth2).                                                 |

## Basic authentication

Use a username and password to authenticate requests to the notification service.

| Field        | Configuration name | Properties                                                                                                      | Description                        |
| ------------ | ------------------ | --------------------------------------------------------------------------------------------------------------- | ---------------------------------- |
| **Username** | `username`         |                                                                                                                 | Username for basic authentication. |
| **Password** | `password`         | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Password for basic authentication. |

## Authorization

Specify the authentication scheme and credentials to send in the Authorization header.

| Field           | Configuration name | Properties                                                                                                      | Description                                 |
| --------------- | ------------------ | --------------------------------------------------------------------------------------------------------------- | ------------------------------------------- |
| **Type**        | `type`             |                                                                                                                 | Authorization scheme. Defaults to `Bearer`. |
| **Credentials** | `credentials`      | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Credential value for the selected scheme.   |

## TLS

Use TLS settings to verify the server certificate and select TLS versions for HTTP or SMTP connections.

| Field                  | Configuration name     | Properties                                                                                                      | Description                                                                                                          |
| ---------------------- | ---------------------- | --------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------- |
| **CA Certificate**     | `ca`                   |                                                                                                                 | Inline PEM CA certificate to verify the server's certificate chain.                                                  |
| **Client Certificate** | `cert`                 |                                                                                                                 | Inline PEM certificate for client authentication. If you specify a client certificate or key, you must provide both. |
| **Client Key**         | `key`                  | [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Inline PEM private key for the client certificate.                                                                   |
| **Server name**        | `server_name`          |                                                                                                                 | Server name to use for TLS negotiation and certificate verification.                                                 |
| **Skip verify**        | `insecure_skip_verify` |                                                                                                                 | Skip server certificate verification. Leave this disabled to verify the server.                                      |
| **Min TLS Version**    | `min_version`          |                                                                                                                 | Lowest TLS version to allow.                                                                                         |
| **Max TLS Version**    | `max_version`          |                                                                                                                 | Highest TLS version to allow.                                                                                        |

## OAuth2

Grafana exchanges the client ID and secret for an access token. It sends the token with each notification request.

| Field                        | Configuration name       | Properties                                                                                                                | Description                                                                                                                  |
| ---------------------------- | ------------------------ | ------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| **Client ID**                | `client_id`              | Required                                                                                                                  | Client identifier from the authorization server.                                                                             |
| **Client secret**            | `client_secret`          | Required, [secret](/docs/grafana/<GRAFANA_VERSION>/alerting/configure-notifications/manage-contact-points/#secure-fields) | Secret for the registered client.                                                                                            |
| **Token URL**                | `token_url`              | Required                                                                                                                  | Endpoint that issues access tokens.                                                                                          |
| **Scopes**                   | `scopes`                 |                                                                                                                           | Permissions to request with the token.                                                                                       |
| **Additional parameters**    | `endpoint_params`        |                                                                                                                           | Additional parameters to send to the token endpoint.                                                                         |
| **TLS config**               | `tls_config`             |                                                                                                                           | TLS settings for requests to the token endpoint. Refer to [TLS](#tls).                                                       |
| **Proxy URL**                | `proxy_url`              |                                                                                                                           | URL of the HTTP proxy.                                                                                                       |
| **No Proxy**                 | `no_proxy`               |                                                                                                                           | Comma-separated list of addresses or domains that bypass the proxy. Requires `proxy_url`.                                    |
| **Proxy From Environment**   | `proxy_from_environment` |                                                                                                                           | Read proxy settings from the environment. If enabled, leave `proxy_url` and `no_proxy` empty.                                |
| **Proxy Header Environment** | `proxy_connect_header`   |                                                                                                                           | Headers to send with a `CONNECT` request to the proxy. Set `proxy_url` or enable `proxy_from_environment` to use this field. |
