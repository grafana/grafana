---
aliases:
  - ../../../developers/http_api/examples/
canonical: https://grafana.com/docs/grafana/latest/developer-resources/api-reference/http-api/examples/
description: Practical cURL examples and end-to-end workflows for calling the Grafana HTTP API in Grafana Cloud, Grafana Enterprise, and Grafana OSS.
keywords:
  - grafana
  - http
  - api
  - examples
  - tutorials
  - curl
labels:
  products:
    - enterprise
    - oss
    - cloud
title: HTTP API examples
menuTitle: Examples
weight: 1100
---

# HTTP API examples

This section provides copy-pasteable `curl` examples and end-to-end workflows for calling the Grafana HTTP API in Grafana Cloud, Grafana Enterprise, and Grafana OSS.

Grafana exposes two generations of HTTP endpoints:

- **Resource APIs (`/apis`):** Versioned, Kubernetes-style endpoints for resources such as folders, dashboards, alert rules, playlists, and short URLs. Use `/apis` whenever an endpoint is available for the resource you want to manage. Refer to [API structure in Grafana](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).
- **Legacy APIs (`/api`):** Endpoints for capabilities that don't have `/apis` equivalents yet, such as organizations, service accounts, role-based access control (RBAC), and data sources. Refer to [List of available HTTP APIs](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/#list-of-available-http-apis).

## Set up your environment

Every example in this section reads your Grafana URL, service account token, and resource namespace from environment variables so you can run commands without editing URLs or pasting secrets inline.

Before you begin, ensure you have the following:

- **A Grafana instance:** Access to a Grafana Cloud stack, Grafana Enterprise instance, or Grafana OSS instance running Grafana 12 or later.
- **A service account token:** A token granted the permissions required by the endpoints you call. Refer to [Authentication options for the HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/authentication/).
- **Command-line tools:** `curl` installed in your terminal, and optionally `jq` to format JSON responses.

Export the following environment variables in your shell session:

```sh
export GRAFANA_URL="<GRAFANA_URL>"
export GRAFANA_TOKEN="<SERVICE_ACCOUNT_TOKEN>"
export GRAFANA_NAMESPACE="<NAMESPACE>"
```

Replace the placeholders as follows:

- **`<GRAFANA_URL>`:** Base URL of your Grafana instance without a trailing slash, such as `https://my-stack.grafana.net` in Grafana Cloud or `http://localhost:3000` for a local instance.
- **`<SERVICE_ACCOUNT_TOKEN>`:** Bearer token for your service account.
- **`<NAMESPACE>`:** Resource namespace used in `/apis` request paths:
  - **Grafana Cloud:** Use `stacks-<STACK_ID>` (for example, `stacks-12345`). To find your stack ID, open the `/swagger` page on your Grafana Cloud instance, where endpoints populate your namespace automatically, or check your instance details in the Grafana Cloud portal.
  - **Grafana OSS and Grafana Enterprise:** Use `default` for organization `1` (Main Org.), or `org-<ORG_ID>` (for example, `org-2`) for another organization.

## Guides in this section

Choose a guide based on whether you want quick reference snippets for individual operations or a complete provisioning workflow:

{{< section >}}

If you maintain scripts that call legacy `/api` endpoints, refer to [Legacy HTTP API examples](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/examples/legacy/).

## Find endpoints by task

Use the following reference guides when you're ready to go beyond these examples:

- **Organize folders and dashboards:** Create, update, list, and delete folders and dashboards with the [Folder HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/folder/), [Dashboard HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/dashboard/), [Resource history HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/resource-history/), and [Playlist HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/playlist/).
- **Configure alerting:** Manage alert rules, recording rules, contact points, and notification policies with the [Alert rules HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/alert-rules/) and [Alert notifications HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/alert-notifications/).
- **Record operational events and share links:** Mark deployments or incidents on graphs and generate compact links with the [Annotations HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/annotations/) and [Short URL HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/short_url/).
- **Manage data sources, access, and organizations:** Configure connections, credentials, and permissions with the [Data source HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/api-legacy/data_source/), [Service account HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/api-legacy/serviceaccount/), [RBAC HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/api-legacy/access_control/), and [Organization HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/api-legacy/org/).
