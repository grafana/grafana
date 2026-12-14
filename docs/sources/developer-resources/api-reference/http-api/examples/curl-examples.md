---
aliases:
  - ../../../../http_api/curl-examples/
  - ../../../../developers/http_api/curl-examples/
  - ../../../../developers/http_api/examples/curl-examples/
canonical: https://grafana.com/docs/grafana/latest/developer-resources/api-reference/http-api/examples/curl-examples/
description: Copy-pasteable command-line examples with curl and gcx for authenticating, creating folders and dashboards, paginating results, updating resources safely, and handling errors with the Grafana HTTP API.
keywords:
  - grafana
  - http
  - documentation
  - api
  - cli
  - curl
  - gcx
labels:
  products:
    - enterprise
    - oss
    - cloud
title: CLI examples
weight: 100
---

# CLI examples

This guide shows how to call the Grafana HTTP API from the command line to verify connectivity, create and update folders and dashboards on `/apis`, paginate list responses, and inspect error responses.

Every example has two tabs, one for each command-line tool. Both send the same request, so choose the tool that fits your workflow:

- **curl:** A general-purpose HTTP client. You pass the full URL and the `Authorization` header in every request, which makes `curl` a good fit for scripts that already manage their own credentials.
- **gcx:** The [Grafana CLI](https://grafana.com/docs/grafana/latest/ai-tools/grafana-cli/gcx/). You sign in once, and `gcx api` sends each request to that Grafana instance with your saved credentials, so you pass only the API path.

## Before you begin

Before you begin, ensure you have the following:

- **A Grafana instance:** Access to Grafana Cloud, Grafana Enterprise, or Grafana OSS running Grafana 12 or later.
- **A service account token:** A service account with permissions to read and write folders and dashboards (for example, the **Editor** or **Admin** role). Refer to [Authentication options for the HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/authentication/).
- **A command-line tool:** `curl` or [`gcx`](https://grafana.com/docs/grafana/latest/ai-tools/grafana-cli/gcx/installation/) installed locally. Optionally, install `jq` to filter JSON output.

### Set environment variables

Both tools use the same environment variables. Set them once for the session:

```sh
export GRAFANA_URL="<GRAFANA_URL>"
export GRAFANA_TOKEN="<SERVICE_ACCOUNT_TOKEN>"
export GRAFANA_NAMESPACE="<NAMESPACE>"
```

Replace the placeholders as follows:

- **`<GRAFANA_URL>`:** Base URL of your Grafana instance without a trailing slash, such as `https://my-stack.grafana.net` or `http://localhost:3000`.
- **`<SERVICE_ACCOUNT_TOKEN>`:** Service account token that authenticates your requests.
- **`<NAMESPACE>`:** Resource namespace for `/apis` endpoints: `stacks-<STACK_ID>` in Grafana Cloud, `default` for organization `1` in self-managed Grafana, or `org-<ORG_ID>` for another organization.

### Configure authentication

Each tool sends your service account token differently:

- **curl:** Pass the token in every request with `-H "Authorization: Bearer $GRAFANA_TOKEN"`. The **curl** examples on this page already include this header.
- **gcx:** Sign in once with the same URL and token. `gcx` saves them and sends the token with every request, so the **gcx** examples don't include an `Authorization` header.

Run the following command to sign in with `gcx`:

```sh
gcx login --server "$GRAFANA_URL" --token "$GRAFANA_TOKEN" --yes
```

If your namespace is `org-<ORG_ID>`, add `--org-id <ORG_ID>` to the command.

{{< admonition type="note" >}}
In Grafana OSS and Grafana Enterprise, you can also authenticate local tests with HTTP basic authentication. With `curl`, replace `-H "Authorization: Bearer $GRAFANA_TOKEN"` with `--user "<USERNAME>:<PASSWORD>"`. With `gcx`, sign in with `gcx login --server "$GRAFANA_URL" --basic-auth`. Grafana Cloud supports service account tokens only.
{{< /admonition >}}

## Verify connectivity and authentication

Run two quick read requests to confirm that your Grafana instance is reachable and that your token and namespace are valid.

### Check instance health

Send an unauthenticated `GET /api/health` request to confirm that you can reach the Grafana server:

{{< code >}}

```curl
curl -sS "$GRAFANA_URL/api/health"
```

```gcx
gcx api /api/health
```

{{< /code >}}

A healthy instance returns `200 OK` with its database status and version:

```json
{
  "commit": "dc1d933b009",
  "database": "ok",
  "version": "12.0.0"
}
```

### List folders to verify your token and namespace

Send an authenticated `GET /apis/folder.grafana.app/v1/namespaces/{namespace}/folders` request to verify both `GRAFANA_TOKEN` and `GRAFANA_NAMESPACE`:

{{< code >}}

```curl
curl -sS \
  -H "Accept: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  "$GRAFANA_URL/apis/folder.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/folders?limit=5"
```

```gcx
gcx api "/apis/folder.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/folders?limit=5"
```

{{< /code >}}

A valid request returns `200 OK` with a `FolderList` resource:

```json
{
  "kind": "FolderList",
  "apiVersion": "folder.grafana.app/v1",
  "metadata": {},
  "items": [
    {
      "kind": "Folder",
      "apiVersion": "folder.grafana.app/v1",
      "metadata": {
        "name": "platform-observability",
        "namespace": "default",
        "uid": "KCtv1FXDsJmTYQoTgcPnfuwZhDZge3uMpXOefaOHjb4X",
        "resourceVersion": "1741343686000",
        "creationTimestamp": "2026-03-07T10:34:46Z"
      },
      "spec": {
        "title": "Platform Observability"
      }
    }
  ]
}
```

If you receive `401 Unauthorized`, verify `GRAFANA_TOKEN`. If you receive `403 Forbidden` or `404 Not Found`, verify that `GRAFANA_NAMESPACE` matches your stack (`stacks-<STACK_ID>`) or organization (`default` or `org-<ORG_ID>`).

## Create, read, update, and delete resources

All `/apis` resources share the same envelope (`apiVersion`, `kind`, `metadata`, and `spec`) and identify individual items in URL paths by `metadata.name`.

### Create a folder

Send a `POST /apis/folder.grafana.app/v1/namespaces/{namespace}/folders` request with a stable `metadata.name` (the folder UID) and `spec.title`:

{{< code >}}

```curl
curl -sS -X POST \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  -d '{
    "metadata": {
      "name": "service-health"
    },
    "spec": {
      "title": "Service Health"
    }
  }' \
  "$GRAFANA_URL/apis/folder.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/folders"
```

```gcx
gcx api "/apis/folder.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/folders" \
  -d '{
    "metadata": {
      "name": "service-health"
    },
    "spec": {
      "title": "Service Health"
    }
  }'
```

{{< /code >}}

Grafana returns `201 Created` with the created `Folder` resource, including `metadata.resourceVersion`:

```json
{
  "kind": "Folder",
  "apiVersion": "folder.grafana.app/v1",
  "metadata": {
    "name": "service-health",
    "namespace": "default",
    "uid": "X8momvVZnsXdOqvLD9I4ngqLVif2CgRWXHy9xb2UgjQX",
    "resourceVersion": "1741320415009",
    "creationTimestamp": "2026-03-07T10:40:00Z"
  },
  "spec": {
    "title": "Service Health"
  }
}
```

If you prefer Grafana to generate a unique identifier automatically, omit `metadata.name` and set `"generateName": "svc-"` in `metadata` instead.

### Create a dashboard in the folder

Save a dashboard resource definition to `dashboard.json`. Set `metadata.annotations["grafana.app/folder"]` to the folder's `metadata.name` (`service-health`), and place the dashboard model inside `spec`:

```json
{
  "metadata": {
    "name": "api-latency-overview",
    "annotations": {
      "grafana.app/folder": "service-health"
    }
  },
  "spec": {
    "title": "API Latency Overview",
    "tags": ["api", "production"],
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
        "title": "Request duration (p95)",
        "gridPos": {
          "h": 8,
          "w": 12,
          "x": 0,
          "y": 0
        },
        "datasource": {
          "type": "prometheus",
          "uid": "<PROMETHEUS_DATASOURCE_UID>"
        },
        "targets": [
          {
            "refId": "A",
            "expr": "histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket[5m])))"
          }
        ]
      }
    ]
  }
}
```

Replace `<PROMETHEUS_DATASOURCE_UID>` with the UID of a Prometheus data source in your instance (or remove `datasource` and `targets` to create an empty panel first).

Both tools read a request body from a file with `-d @dashboard.json`. Pass the file to call `POST /apis/dashboard.grafana.app/v1/namespaces/{namespace}/dashboards`:

{{< code >}}

```curl
curl -sS -X POST \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  -d @dashboard.json \
  "$GRAFANA_URL/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards"
```

```gcx
gcx api "/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards" \
  -d @dashboard.json
```

{{< /code >}}

Grafana returns `201 Created` with the saved `Dashboard` resource (`metadata.name` is `api-latency-overview` and `metadata.generation` is `1`).

### Get a dashboard by name

Retrieve an individual resource by appending its `metadata.name` (not `metadata.uid`) to the collection path:

{{< code >}}

```curl
curl -sS \
  -H "Accept: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  "$GRAFANA_URL/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards/api-latency-overview"
```

```gcx
gcx api "/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards/api-latency-overview"
```

{{< /code >}}

### Update a resource with optimistic concurrency control

When you update a resource with `PUT`, include the `metadata.resourceVersion` from your most recent `GET` response. If someone else modified the resource in the meantime, Grafana rejects the stale write with `409 Conflict` instead of silently overwriting their changes.

Run the following command to rename the `service-health` folder with `PUT /apis/folder.grafana.app/v1/namespaces/{namespace}/folders/{uid}`:

{{< code >}}

```curl
curl -sS -X PUT \
  -H "Accept: application/json" \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  -d '{
    "metadata": {
      "name": "service-health",
      "resourceVersion": "<RESOURCE_VERSION>"
    },
    "spec": {
      "title": "Service Health (Production)"
    }
  }' \
  "$GRAFANA_URL/apis/folder.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/folders/service-health"
```

```gcx
gcx api "/apis/folder.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/folders/service-health" \
  -X PUT \
  -d '{
    "metadata": {
      "name": "service-health",
      "resourceVersion": "<RESOURCE_VERSION>"
    },
    "spec": {
      "title": "Service Health (Production)"
    }
  }'
```

{{< /code >}}

Replace `<RESOURCE_VERSION>` with the `metadata.resourceVersion` value returned when you created or fetched the folder.

### Paginate list responses

Collection endpoints on `/apis` support cursor pagination through the `limit` and `continue` query parameters. When additional items remain, the response includes a `metadata.continue` token.

Fetch the first page of dashboards:

{{< code >}}

```curl
curl -sS \
  -H "Accept: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  "$GRAFANA_URL/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards?limit=25"
```

```gcx
gcx api "/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards?limit=25"
```

{{< /code >}}

When `metadata.continue` is non-empty in the response, pass it in the next request until `metadata.continue` is omitted:

{{< code >}}

```curl
curl -sS \
  -H "Accept: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  "$GRAFANA_URL/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards?limit=25&continue=<CONTINUE_TOKEN>"
```

```gcx
gcx api "/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards?limit=25&continue=<CONTINUE_TOKEN>"
```

{{< /code >}}

Replace `<CONTINUE_TOKEN>` with the `metadata.continue` string from the previous response.

### Delete resources

Delete the dashboard first, and then delete the empty folder. Deleting a non-empty folder returns `400 Bad Request`.

Delete the `api-latency-overview` dashboard:

{{< code >}}

```curl
curl -sS -X DELETE \
  -H "Accept: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  "$GRAFANA_URL/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards/api-latency-overview"
```

```gcx
gcx api "/apis/dashboard.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/dashboards/api-latency-overview" \
  -X DELETE
```

{{< /code >}}

Grafana returns `200 OK` with a `Status` confirmation:

```json
{
  "kind": "Status",
  "apiVersion": "v1",
  "metadata": {},
  "status": "Success",
  "details": {
    "name": "api-latency-overview",
    "group": "dashboard.grafana.app",
    "kind": "dashboards",
    "uid": "Cc7fA5ffHY94NnHZyMxXvFlpFtOmkK3qkBcVZPKSPXcX"
  }
}
```

Now delete the empty `service-health` folder:

{{< code >}}

```curl
curl -sS -X DELETE \
  -H "Accept: application/json" \
  -H "Authorization: Bearer $GRAFANA_TOKEN" \
  "$GRAFANA_URL/apis/folder.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/folders/service-health"
```

```gcx
gcx api "/apis/folder.grafana.app/v1/namespaces/$GRAFANA_NAMESPACE/folders/service-health" \
  -X DELETE
```

{{< /code >}}

## Handle common error responses

When you debug a request, inspect both the HTTP status code and the JSON error payload:

- **curl:** Add `-i` (or `-w "\nHTTP %{http_code}\n"`) to print the status code with the response.
- **gcx:** `gcx api` prints the status code and payload of a failed request without extra flags, and exits with a non-zero status.

Resource endpoints under `/apis` return errors as a structured `Status` object, for example when a resource name already exists:

```json
{
  "kind": "Status",
  "apiVersion": "v1",
  "metadata": {},
  "status": "Failure",
  "message": "folders.folder.grafana.app \"service-health\" already exists",
  "reason": "AlreadyExists",
  "details": {
    "name": "service-health",
    "group": "folder.grafana.app",
    "kind": "folders"
  },
  "code": 409
}
```

Use the status code and `reason` field to diagnose failures:

| Status code | Common causes                                                                                                                                         | How to resolve                                                                                                                          |
| ----------- | ----------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| `400`       | Malformed JSON, missing required fields, or attempting to delete a non-empty folder or file-provisioned dashboard.                                    | Validate your JSON payload (for example, with `jq . dashboard.json`) and empty folders before deleting them.                            |
| `401`       | Missing, expired, or invalid service account token.                                                                                                   | With `curl`, confirm `GRAFANA_TOKEN` is exported and sent as `Authorization: Bearer $GRAFANA_TOKEN`. With `gcx`, run `gcx login` again. |
| `403`       | The service account lacks required RBAC actions or folder scopes, or you called a basic-auth-only endpoint with a token.                              | Check the **Required permissions** table on the endpoint's reference page and grant the missing role or scope.                          |
| `404`       | Wrong `GRAFANA_NAMESPACE`, nonexistent resource `metadata.name` (or passing `metadata.uid` instead of `metadata.name`), or nonexistent target folder. | Verify your namespace (`stacks-<STACK_ID>`, `default`, or `org-<ORG_ID>`) and pass `metadata.name` in the URL path.                     |
| `409`       | `AlreadyExists` on `POST`, or a stale `metadata.resourceVersion` on `PUT`.                                                                            | Use `PUT` to update an existing resource, or `GET` the latest `resourceVersion` and retry the update.                                   |
| `422`       | The `spec` payload fails schema validation for the selected API version.                                                                              | Compare your `spec` fields against `/swagger` on your Grafana instance or the API reference page.                                       |

## Related resources

Continue exploring the Grafana HTTP API with the following guides:

- **End-to-end provisioning tutorial:** Refer to [Create service account tokens and dashboards for an organization](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/examples/create-api-tokens-for-org/).
- **End-to-end alerting workflow:** Refer to [Create a contact point and an alert rule](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/examples/create-alert-rule-and-contact-point/).
- **API structure and namespaces:** Refer to [API structure in Grafana](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).
- **Dashboard endpoints and v2 schema:** Refer to [Dashboard HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/dashboard/).
- **Folder endpoints:** Refer to [Folder HTTP API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/folder/).
