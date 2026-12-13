---
aliases:
  - ../../../../http_api/create-api-tokens-for-org/
  - ../../../../tutorials/api_org_token_howto/
  - ../../../../developers/http_api/examples/create-api-tokens-for-org/
canonical: https://grafana.com/docs/grafana/latest/developer-resources/api-reference/http-api/examples/create-api-tokens-for-org/
description: End-to-end HTTP API tutorial showing how to create a service account token (and optionally a self-managed organization) and provision folders and dashboards.
keywords:
  - grafana
  - tutorials
  - api
  - token
  - service account
  - organization
  - dashboard
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Create service account tokens and dashboards for an organization
menuTitle: Create tokens and dashboards
weight: 200
---

# Create service account tokens and dashboards for an organization

This tutorial walks through an end-to-end HTTP API workflow: creating a scoped service account and token, and then using that token to create a folder and a dashboard.

Because Grafana is migrating from legacy `/api` endpoints to Kubernetes-style `/apis` endpoints, this workflow uses both API generations where appropriate:

- **Organizations and service accounts (`/api`):** The [Organization HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/api-legacy/org/) and [Service account HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/api-legacy/serviceaccount/) don't have `/apis` replacements yet, so setup steps call `/api/orgs` and `/api/serviceaccounts`.
- **Folders and dashboards (`/apis`):** Resource provisioning steps call the [Folder HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/folder/) (`folder.grafana.app/v1`) and [Dashboard HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/dashboard/) (`dashboard.grafana.app/v1`).

## Before you begin

How you authenticate the initial setup steps depends on where you run Grafana:

- **Grafana Cloud:** Each Grafana Cloud stack is already isolated (with namespace `stacks-<STACK_ID>`), so you don't create Grafana organizations. Skip [Step 1](#step-1-optional-create-an-organization-in-self-managed-grafana) and authenticate [Step 2](#step-2-create-a-service-account-and-token) with an existing administrator service account token (or create your first token in the Grafana UI under **Administration** > **Users and access** > **Service accounts**).
- **Grafana OSS and Grafana Enterprise:** You can either provision resources in the default organization (namespace `default`) or create a dedicated organization first (namespace `org-<ORG_ID>`). Creating organizations requires basic authentication as a Grafana server administrator.

Before you begin, ensure you have the following:

- **A Grafana instance:** Grafana 12 or later in Grafana Cloud, Grafana Enterprise, or Grafana OSS.
- **Administrator credentials:** Either a Grafana server administrator username and password (self-managed Grafana) or an administrator service account token.
- **Command-line tools:** `curl` and `jq` installed in your terminal.

Export the base URL of your Grafana instance:

```sh
export GRAFANA_URL="<GRAFANA_URL>"
```

Replace `<GRAFANA_URL>` with your Grafana base URL without a trailing slash, such as `https://my-stack.grafana.net` or `http://localhost:3000`.

## Step 1: (Optional) Create an organization in self-managed Grafana

Skip this step if you're using Grafana Cloud or working in your existing organization. In Grafana Cloud, export `GRAFANA_NAMESPACE="stacks-<STACK_ID>"` and proceed to [Step 2](#step-2-create-a-service-account-and-token).

In Grafana OSS or Grafana Enterprise, call `POST /api/orgs` with server administrator basic authentication to create a new organization. Creating an organization automatically adds the calling administrator user as an `Admin` member of that organization.

```sh
curl -sS -X POST \
  --user "<ADMIN_USER>:<ADMIN_PASSWORD>" \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "Payments Team"
  }' \
  "$GRAFANA_URL/api/orgs"
```

Replace `<ADMIN_USER>` and `<ADMIN_PASSWORD>` with your Grafana server administrator credentials.

Grafana returns `200 OK` with the numeric `orgId` of the new organization:

```json
{
  "message": "Organization created",
  "orgId": 6
}
```

Export the organization ID and corresponding `/apis` namespace (`org-<ORG_ID>`) for the remaining steps:

```sh
export GRAFANA_ORG_ID=6
export GRAFANA_NAMESPACE="org-$GRAFANA_ORG_ID"
```

{{< admonition type="note" >}}
If the organization already existed and your administrator user isn't a member yet, add the user with `POST /api/orgs/$GRAFANA_ORG_ID/users` and body `{"loginOrEmail": "<ADMIN_USER>", "role": "Admin"}` before creating service accounts in that organization. Refer to [Add user in organization](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/api-legacy/org/#add-user-in-organization).
{{< /admonition >}}

## Step 2: Create a service account and token

Create a dedicated service account scoped to the target organization or stack, and generate a token for it.

### Create the service account

Call `POST /api/serviceaccounts` with `"role": "Editor"` (sufficient to create and update folders and dashboards) or `"role": "Admin"`.

In self-managed Grafana, pass `X-Grafana-Org-Id` so the service account is created directly in the target organization without changing your user's active session organization:

```sh
curl -sS -X POST \
  --user "<ADMIN_USER>:<ADMIN_PASSWORD>" \
  -H "X-Grafana-Org-Id: $GRAFANA_ORG_ID" \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "dashboard-provisioner",
    "role": "Editor",
    "isDisabled": false
  }' \
  "$GRAFANA_URL/api/serviceaccounts"
```

Replace `<ADMIN_USER>` and `<ADMIN_PASSWORD>` with your administrator credentials (if you skipped Step 1 and are targeting organization `1`, set `GRAFANA_ORG_ID=1` and `GRAFANA_NAMESPACE="default"`).

In Grafana Cloud, authenticate the same endpoint with an existing administrator token (one granted `serviceaccounts:create` and `serviceaccounts:write`):

```sh
curl -sS -X POST \
  -H "Authorization: Bearer <ADMIN_SERVICE_ACCOUNT_TOKEN>" \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "dashboard-provisioner",
    "role": "Editor",
    "isDisabled": false
  }' \
  "$GRAFANA_URL/api/serviceaccounts"
```

Replace `<ADMIN_SERVICE_ACCOUNT_TOKEN>` with a service account token that can manage service accounts in your stack.

Grafana returns `201 Created` with the new service account's `id`:

```json
{
  "id": 12,
  "name": "dashboard-provisioner",
  "login": "sa-1-dashboard-provisioner",
  "orgId": 6,
  "isDisabled": false,
  "role": "Editor",
  "tokens": 0
}
```

### Generate a token for the service account

Call `POST /api/serviceaccounts/{id}/tokens` using the `id` returned in the previous response. Set `secondsToLive` so the token expires automatically (for example, `2592000` for 30 days, or omit `secondsToLive` for a non-expiring token).

In self-managed Grafana:

```sh
curl -sS -X POST \
  --user "<ADMIN_USER>:<ADMIN_PASSWORD>" \
  -H "X-Grafana-Org-Id: $GRAFANA_ORG_ID" \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "ci-deploy-token",
    "secondsToLive": 2592000
  }' \
  "$GRAFANA_URL/api/serviceaccounts/<SERVICE_ACCOUNT_ID>/tokens"
```

In Grafana Cloud:

```sh
curl -sS -X POST \
  -H "Authorization: Bearer <ADMIN_SERVICE_ACCOUNT_TOKEN>" \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "ci-deploy-token",
    "secondsToLive": 2592000
  }' \
  "$GRAFANA_URL/api/serviceaccounts/<SERVICE_ACCOUNT_ID>/tokens"
```

Replace `<SERVICE_ACCOUNT_ID>` with the `id` of the service account (for example, `12`), and replace the authentication placeholders as in the previous step.

Grafana returns `200 OK` with the secret `key`:

```json
{
  "id": 7,
  "name": "ci-deploy-token",
  "key": "glsa_EXAMPLE_SECRET_TOKEN_VALUE"
}
```

Store `key` in your secret manager immediately. Grafana doesn't return the token value again. Export it as `GRAFANA_TOKEN` for the remaining steps:

```sh
export GRAFANA_TOKEN="<SERVICE_ACCOUNT_TOKEN>"
```

Replace `<SERVICE_ACCOUNT_TOKEN>` with the `key` value returned by the API. Notice that all subsequent requests authenticate solely with `GRAFANA_TOKEN` and don't need basic authentication or `X-Grafana-Org-Id`, because the token is already bound to your organization or stack.

## Step 3: Create a folder and a dashboard

Use the new service account token and `/apis` resource endpoints to create a folder and place a dashboard inside it. Make sure `GRAFANA_NAMESPACE` is set (`org-6` from Step 1, `default` for organization `1`, or `stacks-<STACK_ID>` in Grafana Cloud).

### Create a target folder

Call `POST /apis/folder.grafana.app/v1/namespaces/{namespace}/folders`:

```sh
curl -sS -X POST \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  -d '{
    "metadata": {
      "name": "payments-production"
    },
    "spec": {
      "title": "Payments Production"
    }
  }' \
  "$GRAFANA_URL/apis/folder.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/folders"
```

Grafana returns `201 Created` with the `Folder` resource (`metadata.name` is `payments-production`).

### Create a dashboard in the folder

Call `POST /apis/dashboard.grafana.app/v1/namespaces/{namespace}/dashboards` and reference the folder's `metadata.name` in `metadata.annotations["grafana.app/folder"]`:

```sh
curl -sS -X POST \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  -d '{
    "metadata": {
      "name": "payments-overview",
      "annotations": {
        "grafana.app/folder": "payments-production"
      }
    },
    "spec": {
      "title": "Payments Overview",
      "tags": ["payments", "production"],
      "timezone": "browser",
      "schemaVersion": 41,
      "time": {
        "from": "now-6h",
        "to": "now"
      },
      "panels": [
        {
          "id": 1,
          "type": "timeseries",
          "title": "Checkout requests per second",
          "gridPos": {
            "h": 8,
            "w": 12,
            "x": 0,
            "y": 0
          },
          "datasource": {
            "type": "datasource",
            "uid": "grafana"
          },
          "targets": [
            {
              "refId": "A",
              "queryType": "randomWalk"
            }
          ]
        }
      ]
    }
  }' \
  "$GRAFANA_URL/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards"
```

Grafana returns `201 Created` with the created `Dashboard` resource:

```json
{
  "kind": "Dashboard",
  "apiVersion": "dashboard.grafana.app/v1",
  "metadata": {
    "name": "payments-overview",
    "namespace": "org-6",
    "uid": "Cc7fA5ffHY94NnHZyMxXvFlpFtOmkK3qkBcVZPKSPXcX",
    "resourceVersion": "1",
    "generation": 1,
    "creationTimestamp": "2026-03-07T11:15:00Z",
    "annotations": {
      "grafana.app/createdBy": "service-account:dejwtrofg77y8d",
      "grafana.app/folder": "payments-production"
    }
  },
  "spec": {
    "title": "Payments Overview",
    "tags": ["payments", "production"],
    "timezone": "browser",
    "schemaVersion": 41
  },
  "status": {}
}
```

{{< admonition type="note" >}}
If you export a dashboard from the Grafana UI with **Export for sharing externally** turned on, Grafana replaces data source UIDs with input variables (`__inputs`), which `/apis/dashboard.grafana.app/v1` doesn't resolve automatically. Instead, export the resource definition with **Export** > **Export as code** and leave **Export for sharing externally** turned off, or fetch an existing dashboard with `GET /apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards/<DASHBOARD_UID>`.
{{< /admonition >}}

### Verify the provisioned dashboard

Fetch the dashboard back with `GET /apis/dashboard.grafana.app/v1/namespaces/{namespace}/dashboards/{uid}` and use `jq` to confirm its title and folder:

```sh
curl -sS \
  -H "Accept: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  "$GRAFANA_URL/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards/payments-overview" \
  | jq '{name: .metadata.name, folder: .metadata.annotations["grafana.app/folder"], title: .spec.title}'
```

The command prints the provisioned resource summary:

```json
{
  "name": "payments-overview",
  "folder": "payments-production",
  "title": "Payments Overview"
}
```

## Related resources

To continue automating Grafana resources and permissions, refer to the following guides:

- **More curl and gcx operations and error handling:** Refer to [CLI examples](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/examples/curl-examples/).
- **End-to-end alerting workflow:** Refer to [Create a contact point and an alert rule](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/examples/create-alert-rule-and-contact-point/).
- **Granular service account permissions:** Refer to [RBAC HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/api-legacy/access_control/) to assign fine-grained RBAC roles instead of basic organization roles.
- **Dashboard v1 and v2 schemas:** Refer to [Dashboard HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/dashboard/).
- **Declarative workflows:** Refer to [Grafana as code](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/) if you want to manage folders, dashboards, and alert rules with Git Sync, Terraform, or the Grafana CLI instead of raw HTTP calls.
